package handlers

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Team Board lanes (api-system-spec.md §7.9): Admin-configurable lanes
// replacing the old fixed list. Cards store the lane's immutable key in
// their status.

// teamBoardLaneIndex is every lane, loaded once per request.
type teamBoardLaneIndex struct {
	all []models.TeamBoardLane // sort_order, id
}

func loadTeamBoardLanes(db *gorm.DB) teamBoardLaneIndex {
	var lanes []models.TeamBoardLane
	db.Order("sort_order ASC, id ASC").Find(&lanes)
	return teamBoardLaneIndex{all: lanes}
}

func (ix teamBoardLaneIndex) find(key string) *models.TeamBoardLane {
	for i := range ix.all {
		if ix.all[i].Key == key {
			return &ix.all[i]
		}
	}
	return nil
}

// valid reports whether key is an active lane (what a card may move into).
func (ix teamBoardLaneIndex) valid(key string) bool {
	l := ix.find(key)
	return l != nil && l.IsActive
}

// isDone reports whether key is a done lane (active or not).
func (ix teamBoardLaneIndex) isDone(key string) bool {
	l := ix.find(key)
	return l != nil && l.IsDone
}

// doneKeys lists every done lane's key.
func (ix teamBoardLaneIndex) doneKeys() []string {
	var keys []string
	for _, l := range ix.all {
		if l.IsDone {
			keys = append(keys, l.Key)
		}
	}
	return keys
}

// defaultKey is the first active non-done lane ("" when there is none).
func (ix teamBoardLaneIndex) defaultKey() string {
	for _, l := range ix.all {
		if l.IsActive && !l.IsDone {
			return l.Key
		}
	}
	return ""
}

// TeamBoardLaneHandler serves GET /team-board/lanes and /admin/team-board-lanes.
type TeamBoardLaneHandler struct {
	DB *gorm.DB
}

func NewTeamBoardLaneHandler(db *gorm.DB) *TeamBoardLaneHandler {
	return &TeamBoardLaneHandler{DB: db}
}

// withCardCounts fills CardCount (live cards) on lanes.
func (h *TeamBoardLaneHandler) withCardCounts(lanes []models.TeamBoardLane) []models.TeamBoardLane {
	var rows []struct {
		Status string
		N      int64
	}
	h.DB.Model(&models.TeamBoardCard{}).Select("status, COUNT(*) AS n").Group("status").Scan(&rows)
	counts := map[string]int64{}
	for _, r := range rows {
		counts[r.Status] = r.N
	}
	for i := range lanes {
		lanes[i].CardCount = counts[lanes[i].Key]
	}
	return lanes
}

// ListActive godoc
// @Summary List Team Board lanes
// @Description Active lanes by sort_order (every authenticated role). Admin may add include_inactive=true to also get deactivated lanes. data[].key is what a card's status holds.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param include_inactive query bool false "Admin only: include inactive lanes"
// @Success 200 {object} map[string]interface{} "data: lanes"
// @Router /team-board/lanes [get]
func (h *TeamBoardLaneHandler) ListActive(c *fiber.Ctx) error {
	query := h.DB.Order("sort_order ASC, id ASC")
	if !(c.QueryBool("include_inactive") && middleware.CurrentRole(c) == models.RoleAdmin) {
		query = query.Where("is_active = ?", true)
	}
	var lanes []models.TeamBoardLane
	if err := query.Find(&lanes).Error; err != nil {
		return utils.Internal(c, "Failed to list team board lanes")
	}
	return utils.OK(c, h.withCardCounts(lanes))
}

// List godoc
// @Summary List Team Board lanes (admin view)
// @Description Every lane, active and inactive, by sort_order, with card_count (live cards in it). Open to every role like /admin/lead-stages.
// @Tags admin/team-board-lanes
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.TeamBoardLane
// @Router /admin/team-board-lanes [get]
func (h *TeamBoardLaneHandler) List(c *fiber.Ctx) error {
	var lanes []models.TeamBoardLane
	if err := h.DB.Order("sort_order ASC, id ASC").Find(&lanes).Error; err != nil {
		return utils.Internal(c, "Failed to list team board lanes")
	}
	return utils.OK(c, h.withCardCounts(lanes))
}

