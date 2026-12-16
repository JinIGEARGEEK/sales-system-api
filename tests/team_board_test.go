package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/handlers"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

const teamBoardPath = "/api/v1/team-board/cards"

type tbEnv struct {
	t   *testing.T
	app *fiber.App
}

type tbCard struct {
	ID          uint    `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
	Priority    string  `json:"priority"`
	AssignedTo  *uint   `json:"assigned_to"`
	AssigneeIDs []uint  `json:"assignee_ids"`
	DueDate     *string `json:"due_date"`
	Position    float64 `json:"position"`
	CompletedAt *string `json:"completed_at"`
	CreatedBy   *uint   `json:"created_by"`

	Labels    []string `json:"labels"`
	Checklist []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
		Done bool   `json:"done"`
	} `json:"checklist"`
	Recurrence      string `json:"recurrence"`
	CommentCount    int64  `json:"comment_count"`
	AttachmentCount int64  `json:"attachment_count"`
}

func (e tbEnv) call(u *models.User, method, path string, body interface{}) (*http.Response, tbCard, sessionErrBody) {
	e.t.Helper()
	var out struct {
		sessionErrBody
		Data tbCard `json:"data"`
	}
	req := testutil.AuthRequest(e.t, method, path, body, u.ID, u.Role)
	resp, err := e.app.Test(req, -1)
	require.NoError(e.t, err)
	if resp.StatusCode != http.StatusNoContent {
		testutil.DecodeJSON(e.t, resp, &out)
	}
	return resp, out.Data, out.sessionErrBody
}

func (e tbEnv) create(u *models.User, body map[string]interface{}) tbCard {
	e.t.Helper()
	resp, card, _ := e.call(u, http.MethodPost, teamBoardPath, body)
	require.Equal(e.t, http.StatusCreated, resp.StatusCode)
	return card
}

func TestTeamBoard_CreateAndValidation(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	op := testutil.CreateUser(t, db, models.RoleOperation)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).Update("is_active", false).Error)

	c1 := e.create(op, map[string]interface{}{"title": "  Pack boxes  ", "position": 99})
	assert.Equal(t, "Pack boxes", c1.Title)
	assert.Equal(t, "todo", c1.Status)
	assert.Equal(t, "medium", c1.Priority)
	assert.Equal(t, "", c1.Description)
	assert.Equal(t, 1.0, c1.Position, "client position is ignored, card appended")
	assert.Nil(t, c1.AssignedTo)
	assert.Nil(t, c1.DueDate)
	assert.Nil(t, c1.CompletedAt)
	require.NotNil(t, c1.CreatedBy)
	assert.Equal(t, op.ID, *c1.CreatedBy)

	c2 := e.create(op, map[string]interface{}{"title": "Ship", "status": "done", "priority": "high", "due_date": "2026-12-31", "assigned_to": op.ID})
	assert.Equal(t, 1.0, c2.Position, "positions are per lane")
	assert.NotNil(t, c2.CompletedAt, "created in done sets completed_at")
	require.NotNil(t, c2.DueDate)
	assert.Equal(t, "2026-12-31", *c2.DueDate)
	assert.Equal(t, 2.0, e.create(op, map[string]interface{}{"title": "Second todo"}).Position)

	for name, tc := range map[string]struct {
		body  map[string]interface{}
		field string
	}{
		"missing title":    {map[string]interface{}{}, "title"},
		"blank title":      {map[string]interface{}{"title": "   "}, "title"},
		"long title":       {map[string]interface{}{"title": string(make([]rune, 201))}, "title"},
		"bad status":       {map[string]interface{}{"title": "x", "status": "nope"}, "status"},
		"bad priority":     {map[string]interface{}{"title": "x", "priority": "urgent"}, "priority"},
		"bad due":          {map[string]interface{}{"title": "x", "due_date": "31/12/2026"}, "due_date"},
		"missing assignee": {map[string]interface{}{"title": "x", "assigned_to": 99999}, "assigned_to"},
		"inactive user":    {map[string]interface{}{"title": "x", "assigned_to": inactive.ID}, "assigned_to"},
	} {
		if name == "long title" {
			b := make([]byte, 201)
			for i := range b {
				b[i] = 'a'
			}
			tc.body["title"] = string(b)
		}
		resp, _, errBody := e.call(op, http.MethodPost, teamBoardPath, tc.body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.True(t, errField(errBody, tc.field), name)
	}
	var n int64
	require.NoError(t, db.Model(&models.TeamBoardCard{}).Count(&n).Error)
	assert.EqualValues(t, 3, n, "rejected creates save nothing")
}

func TestTeamBoard_ListFilters(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	op := testutil.CreateUser(t, db, models.RoleOperation)
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	a := e.create(rep, map[string]interface{}{"title": "Alpha report", "priority": "high", "assigned_to": op.ID, "due_date": yesterday})
	b := e.create(rep, map[string]interface{}{"title": "Beta", "description": "contains 100% match", "status": "review", "due_date": tomorrow})
	c := e.create(rep, map[string]interface{}{"title": "Gamma", "status": "done", "due_date": yesterday, "assigned_to": rep.ID})
	d := e.create(rep, map[string]interface{}{"title": "Delta", "priority": "low"})

	ids := func(q string) []uint { return listIDs(t, app, teamBoardPath+q, rep.ID, rep.Role) }
	assert.ElementsMatch(t, []uint{a.ID, b.ID, c.ID, d.ID}, ids(""))
	assert.Equal(t, []uint{b.ID}, ids("?status=review"))
	assert.ElementsMatch(t, []uint{a.ID}, ids("?priority=high"))
	assert.Equal(t, []uint{a.ID}, ids("?assigned_to="+itoa(op.ID)))
	assert.ElementsMatch(t, []uint{b.ID, d.ID}, ids("?assigned_to=unassigned"))
	assert.Equal(t, []uint{c.ID}, ids("?mine=true"))
	assert.Equal(t, []uint{a.ID}, ids("?due=overdue"), "done cards and future dues are not overdue")
	assert.Equal(t, []uint{a.ID}, ids("?q=ALPHA"))
	assert.Equal(t, []uint{b.ID}, ids("?q=100%25"), "q matches the description and escapes LIKE wildcards")
	assert.Empty(t, ids("?q=zzz"))
	assert.Len(t, ids("?per_page=500"), 4)

	// Default order is position then id; lanes restart at 1, so ties break by id.
	assert.Equal(t, []uint{a.ID, b.ID, c.ID, d.ID}, ids(""))
	assert.Equal(t, []uint{c.ID, d.ID, b.ID, a.ID}, ids("?sort=-title"), "-title sorts Gamma, Delta, Beta, Alpha")

	req := testutil.AuthRequest(t, http.MethodGet, teamBoardPath+"?assigned_to=abc", nil, rep.ID, rep.Role)
	assert.Equal(t, http.StatusUnprocessableEntity, doJSON(t, app, req, nil).StatusCode)

	var page struct {
		Total     int64 `json:"total"`
		PerPage   int   `json:"per_page"`
		TotalPage int   `json:"total_page"`
		Page      int   `json:"page"`
	}
	req = testutil.AuthRequest(t, http.MethodGet, teamBoardPath+"?per_page=2&page=2", nil, rep.ID, rep.Role)
	doJSON(t, app, req, &page)
	assert.EqualValues(t, 4, page.Total)
	assert.Equal(t, 2, page.PerPage)
	assert.Equal(t, 2, page.TotalPage)
	assert.Equal(t, 2, page.Page)
}

func TestTeamBoard_PartialPatch(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleOperation)
	card := e.create(rep, map[string]interface{}{
		"title": "Keep me", "description": "desc", "priority": "high", "assigned_to": rep.ID, "due_date": "2026-12-31",
	})
	path := teamBoardPath + "/" + itoa(card.ID)

	// Omitted keys are kept, and another role (any role) may edit.
	resp, got, _ := e.call(other, http.MethodPatch, path, map[string]interface{}{"title": "Renamed"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "Renamed", got.Title)
	assert.Equal(t, "desc", got.Description)
	assert.Equal(t, "high", got.Priority)
	require.NotNil(t, got.AssignedTo)
	assert.Equal(t, rep.ID, *got.AssignedTo)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, "2026-12-31", *got.DueDate)

	// null clears assigned_to and due_date; description null/"" clears to "".
	resp, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": nil, "due_date": nil, "description": ""})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Nil(t, got.AssignedTo)
	assert.Nil(t, got.DueDate)
	assert.Equal(t, "", got.Description)
	assert.Equal(t, "Renamed", got.Title)

	// Reassign to someone else.
	resp, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": other.ID})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotNil(t, got.AssignedTo)
	assert.Equal(t, other.ID, *got.AssignedTo)
	var audits int64
	require.NoError(t, db.Model(&models.AuditLogEntry{}).Where("entity_type = ? AND action = ?", "team_board_card", "reassigned").Count(&audits).Error)
	assert.EqualValues(t, 2, audits, "unassign and reassign are both audited")

	// Invalid values and null/empty title.
	for name, body := range map[string]map[string]interface{}{
		"null title":  {"title": nil},
		"empty title": {"title": "  "},
		"priority":    {"priority": "urgent"},
		"status":      {"status": "nope"},
		"due":         {"due_date": "tomorrow"},
		"assignee":    {"assigned_to": 99999},
	} {
		resp, _, errBody := e.call(rep, http.MethodPatch, path, body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.NotEmpty(t, errBody.Error.Fields, name)
	}
	var stored models.TeamBoardCard
	require.NoError(t, db.First(&stored, card.ID).Error)
	assert.Equal(t, "Renamed", stored.Title)

	resp, _, _ = e.call(rep, http.MethodPatch, teamBoardPath+"/99999", map[string]interface{}{"title": "x"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestTeamBoard_StatusChangeAndCompletedAt(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	todo := e.create(rep, map[string]interface{}{"title": "A"})
	e.create(rep, map[string]interface{}{"title": "In progress", "status": "in_progress"})
	path := teamBoardPath + "/" + itoa(todo.ID)

	// PATCH status appends to the end of the new lane, like a dropdown move.
	resp, got, _ := e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "in_progress", "position": 0.1})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "in_progress", got.Status)
	assert.Equal(t, 2.0, got.Position)
	assert.Nil(t, got.CompletedAt)

	resp, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "done"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, got.CompletedAt, "entering done sets completed_at")

	// A same-lane PATCH keeps completed_at as it was.
	resp, got2, _ := e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "done", "title": "A2"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotNil(t, got2.CompletedAt)
	assert.Equal(t, *got.CompletedAt, *got2.CompletedAt)

	resp, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "review"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Nil(t, got.CompletedAt, "leaving done clears completed_at")

	// The same through the move endpoint.
	resp, got, _ = e.call(rep, http.MethodPatch, path+"/move", map[string]interface{}{"status": "done"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, got.CompletedAt)
	resp, got, _ = e.call(rep, http.MethodPatch, path+"/move", map[string]interface{}{"status": "todo", "position": 3.5})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, 3.5, got.Position)
}

func TestTeamBoard_Move(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	a := e.create(rep, map[string]interface{}{"title": "A"})
	b := e.create(rep, map[string]interface{}{"title": "B"})
	r := e.create(rep, map[string]interface{}{"title": "R", "status": "review"})
	move := func(id uint, body map[string]interface{}) (*http.Response, tbCard, sessionErrBody) {
		return e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(id)+"/move", body)
	}

	// Within a lane: explicit position stored, omitted position keeps it.
	resp, got, _ := move(b.ID, map[string]interface{}{"status": "todo", "position": 0.5})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 0.5, got.Position)
	assert.Empty(t, resp.Header.Get(handlers.LaneRebalancedHeader))
	_, got, _ = move(b.ID, map[string]interface{}{"status": "todo"})
	assert.Equal(t, 0.5, got.Position)

	// Across lanes: no position appends; a position is the drop point.
	_, got, _ = move(a.ID, map[string]interface{}{"status": "review"})
	assert.Equal(t, "review", got.Status)
	assert.Equal(t, r.Position+1, got.Position)
	_, got, _ = move(a.ID, map[string]interface{}{"status": "in_progress", "position": 7.25})
	assert.Equal(t, "in_progress", got.Status)
	assert.Equal(t, 7.25, got.Position)

	// Validation.
	resp, _, errBody := move(a.ID, map[string]interface{}{"status": "nope"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "status"))
	resp, _, errBody = move(a.ID, map[string]interface{}{})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "status"))
	resp, _, errBody = move(a.ID, map[string]interface{}{"status": "todo", "position": 1e12})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "position"))
	var stored models.TeamBoardCard
	require.NoError(t, db.First(&stored, a.ID).Error)
	assert.Equal(t, 7.25, stored.Position, "rejected move changes nothing")
	resp, _, _ = move(99999, map[string]interface{}{"status": "todo"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestTeamBoard_MoveRebalancesCrowdedLane(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	first := e.create(rep, map[string]interface{}{"title": "1"})
	second := e.create(rep, map[string]interface{}{"title": "2"})
	moved := e.create(rep, map[string]interface{}{"title": "3"})
	setPosition(t, db, &models.TeamBoardCard{AuditedModel: models.AuditedModel{ID: first.ID}}, 1)
	setPosition(t, db, &models.TeamBoardCard{AuditedModel: models.AuditedModel{ID: second.ID}}, 1+1e-7)
	setPosition(t, db, &models.TeamBoardCard{AuditedModel: models.AuditedModel{ID: moved.ID}}, 5)

	resp, got, _ := e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(moved.ID)+"/move",
		map[string]interface{}{"status": "todo", "position": 1 + 5e-8})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "true", resp.Header.Get(handlers.LaneRebalancedHeader))
	assert.Equal(t, 2.0, got.Position, "response carries the renumbered position")

	pos := func(id uint) float64 {
		var c models.TeamBoardCard
		require.NoError(t, db.First(&c, id).Error)
		return c.Position
	}
	assert.Equal(t, 1.0, pos(first.ID))
	assert.Equal(t, 2.0, pos(moved.ID))
	assert.Equal(t, 3.0, pos(second.ID))
}

func TestTeamBoard_DeletePermissions(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	creator := testutil.CreateUser(t, db, models.RoleSalesRep)
	otherRep := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	op := testutil.CreateUser(t, db, models.RoleOperation)

	card := e.create(creator, map[string]interface{}{"title": "Mine"})
	path := teamBoardPath + "/" + itoa(card.ID)

	for _, u := range []*models.User{otherRep, op} {
		resp, _, _ := e.call(u, http.MethodDelete, path, nil)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, string(u.Role))
	}
	resp, _, _ := e.call(creator, http.MethodDelete, path, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp, _, _ = e.call(creator, http.MethodDelete, path, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Soft-deleted: the row stays, the API no longer sees it.
	var n int64
	require.NoError(t, db.Unscoped().Model(&models.TeamBoardCard{}).Where("id = ? AND deleted_at IS NOT NULL", card.ID).Count(&n).Error)
	assert.EqualValues(t, 1, n)
	assert.Empty(t, listIDs(t, app, teamBoardPath, creator.ID, creator.Role))

	// Managers (Admin and Sales Manager) can delete anyone's card.
	for _, u := range []*models.User{manager, admin} {
		c := e.create(creator, map[string]interface{}{"title": "Theirs"})
		resp, _, _ := e.call(u, http.MethodDelete, teamBoardPath+"/"+itoa(c.ID), nil)
		assert.Equal(t, http.StatusNoContent, resp.StatusCode, string(u.Role))
	}
}

func TestTeamBoard_AssigneeRolesAndOperationAccess(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	op := testutil.CreateUser(t, db, models.RoleOperation)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)

	// Operation reads and writes, and can be assigned.
	card := e.create(op, map[string]interface{}{"title": "Ops task", "assigned_to": op.ID})
	path := teamBoardPath + "/" + itoa(card.ID)
	resp, _, _ := e.call(op, http.MethodPatch, path, map[string]interface{}{"priority": "low"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp, _, _ = e.call(op, http.MethodPatch, path+"/move", map[string]interface{}{"status": "review"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []uint{card.ID}, listIDs(t, app, teamBoardPath, op.ID, op.Role))
	resp, _, _ = e.call(marketing, http.MethodPatch, path, map[string]interface{}{"assigned_to": marketing.ID})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp, _, _ = e.call(marketing, http.MethodDelete, path, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "Marketing is neither the creator nor a manager")
	resp, _, _ = e.call(op, http.MethodDelete, path, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "Operation deletes its own card")
}
