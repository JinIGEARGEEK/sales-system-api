package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Team Board (api-system-spec.md §7.9): a standalone Kanban of team work
// cards, unrelated to any CRM record. Every authenticated role reads and
// writes; only deleting is limited (creator or manager).

const (
	teamBoardMaxTitle   = 200
	teamBoardMaxPerPage = 500
	entityTeamBoardCard = "team_board_card"
)

// TeamBoardHandler serves /team-board/cards.
type TeamBoardHandler struct {
	DB *gorm.DB
}

func NewTeamBoardHandler(db *gorm.DB) *TeamBoardHandler {
	return &TeamBoardHandler{DB: db}
}

// teamBoardCardForm documents the POST body (PATCH takes any subset).
type teamBoardCardForm struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
	Priority    string  `json:"priority"`
	AssignedTo  *uint   `json:"assigned_to"`
	DueDate     *string `json:"due_date"`
	Position    float64 `json:"position"`
}

// teamBoardMoveForm is the PATCH /team-board/cards/:id/move body.
type teamBoardMoveForm struct {
	Status   string   `json:"status"`
	Position *float64 `json:"position"`
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// applyTeamBoardKeys lays the keys the body sent over card and returns the
// field errors (nil when valid). create makes title required, an omitted
// status/priority fall back to their defaults and ignores position; a
// patch only touches present keys. Status is applied by the caller
// (setTeamBoardStatus) so the lane bookkeeping lives in one place.
func (h *TeamBoardHandler) applyTeamBoardKeys(keys bodyFields, card *models.TeamBoardCard, create bool) (map[string][]string, *models.TeamBoardStatus, error) {
	fields := map[string][]string{}
	var newStatus *models.TeamBoardStatus

	if create || keys.has("title") {
		var title string
		raw := keys["title"]
		if !isJSONNull(raw) && len(raw) > 0 {
			if err := json.Unmarshal(raw, &title); err != nil {
				fields["title"] = []string{"invalid"}
			}
		}
		title = strings.TrimSpace(title)
		switch {
		case fields["title"] != nil:
		case title == "":
			fields["title"] = []string{"required"}
		case len([]rune(title)) > teamBoardMaxTitle:
			fields["title"] = []string{"too_long"}
		default:
			card.Title = title
		}
	}
	if keys.has("description") {
		var desc string
		if !isJSONNull(keys["description"]) {
			if err := json.Unmarshal(keys["description"], &desc); err != nil {
				fields["description"] = []string{"invalid"}
			}
		}
		card.Description = desc
	}
	if keys.has("priority") {
		var p models.TeamBoardPriority
		if err := json.Unmarshal(keys["priority"], &p); err != nil || (p != "" && !models.IsValidTeamBoardPriority(p)) {
			fields["priority"] = []string{"invalid"}
		} else if p != "" {
			card.Priority = p
		} else if create {
			card.Priority = models.TeamBoardPriorityMedium
		} else {
			fields["priority"] = []string{"invalid"}
		}
	}
	if keys.has("status") {
		var s models.TeamBoardStatus
		if err := json.Unmarshal(keys["status"], &s); err != nil || !models.IsValidTeamBoardStatus(s) {
			fields["status"] = []string{"invalid"}
		} else {
			newStatus = &s
		}
	}
	if keys.has("due_date") {
		var s *string
		if err := json.Unmarshal(keys["due_date"], &s); err != nil {
			fields["due_date"] = []string{"invalid"}
		} else if s == nil || *s == "" {
			card.DueDate = nil
		} else if d, err := calendar.Parse(*s); err != nil {
			fields["due_date"] = []string{"invalid"}
		} else {
			do := models.DateOnly(d)
			card.DueDate = &do
		}
	}
	if keys.has("assigned_to") {
		var id *uint
		if err := json.Unmarshal(keys["assigned_to"], &id); err != nil {
			fields["assigned_to"] = []string{"invalid"}
		} else if !sameAssignee(card.AssignedTo, id) || create {
			if err := validateAssigneeIn(h.DB, id, models.TaskAssigneeRoles); err != nil {
				if err != errInvalidAssignee {
					return nil, nil, err
				}
				fields["assigned_to"] = []string{"invalid"}
			} else {
				card.AssignedTo = id
			}
		}
	}
	if len(fields) == 0 {
		fields = nil
	}
	return fields, newStatus, nil
}

// setTeamBoardLane moves card into status, keeping done_at in step. It
// appends to the end of the new lane unless position is given. Callers pass
// the pre-change status as old.
func (h *TeamBoardHandler) setTeamBoardLane(card *models.TeamBoardCard, status models.TeamBoardStatus, requested *float64) {
	old := card.Status
	card.Status = status
	card.Position = teamBoardLanes.placeOnMove(h.DB, requested, old != status, status, card.Position)
	switch {
	case status == models.TeamBoardStatusDone && old != models.TeamBoardStatusDone:
		now := time.Now()
		card.DoneAt = &now
	case status != models.TeamBoardStatusDone:
		card.DoneAt = nil
	}
}

func teamBoardSnapshot(card models.TeamBoardCard) models.JSONMap {
	return models.JSONMap{
		"title": card.Title, "status": card.Status, "priority": card.Priority,
		"assigned_to": card.AssignedTo, "due_date": card.DueDate,
	}
}

// List godoc
// @Summary List Team Board cards
// @Description Paginated Team Board cards (every authenticated role). Filters: status (a lane), assigned_to (a user id or "unassigned"; anything else is 422 fields.assigned_to), priority, q (title/description substring, case-insensitive), due=overdue (due_date before today, server-local, and not in done), mine=true (assigned to the caller). sort: position (default, then id), created_at, updated_at, due_date, title, prefix - for descending. per_page up to 500 (default 20; a larger or invalid value falls back to 20). api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param status query string false "Lane: todo, in_progress, review or done"
// @Param assigned_to query string false "User id, or unassigned"
// @Param priority query string false "low, medium or high"
// @Param q query string false "Search title/description"
// @Param due query string false "overdue"
// @Param mine query bool false "Only cards assigned to the caller"
// @Param sort query string false "position (default), created_at, updated_at, due_date, title; - prefix = descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 500 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope: data (cards), total, page, per_page, total_page"
// @Failure 422 {object} map[string]interface{} "assigned_to is neither a number nor unassigned"
// @Router /team-board/cards [get]
func (h *TeamBoardHandler) List(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	perPage := c.QueryInt("per_page", 20)
	if perPage < 1 || perPage > teamBoardMaxPerPage {
		perPage = 20
	}
	offset := (page - 1) * perPage

	query := h.DB.Model(&models.TeamBoardCard{})
	if v := c.Query("status"); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := c.Query("priority"); v != "" {
		query = query.Where("priority = ?", v)
	}
	if v := c.Query("assigned_to"); v != "" {
		if v == "unassigned" {
			query = query.Where("assigned_to IS NULL")
		} else if id, err := strconv.ParseUint(v, 10, 64); err == nil {
			query = query.Where("assigned_to = ?", id)
		} else {
			return utils.ValidationError(c, "assigned_to must be a user id or unassigned", map[string][]string{"assigned_to": {"invalid"}})
		}
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(title ILIKE ? ESCAPE '\\' OR description ILIKE ? ESCAPE '\\')", like, like)
	}
	if c.Query("due") == "overdue" {
		query = query.Where("due_date < ? AND status <> ?", calendar.Today(time.Now()).Format("2006-01-02"), models.TeamBoardStatusDone)
	}
	if c.QueryBool("mine") {
		query = query.Where("assigned_to = ?", middleware.CurrentUserID(c))
	}

	var total int64
	query.Count(&total)

	var cards []models.TeamBoardCard
	query = utils.ApplySort(query, c.Query("sort"), map[string]bool{
		"position": true, "created_at": true, "updated_at": true, "due_date": true, "title": true,
	}, "position")
	if err := query.Limit(perPage).Offset(offset).Find(&cards).Error; err != nil {
		return utils.Internal(c, "Failed to list team board cards")
	}
	return utils.List(c, cards, page, perPage, total)
}

// Create godoc
// @Summary Create a Team Board card
// @Description Title is required (trimmed, max 200). status defaults to todo, priority to medium. The card is always appended to the end of its lane (a client position is ignored). assigned_to must be an active user in models.TaskAssigneeRoles. due_date is YYYY-MM-DD. 422 error.fields name each bad field (title required/too_long, status/priority/assigned_to/due_date invalid). Writes a created audit entry. api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body teamBoardCardForm true "Card"
// @Success 201 {object} models.TeamBoardCard
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /team-board/cards [post]
func (h *TeamBoardHandler) Create(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	card := models.TeamBoardCard{Status: models.TeamBoardStatusTodo, Priority: models.TeamBoardPriorityMedium}
	card.CreatedBy = &actorID

	fields, newStatus, err := h.applyTeamBoardKeys(keys, &card, true)
	if err != nil {
		return utils.Internal(c, "Failed to validate the card")
	}
	if fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	status := models.TeamBoardStatusTodo
	if newStatus != nil {
		status = *newStatus
	}
	card.Status = ""
	h.setTeamBoardLane(&card, status, nil)

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&card).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "created", nil, teamBoardSnapshot(card), actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to create team board card")
	}
	return utils.Created(c, card)
}