type teamBoardLaneForm struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Color       *string `json:"color"`
	IsDone      *bool   `json:"is_done"`
	IsActive    *bool   `json:"is_active"`
	SortOrder   *int    `json:"sort_order"`
}

var laneColorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// validate trims the form and returns the 422 fields (nil when valid).
func (f *teamBoardLaneForm) validate() map[string][]string {
	fields := map[string][]string{}
	f.Name = strings.TrimSpace(f.Name)
	switch n := utf8.RuneCountInString(f.Name); {
	case n == 0:
		fields["name"] = []string{"required"}
	case n > models.TeamBoardMaxLaneName:
		fields["name"] = []string{"too_long"}
	}
	if f.Description != nil {
		d := strings.TrimSpace(*f.Description)
		f.Description = &d
		if utf8.RuneCountInString(d) > models.TeamBoardMaxLaneDesc {
			fields["description"] = []string{"too_long"}
		}
	}
	if f.Color != nil {
		col := strings.ToUpper(strings.TrimSpace(*f.Color))
		f.Color = &col
		if !laneColorRe.MatchString(col) {
			fields["color"] = []string{"invalid"}
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// laneSlug turns a name into a key: lowercase ASCII letters/digits joined by
// underscores, at most 32 characters; "" when nothing usable is left (Thai
// names, symbols only).
func laneSlug(name string) string {
	var b strings.Builder
	pendingSep := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingSep && b.Len() > 0 {
				b.WriteByte('_')
			}
			pendingSep = false
			b.WriteRune(r)
		} else {
			pendingSep = true
		}
	}
	s := b.String()
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "_")
	}
	return s
}

// laneStateError returns the 409 code (and message) when the lanes, as they
// would be after the change, leave no active done lane or no active open one.
func laneStateError(lanes []models.TeamBoardLane) (code, msg string) {
	done, open := 0, 0
	for _, l := range lanes {
		if !l.IsActive {
			continue
		}
		if l.IsDone {
			done++
		} else {
			open++
		}
	}
	if done == 0 {
		return "LAST_DONE_LANE", "The board needs at least one active done lane"
	}
	if open == 0 {
		return "LAST_OPEN_LANE", "The board needs at least one active lane that is not a done lane"
	}
	return "", ""
}

func (h *TeamBoardLaneHandler) liveCards(db *gorm.DB, key string) int64 {
	var n int64
	db.Model(&models.TeamBoardCard{}).Where("status = ?", key).Count(&n)
	return n
}

