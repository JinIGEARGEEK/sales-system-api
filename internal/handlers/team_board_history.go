package handlers

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// teamBoardHistoryItem is one GET /team-board/cards/:id/history row.
type teamBoardHistoryItem struct {
	ID        uint                   `json:"id"`
	Action    string                 `json:"action"`
	UserID    *uint                  `json:"user_id"`
	UserName  string                 `json:"user_name"`
	Details   map[string]interface{} `json:"details"`
	CreatedAt time.Time              `json:"created_at"`
}

var teamBoardHistoryActions = []string{"created", "updated", "moved", "reassigned", "deleted", "restored"}

// auditUserID reads an assigned_to style value (JSON number or null).
func auditUserID(v interface{}) interface{} {
	if f, ok := v.(float64); ok {
		return uint(f)
	}
	return nil
}

// auditUserIDs reads a list of user ids from an audit value ([] when absent).
func auditUserIDs(v interface{}) []uint {
	out := []uint{}
	if list, ok := v.([]interface{}); ok {
		for _, x := range list {
			if f, ok := x.(float64); ok {
				out = append(out, uint(f))
			}
		}
	}
	return out
}

func teamBoardHistoryDetails(e models.AuditLogEntry) map[string]interface{} {
	switch e.Action {
	case "moved":
		return map[string]interface{}{"from": e.Before["status"], "to": e.After["status"]}
	case "reassigned":
		if _, ok := e.After["added"]; ok {
			return map[string]interface{}{"added": auditUserIDs(e.After["added"]), "removed": auditUserIDs(e.After["removed"])}
		}
		return map[string]interface{}{"from": auditUserID(e.Before["assigned_to"]), "to": auditUserID(e.After["assigned_to"])}
	case "updated":
		fields := []interface{}{}
		if list, ok := e.After["changed"].([]interface{}); ok {
			fields = list
		}
		return map[string]interface{}{"fields": fields}
	}
	return nil
}

// History godoc
// @Summary A Team Board card's history
// @Description Newest first, paginated envelope, built from the card's audit entries: {id, action (created, updated, moved, reassigned, deleted, restored), user_id, user_name, details, created_at}. details: moved {from, to} lane keys, reassigned {added, removed} user id lists (entries written before multiple assignees keep {from, to}: user ids or null), updated {fields: [names of changed fields]} (never values), else null. Any authenticated role; a deleted card is readable by Admin/Sales Manager only (404 for others).
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of history items"
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Router /team-board/cards/{id}/history [get]
func (h *TeamBoardHandler) History(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := h.DB.Unscoped().First(&card, c.Params("id")).Error; err != nil || (card.DeletedAt.Valid && !middleware.IsManager(c)) {
		return utils.NotFound(c, "Card not found")
	}
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.AuditLogEntry{}).
		Where("entity_type = ? AND entity_id = ? AND action IN ?", entityTeamBoardCard, card.ID, teamBoardHistoryActions)
	var total int64
	query.Count(&total)
	var entries []models.AuditLogEntry
	if err := query.Order("created_at DESC, id DESC").Limit(perPage).Offset(offset).Find(&entries).Error; err != nil {
		return utils.Internal(c, "Failed to load card history")
	}
	actorIDs := make([]uint, len(entries))
	for i, e := range entries {
		actorIDs[i] = e.ActorID
	}
	names := userNamesByID(h.DB, actorIDs)
	items := make([]teamBoardHistoryItem, len(entries))
	for i, e := range entries {
		item := teamBoardHistoryItem{ID: e.ID, Action: e.Action, Details: teamBoardHistoryDetails(e), CreatedAt: e.CreatedAt}
		if e.ActorID != 0 {
			id := e.ActorID
			item.UserID, item.UserName = &id, names[id]
		}
		items[i] = item
	}
	return utils.List(c, items, page, perPage, total)
}

// Labels godoc
// @Summary Labels in use on Team Board cards
// @Description {data: string[]}: the distinct labels on non-deleted cards, sorted, for the filter and the picker. Any authenticated role.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "data: labels"
// @Router /team-board/labels [get]
func (h *TeamBoardHandler) Labels(c *fiber.Ctx) error {
	labels := []string{}
	err := h.DB.Raw(`SELECT DISTINCT l FROM team_board_cards, unnest(labels) AS l
		WHERE deleted_at IS NULL ORDER BY l`).Scan(&labels).Error
	if err != nil {
		return utils.Internal(c, "Failed to list labels")
	}
	return utils.OK(c, labels)
}

// Trash godoc
// @Summary List deleted Team Board cards (Admin/Sales Manager)
// @Description Soft-deleted cards, newest-deleted first, paginated like GET /team-board/cards. search matches the title. Entity key team_card.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param search query string false "Search by title"
// @Success 200 {object} map[string]interface{} "Paginated card list"
// @Router /team-board/cards/trash [get]
func (h *TeamBoardHandler) Trash(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Unscoped().Model(&models.TeamBoardCard{}).Where("deleted_at IS NOT NULL")
	if search := c.Query("search"); search != "" {
		query = query.Where("title ILIKE ? ESCAPE '\\'", utils.LikePattern(search))
	}
	var total int64
	query.Count(&total)
	var cards []models.TeamBoardCard
	query = utils.ApplySort(query, c.Query("sort"), map[string]bool{"deleted_at": true}, "-deleted_at")
	if err := query.Limit(perPage).Offset(offset).Find(&cards).Error; err != nil {
		return utils.Internal(c, "Failed to list deleted team board cards")
	}
	fillTeamBoardCounts(h.DB, cards)
	return utils.List(c, cards, page, perPage, total)
}

// Restore godoc
// @Summary Restore a deleted Team Board card (Admin/Sales Manager)
// @Description Brings the card back in its lane (same position). When its lane was since deleted or deactivated it goes to the end of the default lane (first active non-done lane) and completed_at is cleared. Writes a restored audit entry.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Success 200 {object} models.TeamBoardCard
// @Failure 404 {object} map[string]interface{} "Deleted card not found"
// @Router /team-board/cards/{id}/restore [post]
func (h *TeamBoardHandler) Restore(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := h.DB.Unscoped().Where("deleted_at IS NOT NULL").First(&card, c.Params("id")).Error; err != nil {
		return utils.NotFound(c, "Deleted card not found")
	}
	actorID := middleware.CurrentUserID(c)
	before := models.JSONMap{"deleted_at": card.DeletedAt.Time, "deleted_by": card.DeletedBy}
	lanes := loadTeamBoardLanes(h.DB)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		updates := map[string]interface{}{"deleted_at": nil, "deleted_by": nil}
		if !lanes.valid(card.Status) {
			key := lanes.defaultKey()
			if key == "" {
				return gorm.ErrInvalidData
			}
			card.Status = key
			card.Position = teamBoardLanes.next(tx, key)
			card.DoneAt = nil
			updates["status"], updates["position"], updates["done_at"] = key, card.Position, nil
		}
		if err := tx.Unscoped().Model(&card).Updates(updates).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "restored", before, models.JSONMap{"status": card.Status}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to restore team board card")
	}
	card.DeletedAt, card.DeletedBy = gorm.DeletedAt{}, nil
	return utils.OK(c, withTeamBoardCounts(h.DB, card))
}
