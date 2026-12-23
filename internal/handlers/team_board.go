package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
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
//
//nolint:unused // referenced only by the swagger @Param annotations
type teamBoardCardForm struct {
	Title string `json:"title"`
	// Description: sanitized HTML or plain text (max 20000 bytes; 422 too_long).
	Description string `json:"description"`
	Status      string `json:"status"`
	Priority    string `json:"priority"`
	// AssignedTo is the legacy single assignee (id = [id], null = []); it is
	// ignored when assignee_ids is sent.
	AssignedTo *uint `json:"assigned_to"`
	// AssigneeIDs: up to 10 unique active users (Admin..Operation, the task
	// assignee roles); PATCH omitted = keep, [] clears.
	AssigneeIDs []uint  `json:"assignee_ids"`
	DueDate     *string `json:"due_date"`
	Position    float64 `json:"position"`
	// Labels: up to 5, each 1..30 characters, unique case-insensitively.
	Labels []string `json:"labels"`
	// Checklist: up to 30 items; items sent without an id get one.
	Checklist []teamBoardChecklistForm `json:"checklist"`
	// Recurrence: none (default), daily, weekly or monthly; needs a due_date.
	Recurrence string `json:"recurrence"`
}

type teamBoardChecklistForm struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// teamBoardMoveForm is the PATCH /team-board/cards/:id/move body.
type teamBoardMoveForm struct {
	Status   string   `json:"status"`
	Position *float64 `json:"position"`
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// newChecklistID is a short random id for a checklist item.
func newChecklistID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// parseTeamBoardLabels validates a labels value: up to 5 labels, each
// trimmed to 1..30 characters, unique case-insensitively. null is [].
func parseTeamBoardLabels(raw json.RawMessage) (pq.StringArray, []string) {
	out := pq.StringArray{}
	if isJSONNull(raw) {
		return out, nil
	}
	var in []string
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, []string{"invalid"}
	}
	codes := map[string]bool{}
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			codes["invalid"] = true
			continue
		case len([]rune(l)) > models.TeamBoardMaxLabelLen:
			codes["too_long"] = true
			continue
		case seen[strings.ToLower(l)]:
			codes["duplicate"] = true
			continue
		}
		seen[strings.ToLower(l)] = true
		out = append(out, l)
	}
	if len(in) > models.TeamBoardMaxLabels {
		codes["too_many"] = true
	}
	if len(codes) == 0 {
		return out, nil
	}
	var list []string
	for _, c := range []string{"invalid", "too_many", "duplicate", "too_long"} {
		if codes[c] {
			list = append(list, c)
		}
	}
	return nil, list
}

// parseTeamBoardChecklist validates a checklist value (up to 30 items, text
// trimmed 1..200) and gives every item without a usable id a fresh one.
func parseTeamBoardChecklist(raw json.RawMessage) (models.TeamBoardChecklist, []string) {
	out := models.TeamBoardChecklist{}
	if isJSONNull(raw) {
		return out, nil
	}
	var in []teamBoardChecklistForm
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, []string{"invalid"}
	}
	codes := map[string]bool{}
	if len(in) > models.TeamBoardMaxChecklistItems {
		codes["too_many"] = true
	}
	seen := map[string]bool{}
	for _, it := range in {
		text := strings.TrimSpace(it.Text)
		switch {
		case text == "":
			codes["invalid"] = true
			continue
		case len([]rune(text)) > models.TeamBoardMaxChecklistText:
			codes["too_long"] = true
			continue
		}
		id := strings.TrimSpace(it.ID)
		if id == "" || len(id) > 32 || seen[id] {
			id = newChecklistID()
			for seen[id] {
				id = newChecklistID()
			}
		}
		seen[id] = true
		out = append(out, models.TeamBoardChecklistItem{ID: id, Text: text, Done: it.Done})
	}
	if len(codes) == 0 {
		return out, nil
	}
	var list []string
	for _, c := range []string{"invalid", "too_many", "too_long"} {
		if codes[c] {
			list = append(list, c)
		}
	}
	return nil, list
}