// Patch godoc
// @Summary Partially update a Team Board card
// @Description Only the keys the JSON body sends change; an omitted key keeps its value and null clears assigned_to / due_date (title cannot be null or empty: 422). A status change behaves like a dropdown move: the card goes to the end of the new lane and completed_at is set (entering done) or cleared (leaving it). position is ignored here (use /move). Any authenticated role may edit. Writes updated (and reassigned / moved) audit entries. api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Card ID"
// @Param body body teamBoardCardForm true "Any subset of the card fields"
// @Success 200 {object} models.TeamBoardCard
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /team-board/cards/{id} [patch]
func (h *TeamBoardHandler) Patch(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	before := card
	actorID := middleware.CurrentUserID(c)

	fields, newStatus, err := h.applyTeamBoardKeys(keys, &card, false)
	if err != nil {
		return utils.Internal(c, "Failed to validate the card")
	}
	if fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	laneChanged := newStatus != nil && *newStatus != card.Status
	if laneChanged {
		h.setTeamBoardLane(&card, *newStatus, nil)
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		card.UpdatedBy = &actorID
		if err := tx.Save(&card).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "updated", teamBoardSnapshot(before), teamBoardSnapshot(card), actorID); err != nil {
			return err
		}
		if laneChanged {
			if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "moved",
				models.JSONMap{"status": before.Status}, models.JSONMap{"status": card.Status}, actorID); err != nil {
				return err
			}
		}
		return auditOwnerChange(tx, entityTeamBoardCard, card.ID, before.AssignedTo, card.AssignedTo, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to update team board card")
	}
	return utils.OK(c, card)
}