// Create godoc
// @Summary Create a Team Board lane
// @Description Admin-only. name 1..40 (required), description 0..120, color #RRGGBB (default #5B5FE9; else 422), is_done (default false), optional sort_order (default: after the last lane). The key is generated from the name (lowercase letters/digits and underscores, up to 32 chars; lane_<id> when the name has no usable slug or the slug is taken) and never changes.
// @Tags admin/team-board-lanes
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body teamBoardLaneForm true "Lane fields"
// @Success 201 {object} models.TeamBoardLane
// @Failure 422 {object} map[string]interface{}
// @Router /admin/team-board-lanes [post]
func (h *TeamBoardLaneHandler) Create(c *fiber.Ctx) error {
	var form teamBoardLaneForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := form.validate(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	lane := models.TeamBoardLane{
		Name: form.Name, Color: models.TeamBoardDefaultLaneColor,
		IsDone: form.IsDone != nil && *form.IsDone, IsActive: form.IsActive == nil || *form.IsActive,
	}
	if form.Description != nil {
		lane.Description = *form.Description
	}
	if form.Color != nil {
		lane.Color = *form.Color
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if form.SortOrder != nil {
			lane.SortOrder = *form.SortOrder
		} else {
			var max int
			tx.Model(&models.TeamBoardLane{}).Select("COALESCE(MAX(sort_order), 0)").Scan(&max)
			lane.SortOrder = max + 1
		}
		key := laneSlug(lane.Name)
		var taken int64
		if key != "" {
			tx.Model(&models.TeamBoardLane{}).Where("key = ?", key).Count(&taken)
		}
		pending := key == "" || taken > 0
		if pending {
			key = "pending_" + newChecklistID() + newChecklistID()
		}
		lane.Key = key
		if err := utils.CreateKeepingFalse(tx, &lane); err != nil {
			return err
		}
		if pending {
			lane.Key = fmt.Sprintf("lane_%d", lane.ID)
			return tx.Model(&lane).UpdateColumn("key", lane.Key).Error
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to create team board lane")
	}
	lane.CardCount = 0
	return utils.Created(c, lane)
}

// Update godoc
// @Summary Update a Team Board lane
// @Description Admin-only, PUT and PATCH alike: name (required), description, color, is_done, is_active, sort_order; an omitted optional key keeps its value. The key never changes. 409 LANE_NOT_EMPTY when deactivating a lane that still holds cards; 409 LAST_DONE_LANE / LAST_OPEN_LANE when the change would leave no active done lane or no active non-done lane. Changing is_done on a lane that holds cards re-derives nothing: the cards' completed_at stays as it was.
// @Tags admin/team-board-lanes
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lane ID"
// @Param body body teamBoardLaneForm true "Lane fields"
// @Success 200 {object} models.TeamBoardLane
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{} "LANE_NOT_EMPTY, LAST_DONE_LANE or LAST_OPEN_LANE"
// @Failure 422 {object} map[string]interface{}
// @Router /admin/team-board-lanes/{id} [put]
func (h *TeamBoardLaneHandler) Update(c *fiber.Ctx) error {
	var lane models.TeamBoardLane
	if err := utils.FindByID(c, h.DB, &lane, "Lane not found"); err != nil {
		return nil
	}
	var form teamBoardLaneForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := form.validate(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	wasActive := lane.IsActive
	lane.Name = form.Name
	if form.Description != nil {
		lane.Description = *form.Description
	}
	if form.Color != nil {
		lane.Color = *form.Color
	}
	if form.IsDone != nil {
		lane.IsDone = *form.IsDone
	}
	if form.IsActive != nil {
		lane.IsActive = *form.IsActive
	}
	if form.SortOrder != nil {
		lane.SortOrder = *form.SortOrder
	}

	if wasActive && !lane.IsActive && h.liveCards(h.DB, lane.Key) > 0 {
		return utils.ErrorResponse(c, fiber.StatusConflict, "LANE_NOT_EMPTY", "Move this lane's cards elsewhere before deactivating it")
	}
	state := loadTeamBoardLanes(h.DB).all
	for i := range state {
		if state[i].ID == lane.ID {
			state[i] = lane
		}
	}
	if code, msg := laneStateError(state); code != "" {
		return utils.ErrorResponse(c, fiber.StatusConflict, code, msg)
	}
	if err := h.DB.Save(&lane).Error; err != nil {
		return utils.Internal(c, "Failed to update team board lane")
	}
	lane.CardCount = h.liveCards(h.DB, lane.Key)
	return utils.OK(c, lane)
}

// Delete godoc
// @Summary Delete a Team Board lane
// @Description Admin-only. Removes the lane. 409 LANE_NOT_EMPTY while it holds cards (move them first), 409 LAST_DONE_LANE / LAST_OPEN_LANE when it is the last active done / non-done lane.
// @Tags admin/team-board-lanes
// @Security BearerAuth
// @Param id path int true "Lane ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{} "LANE_NOT_EMPTY, LAST_DONE_LANE or LAST_OPEN_LANE"
// @Router /admin/team-board-lanes/{id} [delete]
func (h *TeamBoardLaneHandler) Delete(c *fiber.Ctx) error {
	var lane models.TeamBoardLane
	if err := utils.FindByID(c, h.DB, &lane, "Lane not found"); err != nil {
		return nil
	}
	if h.liveCards(h.DB, lane.Key) > 0 {
		return utils.ErrorResponse(c, fiber.StatusConflict, "LANE_NOT_EMPTY", "Move this lane's cards elsewhere before deleting it")
	}
	var rest []models.TeamBoardLane
	for _, l := range loadTeamBoardLanes(h.DB).all {
		if l.ID != lane.ID {
			rest = append(rest, l)
		}
	}
	if code, msg := laneStateError(rest); code != "" {
		return utils.ErrorResponse(c, fiber.StatusConflict, code, msg)
	}
	if err := h.DB.Delete(&lane).Error; err != nil {
		return utils.Internal(c, "Failed to delete team board lane")
	}
	return utils.NoContent(c)
}