// applyTeamBoardKeys lays the keys the body sent over card and returns the
// field errors (nil when valid). create makes title required, an omitted
// status/priority fall back to their defaults and ignores position; a
// patch only touches present keys. Status is applied by the caller
// (setTeamBoardLane) so the lane bookkeeping lives in one place.
func (h *TeamBoardHandler) applyTeamBoardKeys(keys bodyFields, card *models.TeamBoardCard, create bool, lanes teamBoardLaneIndex) (map[string][]string, *string, error) {
	fields := map[string][]string{}
	var newStatus *string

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
		// Rich text: sanitized HTML or legacy plain text; empty stores "".
		if desc != card.Description {
			clean, problem := utils.CleanRichText(desc, 0)
			if problem == utils.RichTextTooLong {
				fields["description"] = []string{"too_long"}
			} else {
				desc = clean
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
		var s string
		if err := json.Unmarshal(keys["status"], &s); err != nil || !lanes.valid(s) {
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
	if wanted, errs, ok := parseTeamBoardAssigneeKeys(keys); ok {
		if errs != nil {
			for k, v := range errs {
				fields[k] = v
			}
		} else {
			final, added, _ := teamBoardAssigneeDiff(card.AssigneeIDs, wanted)
			valid, err := validateTeamBoardAssignees(h.DB, added)
			if err != nil {
				return nil, nil, err
			}
			if !valid {
				// The error names the key the client used.
				key := "assignee_ids"
				if !keys.has("assignee_ids") {
					key = "assigned_to"
				}
				fields[key] = []string{"invalid"}
			} else {
				card.AssigneeIDs = final
				card.AssignedTo = firstAssignee(final)
			}
		}
	}
	if keys.has("labels") {
		labels, codes := parseTeamBoardLabels(keys["labels"])
		if codes != nil {
			fields["labels"] = codes
		} else {
			card.Labels = labels
		}
	}
	if keys.has("checklist") {
		items, codes := parseTeamBoardChecklist(keys["checklist"])
		if codes != nil {
			fields["checklist"] = codes
		} else {
			card.Checklist = items
		}
	}
	if keys.has("recurrence") {
		var r models.TeamBoardRecurrence
		if err := json.Unmarshal(keys["recurrence"], &r); err != nil || (r != "" && !models.IsValidTeamBoardRecurrence(r)) || (r == "" && !create) {
			fields["recurrence"] = []string{"invalid"}
		} else if r == "" {
			card.Recurrence = models.TeamBoardRecurrenceNone
		} else {
			card.Recurrence = r
		}
	}
	if fields["recurrence"] == nil && card.Recurrence != "" && card.Recurrence != models.TeamBoardRecurrenceNone && card.DueDate == nil {
		fields["recurrence"] = []string{"due_date_required"}
	}
	if len(fields) == 0 {
		fields = nil
	}
	return fields, newStatus, nil
}

// setTeamBoardLane moves card into status, keeping completed_at in step. It
// appends to the end of the new lane unless position is given. It reports
// whether the card entered a done lane from another lane.
func (h *TeamBoardHandler) setTeamBoardLane(card *models.TeamBoardCard, status string, requested *float64, lanes teamBoardLaneIndex) (enteredDone bool) {
	old := card.Status
	card.Status = status
	card.Position = teamBoardLanes.placeOnMove(h.DB, requested, old != status, status, card.Position)
	oldDone, newDone := lanes.isDone(old), lanes.isDone(status)
	switch {
	case newDone && !oldDone:
		// Postgres keeps microseconds; Linux clocks read nanoseconds. Truncate so
		// this response and later reads return the same completed_at.
		now := time.Now().Truncate(time.Microsecond)
		card.DoneAt = &now
		return old != ""
	case !newDone:
		card.DoneAt = nil
	}
	return false
}

func teamBoardSnapshot(card models.TeamBoardCard) models.JSONMap {
	return models.JSONMap{
		"title": card.Title, "status": card.Status, "priority": card.Priority,
		"assigned_to": card.AssignedTo, "assignee_ids": card.AssigneeIDs, "due_date": card.DueDate,
		"labels": card.Labels, "checklist": card.Checklist, "recurrence": card.Recurrence,
	}
}

// teamBoardChangedFields names the card fields an edit changed, apart from
// status and assigned_to (those have their own moved/reassigned entries).
// Never values: a description is only ever named.
func teamBoardChangedFields(before, after models.TeamBoardCard) []string {
	var changed []string
	add := func(name string, differs bool) {
		if differs {
			changed = append(changed, name)
		}
	}
	add("title", before.Title != after.Title)
	add("description", before.Description != after.Description)
	add("priority", before.Priority != after.Priority)
	add("due_date", !sameDueDate(before.DueDate, after.DueDate))
	bl, _ := json.Marshal(before.Labels)
	al, _ := json.Marshal(after.Labels)
	add("labels", string(bl) != string(al))
	bc, _ := json.Marshal(before.Checklist)
	ac, _ := json.Marshal(after.Checklist)
	add("checklist", string(bc) != string(ac))
	add("recurrence", before.Recurrence != after.Recurrence)
	return changed
}

func sameDueDate(a, b *models.DateOnly) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Time().Equal(b.Time())
}

// addTeamBoardPeriod advances d by n recurrence periods; monthly clamps to
// the month end (31 Jan + 1 month = 28/29 Feb).
func addTeamBoardPeriod(d time.Time, r models.TeamBoardRecurrence, n int) time.Time {
	switch r {
	case models.TeamBoardRecurrenceDaily:
		return d.AddDate(0, 0, n)
	case models.TeamBoardRecurrenceWeekly:
		return d.AddDate(0, 0, 7*n)
	}
	first := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, n, 0)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d.Day(), last), 0, 0, 0, 0, time.UTC)
}