// Move godoc
// @Summary Move a Team Board card (drag-and-drop)
// @Description Body {status, position?} like PATCH /deals/{id}/stage: status is the destination lane (required, 422 if invalid); position is the drop point between its new neighbors (|position| at most 1e9, else 422 fields.position out_of_range). Without a position a lane change appends to the end of the lane and a same-lane move keeps it. When the drop lands within 1e-6 of a neighbor the lane is renumbered 1..n in the same transaction and the response carries X-Lane-Rebalanced: true (refetch the lane). completed_at is set on entering done and cleared on leaving it. Any authenticated role. api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Card ID"
// @Param body body teamBoardMoveForm true "Destination lane and drop position"
// @Success 200 {object} models.TeamBoardCard
// @Header 200 {string} X-Lane-Rebalanced "true when the destination lane was renumbered"
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Failure 422 {object} map[string]interface{} "status required/invalid, or position out of range"
// @Router /team-board/cards/{id}/move [patch]
func (h *TeamBoardHandler) Move(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	var form teamBoardMoveForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Status == "" {
		return utils.ValidationError(c, "status is required", map[string][]string{"status": {"required"}})
	}
	status := models.TeamBoardStatus(form.Status)
	if !models.IsValidTeamBoardStatus(status) {
		return utils.ValidationError(c, "status is invalid", map[string][]string{"status": {"invalid"}})
	}
	if err := validateCardPosition(c, form.Position); err != nil {
		return nil
	}

	actorID := middleware.CurrentUserID(c)
	oldStatus := card.Status
	h.setTeamBoardLane(&card, status, form.Position)
	card.UpdatedBy = &actorID

	rebalanced := false
	err := utils.SaveWithAudit(h.DB, func(tx *gorm.DB) error {
		if err := tx.Save(&card).Error; err != nil {
			return err
		}
		var err error
		rebalanced, err = teamBoardLanes.rebalanceIfCrowded(tx, card.Status, card.ID, &card.Position)
		return err
	}, oldStatus != card.Status, entityTeamBoardCard, card.ID, "moved",
		models.JSONMap{"status": oldStatus}, models.JSONMap{"status": card.Status}, actorID)
	if err != nil {
		return utils.Internal(c, "Failed to move team board card")
	}
	if rebalanced {
		c.Set(LaneRebalancedHeader, "true")
	}
	return utils.OK(c, card)
}

// Delete godoc
// @Summary Delete a Team Board card (creator or Admin/Sales Manager)
// @Description Soft-delete (AuditedModel), written to the audit log (action deleted). Only the card's creator, an Admin or a Sales Manager may delete; anyone else is 403. api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Param id path int true "Card ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not the creator or a manager"
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Router /team-board/cards/{id} [delete]
func (h *TeamBoardHandler) Delete(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	isCreator := card.CreatedBy != nil && *card.CreatedBy == actorID
	if !isCreator && !middleware.IsManager(c) {
		return utils.Forbidden(c, "Only the creator or a manager can delete this card")
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, &card, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "deleted", teamBoardSnapshot(card), models.JSONMap{"deleted_by": actorID}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete team board card")
	}
	return utils.NoContent(c)
}