// nextTeamBoardDue is due advanced one period, then further while it is
// before today.
func nextTeamBoardDue(due time.Time, r models.TeamBoardRecurrence, today time.Time) time.Time {
	n := 1
	next := addTeamBoardPeriod(due, r, n)
	for next.Before(today) {
		n++
		next = addTeamBoardPeriod(due, r, n)
	}
	return next
}

// spawnRecurringTeamBoardCard runs in the transaction that moved card into a
// done lane: it creates the next occurrence (open default lane, end of lane,
// checklist reset) and reverts card's recurrence to none so reopening and
// finishing it again never spawns twice. A card without a due date (not
// possible while recurring) spawns nothing.
func spawnRecurringTeamBoardCard(tx *gorm.DB, card *models.TeamBoardCard, lanes teamBoardLaneIndex, actorID uint) error {
	if card.Recurrence == models.TeamBoardRecurrenceNone || card.Recurrence == "" || card.DueDate == nil {
		return nil
	}
	lane := lanes.defaultKey()
	if lane == "" {
		return nil
	}
	checklist := make(models.TeamBoardChecklist, len(card.Checklist))
	for i, it := range card.Checklist {
		checklist[i] = models.TeamBoardChecklistItem{ID: it.ID, Text: it.Text}
	}
	due := models.DateOnly(nextTeamBoardDue(card.DueDate.Time(), card.Recurrence, calendar.Today(time.Now())))
	next := models.TeamBoardCard{
		Title: card.Title, Description: card.Description, Status: lane, Priority: card.Priority,
		AssignedTo: firstAssignee(card.AssigneeIDs), AssigneeIDs: append([]uint{}, card.AssigneeIDs...), DueDate: &due, Labels: append(pq.StringArray{}, card.Labels...),
		Checklist: checklist, Recurrence: card.Recurrence,
		Position: teamBoardLanes.next(tx, lane),
	}
	next.CreatedBy = card.CreatedBy
	if err := tx.Create(&next).Error; err != nil {
		return err
	}
	after := teamBoardSnapshot(next)
	after["recurred_from"] = card.ID
	after["note"] = "Recurred from card #" + strconv.FormatUint(uint64(card.ID), 10)
	if err := utils.WriteAuditLog(tx, entityTeamBoardCard, next.ID, "created", nil, after, actorID); err != nil {
		return err
	}
	if err := writeTeamBoardAssignees(tx, next.ID, next.AssigneeIDs, nil); err != nil {
		return err
	}
	if err := notifyTeamCardAssigned(tx, next, next.AssigneeIDs, actorID); err != nil {
		return err
	}
	card.Recurrence = models.TeamBoardRecurrenceNone
	return tx.Model(card).UpdateColumn("recurrence", models.TeamBoardRecurrenceNone).Error
}

// fillTeamBoardCounts sets comment_count and attachment_count on cards, two
// grouped queries for the whole page.
func fillTeamBoardCounts(db *gorm.DB, cards []models.TeamBoardCard) {
	if len(cards) == 0 {
		return
	}
	fillTeamBoardAssignees(db, cards)
	ids := make([]uint, len(cards))
	for i := range cards {
		ids[i] = cards[i].ID
	}
	var comments, attachments []struct {
		ID uint
		N  int64
	}
	db.Model(&models.TeamBoardComment{}).Select("card_id AS id, COUNT(*) AS n").Where("card_id IN ?", ids).Group("card_id").Scan(&comments)
	db.Model(&models.Attachment{}).Select("related_id AS id, COUNT(*) AS n").
		Where("related_type = ? AND related_id IN ?", models.AttachmentRelatedTeamCard, ids).Group("related_id").Scan(&attachments)
	cm, at := map[uint]int64{}, map[uint]int64{}
	for _, r := range comments {
		cm[r.ID] = r.N
	}
	for _, r := range attachments {
		at[r.ID] = r.N
	}
	for i := range cards {
		cards[i].CommentCount, cards[i].AttachmentCount = cm[cards[i].ID], at[cards[i].ID]
	}
}

func withTeamBoardCounts(db *gorm.DB, card models.TeamBoardCard) models.TeamBoardCard {
	one := []models.TeamBoardCard{card}
	fillTeamBoardCounts(db, one)
	return one[0]
}

// laneClause is "col IN (keys)" / "col NOT IN (keys)" that stays valid for
// an empty key list.
func laneClause(col string, keys []string, in bool) (string, []interface{}) {
	if len(keys) == 0 {
		if in {
			return "FALSE", nil
		}
		return "TRUE", nil
	}
	op := " NOT IN ?"
	if in {
		op = " IN ?"
	}
	return col + op, []interface{}{keys}
}

// List godoc
// @Summary List Team Board cards
// @Description Paginated Team Board cards (every authenticated role). Filters: status (a lane key), assigned_to (a user id: cards with that user among their assignees, or "unassigned": cards with no assignees; anything else is 422 fields.assigned_to), priority, q (title/description substring, case-insensitive), due=overdue (due_date before today, server-local, card not in a done lane) or due=soon (today up to and including today+3 days, not in a done lane), mine=true (the caller is among the assignees), label (exact, case-insensitive), done_within_days=N (integer >= 1, else 422: drops cards in a done lane whose completed_at is older than N days; other cards and cards without completed_at are kept; total reflects it). sort: position (default, then id), created_at, updated_at, due_date, title, prefix - for descending. per_page up to 500 (default 20; a larger or invalid value falls back to 20). api-system-spec.md §7.9.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param status query string false "Lane key"
// @Param assigned_to query string false "User id, or unassigned"
// @Param priority query string false "low, medium or high"
// @Param q query string false "Search title/description"
// @Param due query string false "overdue or soon"
// @Param mine query bool false "Only cards the caller is an assignee of"
// @Param label query string false "Exact label, case-insensitive"
// @Param done_within_days query int false "Hide done-lane cards completed more than N days ago"
// @Param sort query string false "position (default), created_at, updated_at, due_date, title; - prefix = descending"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 500 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope: data (cards), total, page, per_page, total_page"
// @Failure 422 {object} map[string]interface{} "assigned_to is neither a number nor unassigned, or done_within_days is not an integer >= 1"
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
	lanes := loadTeamBoardLanes(h.DB)
	doneKeys := lanes.doneKeys()

	query := h.DB.Model(&models.TeamBoardCard{})
	if v := c.Query("status"); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := c.Query("priority"); v != "" {
		query = query.Where("priority = ?", v)
	}
	if v := c.Query("assigned_to"); v != "" {
		if v == "unassigned" {
			query = query.Where("NOT EXISTS (SELECT 1 FROM team_board_card_assignees a WHERE a.card_id = team_board_cards.id)")
		} else if id, err := strconv.ParseUint(v, 10, 64); err == nil {
			query = query.Where("EXISTS (SELECT 1 FROM team_board_card_assignees a WHERE a.card_id = team_board_cards.id AND a.user_id = ?)", id)
		} else {
			return utils.ValidationError(c, "assigned_to must be a user id or unassigned", map[string][]string{"assigned_to": {"invalid"}})
		}
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(title ILIKE ? ESCAPE '\\' OR regexp_replace(description, '<[^>]*>', '', 'g') ILIKE ? ESCAPE '\\')", like, like)
	}
	today := calendar.Today(time.Now())
	switch c.Query("due") {
	case "overdue":
		clause, args := laneClause("status", doneKeys, false)
		query = query.Where("due_date < ? AND "+clause, append([]interface{}{today.Format("2006-01-02")}, args...)...)
	case "soon":
		clause, args := laneClause("status", doneKeys, false)
		query = query.Where("due_date >= ? AND due_date <= ? AND "+clause,
			append([]interface{}{today.Format("2006-01-02"), today.AddDate(0, 0, 3).Format("2006-01-02")}, args...)...)
	}
	if c.QueryBool("mine") {
		query = query.Where("EXISTS (SELECT 1 FROM team_board_card_assignees a WHERE a.card_id = team_board_cards.id AND a.user_id = ?)", middleware.CurrentUserID(c))
	}
	if v := strings.TrimSpace(c.Query("label")); v != "" {
		query = query.Where("EXISTS (SELECT 1 FROM unnest(team_board_cards.labels) AS l WHERE LOWER(l) = LOWER(?))", v)
	}
	if v := c.Query("done_within_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return utils.ValidationError(c, "done_within_days must be an integer of at least 1", map[string][]string{"done_within_days": {"invalid"}})
		}
		if len(doneKeys) > 0 {
			cutoff := time.Now().Add(-time.Duration(n) * 24 * time.Hour)
			query = query.Where("NOT (status IN ? AND done_at IS NOT NULL AND done_at < ?)", doneKeys, cutoff)
		}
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
	fillTeamBoardCounts(h.DB, cards)
	return utils.List(c, cards, page, perPage, total)
}

// Get godoc
// @Summary Get a Team Board card
// @Description One card with its comment_count and attachment_count (every authenticated role).
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Success 200 {object} models.TeamBoardCard
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Router /team-board/cards/{id} [get]
func (h *TeamBoardHandler) Get(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	return utils.OK(c, withTeamBoardCounts(h.DB, card))
}

// Create godoc
// @Summary Create a Team Board card
// @Description Title is required (trimmed, max 200). status (a lane key) defaults to the first active non-done lane, priority to medium. The card is always appended to the end of its lane (a client position is ignored). assignee_ids (max 10, unique, each an active user in models.TaskAssigneeRoles) sets the assignees, all equal; every one except the caller is notified (team_card_assigned). The legacy assigned_to (id = [id], null = []) still works when assignee_ids is absent. The card JSON carries assignee_ids (never null, in the order added) and assigned_to (the first of them or null). due_date is YYYY-MM-DD. labels (max 5, 1..30 chars, unique ignoring case), checklist (max 30 items, text 1..200; ids are assigned to items without one), recurrence (none/daily/weekly/monthly; not none needs due_date). 422 error.fields name each bad field (title required/too_long, status/priority/assigned_to/due_date invalid, assignee_ids invalid/too_many/duplicate, labels invalid/too_many/duplicate/too_long, checklist invalid/too_many/too_long, recurrence invalid/due_date_required). Writes a created audit entry. api-system-spec.md §7.9.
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
	lanes := loadTeamBoardLanes(h.DB)
	card := models.TeamBoardCard{Priority: models.TeamBoardPriorityMedium, Recurrence: models.TeamBoardRecurrenceNone}
	card.CreatedBy = &actorID

	fields, newStatus, err := h.applyTeamBoardKeys(keys, &card, true, lanes)
	if err != nil {
		return utils.Internal(c, "Failed to validate the card")
	}
	if fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	status := lanes.defaultKey()
	if newStatus != nil {
		status = *newStatus
	}
	if status == "" {
		return utils.Internal(c, "No active lane to create the card in")
	}
	card.Status = ""
	h.setTeamBoardLane(&card, status, nil, lanes)

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&card).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "created", nil, teamBoardSnapshot(card), actorID); err != nil {
			return err
		}
		if err := writeTeamBoardAssignees(tx, card.ID, card.AssigneeIDs, nil); err != nil {
			return err
		}
		return notifyTeamCardAssigned(tx, card, card.AssigneeIDs, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to create team board card")
	}
	return utils.Created(c, card)
}

// Patch godoc
// @Summary Partially update a Team Board card
// @Description Only the keys the JSON body sends change; an omitted key keeps its value and null clears due_date, assignee_ids: [] (or legacy assigned_to: null) clears the assignees, an omitted assignee key keeps them (title cannot be null or empty: 422). labels and checklist replace the whole list ([] clears). A status change behaves like a dropdown move: the card goes to the end of the new lane and completed_at is set (entering a done lane) or cleared (leaving it); entering a done lane with recurrence not none also creates the next occurrence (see the spec) and reverts this card's recurrence to none. Clearing due_date on a recurring card is 422 fields.recurrence due_date_required. position is ignored here (use /move). Any authenticated role may edit. Writes updated (changed field names only), moved and one reassigned audit entry per assignee change ({added, removed} user ids); users newly added other than the caller are notified, nobody is re-notified for staying. api-system-spec.md §7.9.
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
	one := []models.TeamBoardCard{card}
	fillTeamBoardAssignees(h.DB, one)
	card = one[0]
	before := card
	actorID := middleware.CurrentUserID(c)
	lanes := loadTeamBoardLanes(h.DB)

	fields, newStatus, err := h.applyTeamBoardKeys(keys, &card, false, lanes)
	if err != nil {
		return utils.Internal(c, "Failed to validate the card")
	}
	if fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	laneChanged := newStatus != nil && *newStatus != card.Status
	enteredDone := false
	if laneChanged {
		enteredDone = h.setTeamBoardLane(&card, *newStatus, nil, lanes)
	}
	changed := teamBoardChangedFields(before, card)
	_, added, removed := teamBoardAssigneeDiff(before.AssigneeIDs, card.AssigneeIDs)

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		card.UpdatedBy = &actorID
		if err := tx.Save(&card).Error; err != nil {
			return err
		}
		if len(changed) > 0 {
			after := teamBoardSnapshot(card)
			after["changed"] = changed
			if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "updated", teamBoardSnapshot(before), after, actorID); err != nil {
				return err
			}
		}
		if laneChanged {
			if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "moved",
				models.JSONMap{"status": before.Status}, models.JSONMap{"status": card.Status}, actorID); err != nil {
				return err
			}
		}
		if len(added)+len(removed) > 0 {
			if err := writeTeamBoardAssignees(tx, card.ID, added, removed); err != nil {
				return err
			}
			if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "reassigned",
				models.JSONMap{"assignee_ids": before.AssigneeIDs},
				models.JSONMap{"assignee_ids": card.AssigneeIDs, "added": added, "removed": removed}, actorID); err != nil {
				return err
			}
			if err := notifyTeamCardAssigned(tx, card, added, actorID); err != nil {
				return err
			}
		}
		if enteredDone {
			return spawnRecurringTeamBoardCard(tx, &card, lanes, actorID)
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to update team board card")
	}
	return utils.OK(c, withTeamBoardCounts(h.DB, card))
}

// Move godoc
// @Summary Move a Team Board card (drag-and-drop)
// @Description Body {status, position?} like PATCH /deals/{id}/stage: status is the destination lane key (required, 422 if not an active lane); position is the drop point between its new neighbors (|position| at most 1e9, else 422 fields.position out_of_range). Without a position a lane change appends to the end of the lane and a same-lane move keeps it. When the drop lands within 1e-6 of a neighbor the lane is renumbered 1..n in the same transaction and the response carries X-Lane-Rebalanced: true (refetch the lane). completed_at is set on entering a done lane and cleared on leaving it; entering a done lane with recurrence not none creates the next occurrence (the response is still the moved card; refetch to see the new one). Any authenticated role. api-system-spec.md §7.9.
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
	fillTeamBoardAssigneesOne(h.DB, &card)
	var form teamBoardMoveForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Status == "" {
		return utils.ValidationError(c, "status is required", map[string][]string{"status": {"required"}})
	}
	lanes := loadTeamBoardLanes(h.DB)
	if !lanes.valid(form.Status) {
		return utils.ValidationError(c, "status is invalid", map[string][]string{"status": {"invalid"}})
	}
	if err := validateCardPosition(c, form.Position); err != nil {
		return nil
	}

	actorID := middleware.CurrentUserID(c)
	oldStatus := card.Status
	enteredDone := h.setTeamBoardLane(&card, form.Status, form.Position, lanes)
	card.UpdatedBy = &actorID

	rebalanced := false
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&card).Error; err != nil {
			return err
		}
		var err error
		rebalanced, err = teamBoardLanes.rebalanceIfCrowded(tx, card.Status, card.ID, &card.Position)
		if err != nil {
			return err
		}
		if oldStatus != card.Status {
			if err := utils.WriteAuditLog(tx, entityTeamBoardCard, card.ID, "moved",
				models.JSONMap{"status": oldStatus}, models.JSONMap{"status": card.Status}, actorID); err != nil {
				return err
			}
		}
		if enteredDone {
			return spawnRecurringTeamBoardCard(tx, &card, lanes, actorID)
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to move team board card")
	}
	if rebalanced {
		c.Set(LaneRebalancedHeader, "true")
	}
	return utils.OK(c, withTeamBoardCounts(h.DB, card))
}

// Delete godoc
// @Summary Delete a Team Board card (creator or Admin/Sales Manager)
// @Description Soft-delete (AuditedModel), written to the audit log (action deleted); it then shows in GET /team-board/cards/trash for Admin/Sales Manager, who can restore it. Only the card's creator, an Admin or a Sales Manager may delete; anyone else is 403. api-system-spec.md §7.9.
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
	fillTeamBoardAssigneesOne(h.DB, &card)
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
