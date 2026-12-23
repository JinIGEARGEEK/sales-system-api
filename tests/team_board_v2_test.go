package apitests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Team Board v2 (api-system-spec.md §7.9): configurable lanes, labels,
// checklist, recurrence, comments, attachments, history, trash, notifications.

const (
	tbLanesPath      = "/api/v1/team-board/lanes"
	tbAdminLanesPath = "/api/v1/admin/team-board-lanes"
	tbCommentsPath   = "/api/v1/team-board/comments"
)

type tbLane struct {
	ID          uint   `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	SortOrder   int    `json:"sort_order"`
	IsDone      bool   `json:"is_done"`
	IsActive    bool   `json:"is_active"`
	CardCount   int64  `json:"card_count"`
}

// raw runs a request and decodes the whole JSON body (data/error/...).
func (e tbEnv) raw(u *models.User, method, path string, body interface{}) (*http.Response, map[string]interface{}) {
	e.t.Helper()
	out := map[string]interface{}{}
	req := testutil.AuthRequest(e.t, method, path, body, u.ID, u.Role)
	resp, err := e.app.Test(req, -1)
	require.NoError(e.t, err)
	if resp.StatusCode != http.StatusNoContent {
		testutil.DecodeJSON(e.t, resp, &out)
	}
	return resp, out
}

func errCodes(out map[string]interface{}, field string) []interface{} {
	er, _ := out["error"].(map[string]interface{})
	f, _ := er["fields"].(map[string]interface{})
	l, _ := f[field].([]interface{})
	return l
}

func errCode(out map[string]interface{}) string {
	er, _ := out["error"].(map[string]interface{})
	c, _ := er["code"].(string)
	return c
}

func (e tbEnv) lanes(u *models.User, path string) []tbLane {
	e.t.Helper()
	var out struct {
		Data []tbLane `json:"data"`
	}
	resp := doJSON(e.t, e.app, testutil.AuthRequest(e.t, http.MethodGet, path, nil, u.ID, u.Role), &out)
	require.Equal(e.t, http.StatusOK, resp.StatusCode)
	return out.Data
}

func (e tbEnv) createLane(admin *models.User, body map[string]interface{}) tbLane {
	e.t.Helper()
	var out struct {
		Data tbLane `json:"data"`
	}
	resp := doJSON(e.t, e.app, testutil.AuthRequest(e.t, http.MethodPost, tbAdminLanesPath, body, admin.ID, admin.Role), &out)
	require.Equal(e.t, http.StatusCreated, resp.StatusCode)
	return out.Data
}

func day(offset int) string { return time.Now().AddDate(0, 0, offset).Format("2006-01-02") }

func TestTeamBoardLanes_SeededAndListing(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	got := e.lanes(rep, tbLanesPath)
	require.Len(t, got, 4)
	keys := []string{}
	for _, l := range got {
		keys = append(keys, l.Key)
	}
	assert.Equal(t, []string{"todo", "in_progress", "review", "done"}, keys)
	assert.Equal(t, "In review", got[2].Name)
	assert.Equal(t, "Waiting to be picked up", got[0].Description)
	assert.Equal(t, "#00C875", got[3].Color)
	assert.True(t, got[3].IsDone)
	assert.False(t, got[0].IsDone)

	// Seeding is idempotent and never resurrects a deleted lane.
	require.NoError(t, db.Delete(&models.TeamBoardLane{}, got[2].ID).Error)
	// (simulate a restart)
	require.NoError(t, database.SeedTeamBoardLanes(db))
	assert.Len(t, e.lanes(rep, tbLanesPath), 3)

	// include_inactive is Admin only.
	e.createLane(admin, map[string]interface{}{"name": "Parked", "is_active": false})
	assert.Len(t, e.lanes(rep, tbLanesPath+"?include_inactive=true"), 3)
	assert.Len(t, e.lanes(admin, tbLanesPath+"?include_inactive=true"), 4)
	assert.Len(t, e.lanes(admin, tbLanesPath), 3)
}

func TestTeamBoardLanes_AdminCRUDAndValidation(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	l := e.createLane(admin, map[string]interface{}{"name": "  QA & Testing  ", "description": "Being tested", "color": "#aabbcc"})
	assert.Equal(t, "qa_testing", l.Key)
	assert.Equal(t, "QA & Testing", l.Name)
	assert.Equal(t, "#AABBCC", l.Color)
	assert.Equal(t, 5, l.SortOrder, "appended after the last lane")
	assert.True(t, l.IsActive)
	assert.False(t, l.IsDone)

	def := e.createLane(admin, map[string]interface{}{"name": "Backlog", "is_done": true})
	assert.Equal(t, "#5B5FE9", def.Color)
	assert.True(t, def.IsDone)

	// Slug taken or unusable -> lane_<id>.
	dup := e.createLane(admin, map[string]interface{}{"name": "qa testing"})
	assert.Equal(t, "lane_"+itoa(dup.ID), dup.Key)
	thai := e.createLane(admin, map[string]interface{}{"name": "รอตรวจ"})
	assert.Equal(t, "lane_"+itoa(thai.ID), thai.Key)

	// Update (PUT and PATCH) keeps the key; omitted optional keys are kept.
	resp, out := e.raw(admin, http.MethodPut, tbAdminLanesPath+"/"+itoa(l.ID), map[string]interface{}{"name": "Testing", "color": "#112233", "is_done": false, "is_active": true, "description": "x"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	data := out["data"].(map[string]interface{})
	assert.Equal(t, "qa_testing", data["key"])
	assert.Equal(t, "Testing", data["name"])
	assert.Equal(t, "x", data["description"])
	resp, out = e.raw(admin, http.MethodPatch, tbAdminLanesPath+"/"+itoa(l.ID), map[string]interface{}{"name": "Testing 2"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "#112233", out["data"].(map[string]interface{})["color"])

	for name, body := range map[string]map[string]interface{}{
		"no name":   {},
		"long name": {"name": strings.Repeat("a", 41)},
		"long desc": {"name": "a", "description": strings.Repeat("d", 121)},
		"bad color": {"name": "a", "color": "red"},
		"short hex": {"name": "a", "color": "#fff"},
	} {
		resp, out := e.raw(admin, http.MethodPost, tbAdminLanesPath, body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.NotEmpty(t, out["error"], name)
	}

	// Roles: everyone reads, only Admin writes.
	assert.Len(t, e.lanes(rep, tbAdminLanesPath), 8)
	resp, _ = e.raw(rep, http.MethodPost, tbAdminLanesPath, map[string]interface{}{"name": "Nope"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(rep, http.MethodPut, tbAdminLanesPath+"/"+itoa(l.ID), map[string]interface{}{"name": "Nope"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(rep, http.MethodDelete, tbAdminLanesPath+"/"+itoa(l.ID), nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(admin, http.MethodPut, tbAdminLanesPath+"/9999", map[string]interface{}{"name": "x"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Delete an empty lane.
	resp, _ = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(thai.ID), nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestTeamBoardLanes_Guards(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	lanes := e.lanes(admin, tbAdminLanesPath)
	byKey := map[string]tbLane{}
	for _, l := range lanes {
		byKey[l.Key] = l
	}
	put := func(l tbLane, patch map[string]interface{}) (*http.Response, map[string]interface{}) {
		body := map[string]interface{}{"name": l.Name, "description": l.Description, "color": l.Color, "is_done": l.IsDone, "is_active": l.IsActive}
		for k, v := range patch {
			body[k] = v
		}
		return e.raw(admin, http.MethodPut, tbAdminLanesPath+"/"+itoa(l.ID), body)
	}

	card := e.create(admin, map[string]interface{}{"title": "In todo"})
	resp, out := put(byKey["todo"], map[string]interface{}{"is_active": false})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LANE_NOT_EMPTY", errCode(out))
	resp, out = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(byKey["todo"].ID), nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LANE_NOT_EMPTY", errCode(out))
	assert.Equal(t, int64(1), e.lanes(admin, tbAdminLanesPath)[0].CardCount)

	// Last done lane: cannot deactivate, delete or unflag it.
	resp, out = put(byKey["done"], map[string]interface{}{"is_active": false})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_DONE_LANE", errCode(out))
	resp, out = put(byKey["done"], map[string]interface{}{"is_done": false})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_DONE_LANE", errCode(out))
	resp, out = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(byKey["done"].ID), nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_DONE_LANE", errCode(out))

	// With a second done lane the first can go.
	e.createLane(admin, map[string]interface{}{"name": "Shipped", "is_done": true})
	resp, _ = put(byKey["done"], map[string]interface{}{"is_active": false})
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Last open lane: empty the others, then the final open lane is protected.
	for _, k := range []string{"in_progress", "review"} {
		resp, _ = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(byKey[k].ID), nil)
		require.Equal(t, http.StatusNoContent, resp.StatusCode)
	}
	resp, _ = e.raw(admin, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID)+"/move", map[string]interface{}{"status": "shipped"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp, out = put(byKey["todo"], map[string]interface{}{"is_active": false})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_OPEN_LANE", errCode(out))
	resp, out = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(byKey["todo"].ID), nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_OPEN_LANE", errCode(out))
	resp, out = put(byKey["todo"], map[string]interface{}{"is_done": true})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "LAST_OPEN_LANE", errCode(out))
}

func TestTeamBoardLanes_CardsUseLanes(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	// A custom done lane sets completed_at; an inactive lane is not valid.
	shipped := e.createLane(admin, map[string]interface{}{"name": "Shipped", "is_done": true})
	hidden := e.createLane(admin, map[string]interface{}{"name": "Hidden", "is_active": false})
	c := e.create(rep, map[string]interface{}{"title": "A", "status": "shipped"})
	assert.NotNil(t, c.CompletedAt)
	resp, _, errBody := e.call(rep, http.MethodPost, teamBoardPath, map[string]interface{}{"title": "x", "status": hidden.Key})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "status"))
	resp, _, errBody = e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(c.ID)+"/move", map[string]interface{}{"status": hidden.Key})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "status"))
	_, got, _ := e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(c.ID)+"/move", map[string]interface{}{"status": "todo"})
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, []uint{}, append([]uint{}, listIDs(t, app, teamBoardPath+"?status=shipped", rep.ID, rep.Role)...))

	// Default lane for a new card: first active non-done lane by sort_order.
	todo := e.lanes(admin, tbAdminLanesPath)[0]
	resp, _ = e.raw(admin, http.MethodPut, tbAdminLanesPath+"/"+itoa(todo.ID), map[string]interface{}{"name": "To do", "sort_order": 50})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "in_progress", e.create(rep, map[string]interface{}{"title": "B"}).Status)

	// Rename leaves the key and the cards alone.
	resp, _ = e.raw(admin, http.MethodPut, tbAdminLanesPath+"/"+itoa(shipped.ID), map[string]interface{}{"name": "Released", "is_done": true})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	keys := []string{}
	for _, l := range e.lanes(rep, tbLanesPath) {
		keys = append(keys, l.Key)
	}
	assert.Equal(t, []string{"in_progress", "review", "done", "shipped", "todo"}, keys, "ordered by sort_order; keys never change")
}

func TestTeamBoard_DoneWithinDaysAndDueSoon(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	oldDone := e.create(rep, map[string]interface{}{"title": "old done", "status": "done"})
	newDone := e.create(rep, map[string]interface{}{"title": "new done", "status": "done"})
	open := e.create(rep, map[string]interface{}{"title": "open"})
	require.NoError(t, db.Model(&models.TeamBoardCard{}).Where("id = ?", oldDone.ID).UpdateColumn("done_at", time.Now().AddDate(0, 0, -10)).Error)
	require.NoError(t, db.Model(&models.TeamBoardCard{}).Where("id = ?", open.ID).UpdateColumn("created_at", time.Now().AddDate(0, 0, -90)).Error)

	assert.Len(t, listIDs(t, app, teamBoardPath, rep.ID, rep.Role), 3)
	assert.ElementsMatch(t, []uint{newDone.ID, open.ID}, listIDs(t, app, teamBoardPath+"?done_within_days=7", rep.ID, rep.Role))
	assert.Len(t, listIDs(t, app, teamBoardPath+"?done_within_days=30", rep.ID, rep.Role), 3)
	var page struct {
		Total int64 `json:"total"`
	}
	doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, teamBoardPath+"?done_within_days=7", nil, rep.ID, rep.Role), &page)
	assert.EqualValues(t, 2, page.Total)
	for _, bad := range []string{"0", "-3", "abc", "1.5"} {
		resp, out := e.raw(rep, http.MethodGet, teamBoardPath+"?done_within_days="+bad, nil)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, bad)
		assert.NotEmpty(t, errCodes(out, "done_within_days"), bad)
	}

	// due=soon: today..today+3, not done.
	today := e.create(rep, map[string]interface{}{"title": "today", "due_date": day(0)})
	plus3 := e.create(rep, map[string]interface{}{"title": "plus3", "due_date": day(3)})
	plus4 := e.create(rep, map[string]interface{}{"title": "plus4", "due_date": day(4)})
	past := e.create(rep, map[string]interface{}{"title": "past", "due_date": day(-1)})
	doneSoon := e.create(rep, map[string]interface{}{"title": "done soon", "due_date": day(1), "status": "done"})
	soon := listIDs(t, app, teamBoardPath+"?due=soon", rep.ID, rep.Role)
	assert.ElementsMatch(t, []uint{today.ID, plus3.ID}, soon)
	assert.NotContains(t, soon, plus4.ID)
	assert.NotContains(t, soon, doneSoon.ID)
	assert.Equal(t, []uint{past.ID}, listIDs(t, app, teamBoardPath+"?due=overdue", rep.ID, rep.Role))
}

func TestTeamBoard_Labels(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	plain := e.create(rep, map[string]interface{}{"title": "plain"})
	assert.NotNil(t, plain.Labels)
	assert.Empty(t, plain.Labels)
	raw, out := e.raw(rep, http.MethodGet, teamBoardPath, nil)
	require.Equal(t, http.StatusOK, raw.StatusCode)
	assert.Equal(t, []interface{}{}, out["data"].([]interface{})[0].(map[string]interface{})["labels"], "[] not null")

	a := e.create(rep, map[string]interface{}{"title": "a", "labels": []string{"  Bug ", "urgent"}})
	assert.Equal(t, []string{"Bug", "urgent"}, a.Labels)
	b := e.create(rep, map[string]interface{}{"title": "b", "labels": []string{"BUG"}})

	for name, tc := range map[string]struct {
		labels interface{}
		code   string
	}{
		"empty":    {[]string{" "}, "invalid"},
		"not list": {"bug", "invalid"},
		"too many": {[]string{"1", "2", "3", "4", "5", "6"}, "too_many"},
		"dup":      {[]string{"Bug", "bug"}, "duplicate"},
		"long":     {[]string{strings.Repeat("x", 31)}, "too_long"},
	} {
		resp, out := e.raw(rep, http.MethodPost, teamBoardPath, map[string]interface{}{"title": "x", "labels": tc.labels})
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.Contains(t, errCodes(out, "labels"), tc.code, name)
	}
	resp, _, errBody := e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(a.ID), map[string]interface{}{"labels": []string{"x", "X"}})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(errBody, "labels"))

	// Filter is exact and case-insensitive.
	assert.ElementsMatch(t, []uint{a.ID, b.ID}, listIDs(t, app, teamBoardPath+"?label=bug", rep.ID, rep.Role))
	assert.Equal(t, []uint{a.ID}, listIDs(t, app, teamBoardPath+"?label=URGENT", rep.ID, rep.Role))
	assert.Empty(t, listIDs(t, app, teamBoardPath+"?label=bu", rep.ID, rep.Role))

	// PATCH: omitted keeps, [] clears.
	_, got, _ := e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(a.ID), map[string]interface{}{"title": "a2"})
	assert.Equal(t, []string{"Bug", "urgent"}, got.Labels)

	// GET /team-board/labels: distinct, sorted, live cards only.
	var labels struct {
		Data []string `json:"data"`
	}
	doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/team-board/labels", nil, rep.ID, rep.Role), &labels)
	assert.Equal(t, []string{"BUG", "Bug", "urgent"}, labels.Data)
	_, got, _ = e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(a.ID), map[string]interface{}{"labels": []string{}})
	assert.Empty(t, got.Labels)
	require.NotNil(t, got.Labels)
	resp, _, _ = e.call(rep, http.MethodDelete, teamBoardPath+"/"+itoa(b.ID), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/team-board/labels", nil, rep.ID, rep.Role), &labels)
	assert.Equal(t, []string{}, labels.Data)
}

func TestTeamBoard_Checklist(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	plain := e.create(rep, map[string]interface{}{"title": "plain"})
	assert.NotNil(t, plain.Checklist)
	assert.Empty(t, plain.Checklist)

	card := e.create(rep, map[string]interface{}{"title": "c", "checklist": []map[string]interface{}{
		{"text": " First "}, {"text": "Second", "done": true},
	}})
	require.Len(t, card.Checklist, 2)
	assert.Equal(t, "First", card.Checklist[0].Text)
	assert.NotEmpty(t, card.Checklist[0].ID)
	assert.NotEqual(t, card.Checklist[0].ID, card.Checklist[1].ID)
	assert.True(t, card.Checklist[1].Done)

	// Sent ids are kept, new items get ids; omitted key keeps the list.
	path := teamBoardPath + "/" + itoa(card.ID)
	_, got, _ := e.call(rep, http.MethodPatch, path, map[string]interface{}{"checklist": []map[string]interface{}{
		{"id": card.Checklist[1].ID, "text": "Second", "done": false}, {"text": "Third"},
	}})
	require.Len(t, got.Checklist, 2)
	assert.Equal(t, card.Checklist[1].ID, got.Checklist[0].ID)
	assert.False(t, got.Checklist[0].Done)
	assert.NotEmpty(t, got.Checklist[1].ID)
	_, got2, _ := e.call(rep, http.MethodPatch, path, map[string]interface{}{"title": "renamed"})
	assert.Equal(t, got.Checklist, got2.Checklist)

	many := make([]map[string]interface{}, 31)
	for i := range many {
		many[i] = map[string]interface{}{"text": "x"}
	}
	for name, tc := range map[string]struct {
		value interface{}
		code  string
	}{
		"too many": {many, "too_many"},
		"too long": {[]map[string]interface{}{{"text": strings.Repeat("x", 201)}}, "too_long"},
		"blank":    {[]map[string]interface{}{{"text": "  "}}, "invalid"},
		"shape":    {"nope", "invalid"},
	} {
		resp, out := e.raw(rep, http.MethodPatch, path, map[string]interface{}{"checklist": tc.value})
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.Contains(t, errCodes(out, "checklist"), tc.code, name)
	}
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"checklist": []map[string]interface{}{}})
	assert.Empty(t, got.Checklist)
	assert.NotNil(t, got.Checklist)
}

func TestTeamBoard_RecurrenceValidation(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	assert.Equal(t, "none", e.create(rep, map[string]interface{}{"title": "x"}).Recurrence)
	resp, out := e.raw(rep, http.MethodPost, teamBoardPath, map[string]interface{}{"title": "x", "recurrence": "yearly"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "recurrence"), "invalid")
	resp, out = e.raw(rep, http.MethodPost, teamBoardPath, map[string]interface{}{"title": "x", "recurrence": "weekly"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "recurrence"), "due_date_required")

	card := e.create(rep, map[string]interface{}{"title": "x", "recurrence": "weekly", "due_date": day(2)})
	path := teamBoardPath + "/" + itoa(card.ID)
	resp, out = e.raw(rep, http.MethodPatch, path, map[string]interface{}{"due_date": nil})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "recurrence"), "due_date_required")
	// Dropping recurrence and the date together is fine.
	resp, _ = e.raw(rep, http.MethodPatch, path, map[string]interface{}{"due_date": nil, "recurrence": "none"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp, out = e.raw(rep, http.MethodPatch, path, map[string]interface{}{"recurrence": "monthly"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "recurrence"), "due_date_required")
}

func TestTeamBoard_RecurrenceSpawnsOnce(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	creator := testutil.CreateUser(t, db, models.RoleSalesManager)
	assignee := testutil.CreateUser(t, db, models.RoleOperation)

	due := day(2)
	orig := e.create(creator, map[string]interface{}{
		"title": "Weekly report", "description": "d", "priority": "high", "assigned_to": assignee.ID,
		"due_date": due, "labels": []string{"ops"}, "recurrence": "weekly",
		"checklist": []map[string]interface{}{{"text": "step", "done": true}},
	})
	path := teamBoardPath + "/" + itoa(orig.ID)

	resp, moved, _ := e.call(rep, http.MethodPatch, path+"/move", map[string]interface{}{"status": "done"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, orig.ID, moved.ID)
	assert.Equal(t, "done", moved.Status)
	assert.Equal(t, "none", moved.Recurrence, "the finished card stops recurring")

	var all []models.TeamBoardCard
	require.NoError(t, db.Order("id").Find(&all).Error)
	require.Len(t, all, 2)
	next := all[1]
	wantDue, _ := time.Parse("2006-01-02", due)
	assert.Equal(t, wantDue.AddDate(0, 0, 7).Format("2006-01-02"), next.DueDate.Time().Format("2006-01-02"))
	assert.Equal(t, "todo", next.Status)
	assert.Equal(t, models.TeamBoardRecurrenceWeekly, next.Recurrence)
	assert.Equal(t, "Weekly report", next.Title)
	assert.Equal(t, "d", next.Description)
	assert.Equal(t, models.TeamBoardPriorityHigh, next.Priority)
	assert.Equal(t, []string{"ops"}, []string(next.Labels))
	require.NotNil(t, next.AssignedTo)
	assert.Equal(t, assignee.ID, *next.AssignedTo)
	require.NotNil(t, next.CreatedBy)
	assert.Equal(t, creator.ID, *next.CreatedBy, "created_by stays the original's creator")
	require.Len(t, next.Checklist, 1)
	assert.False(t, next.Checklist[0].Done, "checklist copied with done reset")
	assert.Nil(t, next.DoneAt)
	assert.Equal(t, 1.0, next.Position)

	// Audit: created with a recurrence note.
	var audit models.AuditLogEntry
	require.NoError(t, db.Where("entity_type = ? AND entity_id = ? AND action = ?", "team_board_card", next.ID, "created").First(&audit).Error)
	assert.Contains(t, audit.After["note"], "Recurred from card #"+itoa(orig.ID))

	// Notification for the assignee (not the actor).
	rows, total := getNotifications(t, app, assignee, "")
	require.EqualValues(t, 2, total, "assigned on create, then the recurring card")
	assert.Equal(t, "team_card_assigned", rows[0].Kind)
	assert.Equal(t, "team_card", rows[0].RelatedType)
	assert.Equal(t, next.ID, rows[0].RelatedID)

	// Reopening and finishing the original again does not spawn twice.
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "todo"})
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"status": "done"})
	var n int64
	db.Model(&models.TeamBoardCard{}).Count(&n)
	assert.EqualValues(t, 2, n)

	// Through PATCH status too, and a due date in the past catches up to today.
	late := e.create(rep, map[string]interface{}{"title": "Late daily", "due_date": day(-5), "recurrence": "daily"})
	e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(late.ID), map[string]interface{}{"status": "done"})
	var spawned models.TeamBoardCard
	require.NoError(t, db.Where("title = ? AND status = ?", "Late daily", "todo").First(&spawned).Error)
	assert.Equal(t, day(0), spawned.DueDate.Time().Format("2006-01-02"))

	// Assignee who finishes their own recurring card is not notified.
	own := e.create(assignee, map[string]interface{}{"title": "Mine", "due_date": day(1), "recurrence": "daily", "assigned_to": assignee.ID})
	e.call(assignee, http.MethodPatch, teamBoardPath+"/"+itoa(own.ID)+"/move", map[string]interface{}{"status": "done"})
	_, total = getNotifications(t, app, assignee, "")
	assert.EqualValues(t, 2, total)
}

func TestTeamBoard_RecurrenceMonthlyClampsToMonthEnd(t *testing.T) {
	// Pure date maths: 31 Jan + 1 month = 28/29 Feb, never 3 March.
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	future := time.Now().AddDate(1, 0, 0).Year() + 1
	jan31 := time.Date(future, time.January, 31, 0, 0, 0, 0, time.UTC)
	card := e.create(rep, map[string]interface{}{"title": "Month end", "due_date": jan31.Format("2006-01-02"), "recurrence": "monthly"})
	e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID)+"/move", map[string]interface{}{"status": "done"})
	var next models.TeamBoardCard
	require.NoError(t, db.Where("id <> ?", card.ID).First(&next).Error)
	assert.Equal(t, time.February, next.DueDate.Time().Month())
	last := time.Date(future, time.March, 0, 0, 0, 0, 0, time.UTC).Day()
	assert.Equal(t, last, next.DueDate.Time().Day())
}

func TestTeamBoardComments(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleOperation)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	mentioned := testutil.CreateUser(t, db, models.RoleMarketing)
	second := testutil.CreateUser(t, db, models.RoleSalesRep)
	card := e.create(author, map[string]interface{}{"title": "Discuss"})
	path := teamBoardPath + "/" + itoa(card.ID) + "/comments"

	body := "Please look @" + fullName(mentioned) + " thanks"
	resp, out := e.raw(author, http.MethodPost, path, map[string]interface{}{
		"body": "  " + body + "  ", "mentioned_user_ids": []uint{mentioned.ID, second.ID, author.ID},
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	data := out["data"].(map[string]interface{})
	assert.Equal(t, body, data["body"])
	assert.EqualValues(t, author.ID, data["author_id"])
	assert.EqualValues(t, card.ID, data["card_id"])
	assert.Equal(t, []interface{}{float64(mentioned.ID)}, data["mentioned_user_ids"], "only ids still named in the text")
	commentID := uint(data["id"].(float64))

	rows, total := getNotifications(t, app, mentioned, "")
	require.EqualValues(t, 1, total)
	assert.Equal(t, "team_card_mention", rows[0].Kind)
	assert.Equal(t, "Discuss", rows[0].Title)
	assert.Equal(t, body, rows[0].Body)
	assert.Equal(t, "team_card", rows[0].RelatedType)
	assert.Equal(t, card.ID, rows[0].RelatedID)
	assert.Equal(t, "Discuss", rows[0].RelatedName)
	assert.Equal(t, fullName(author), rows[0].ActorName)
	_, total = getNotifications(t, app, second, "")
	assert.Zero(t, total)
	_, total = getNotifications(t, app, author, "")
	assert.Zero(t, total, "never the actor")

	// Validation.
	resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": "   "})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "body"), "required")
	resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": strings.Repeat("x", 4001)})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "body"), "too_long")
	resp, _ = e.raw(author, http.MethodPost, teamBoardPath+"/9999/comments", map[string]interface{}{"body": "x"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Oldest first, paginated, counted on the card.
	e.raw(other, http.MethodPost, path, map[string]interface{}{"body": "second"})
	resp, out = e.raw(other, http.MethodGet, path+"?per_page=200", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	list := out["data"].([]interface{})
	require.Len(t, list, 2)
	assert.Equal(t, body, list[0].(map[string]interface{})["body"])
	assert.EqualValues(t, 2, out["total"])
	_, got, _ := e.call(other, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"title": "Discuss"})
	assert.EqualValues(t, 2, got.CommentCount)

	// Edit: author only; only a newly mentioned user is notified.
	cpath := tbCommentsPath + "/" + itoa(commentID)
	resp, _ = e.raw(other, http.MethodPut, cpath, map[string]interface{}{"body": "hijack"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(manager, http.MethodPut, cpath, map[string]interface{}{"body": "hijack"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "edit is author only, even for managers")
	resp, out = e.raw(author, http.MethodPut, cpath, map[string]interface{}{
		"body": body + " cc @" + fullName(second), "mentioned_user_ids": []uint{mentioned.ID, second.ID},
	})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Len(t, out["data"].(map[string]interface{})["mentioned_user_ids"], 2)
	_, total = getNotifications(t, app, mentioned, "")
	assert.EqualValues(t, 1, total, "already mentioned: not notified again")
	_, total = getNotifications(t, app, second, "")
	assert.EqualValues(t, 1, total)
	resp, _ = e.raw(author, http.MethodPut, cpath, map[string]interface{}{"body": ""})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

	// Delete: author, Admin or Sales Manager.
	resp, _ = e.raw(other, http.MethodDelete, cpath, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(manager, http.MethodDelete, cpath, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp, _ = e.raw(manager, http.MethodDelete, cpath, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	var otherComment models.TeamBoardComment
	require.NoError(t, db.Where("body = ?", "second").First(&otherComment).Error)
	resp, _ = e.raw(other, http.MethodDelete, tbCommentsPath+"/"+itoa(otherComment.ID), nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	var n int64
	db.Unscoped().Model(&models.TeamBoardComment{}).Where("deleted_at IS NOT NULL").Count(&n)
	assert.EqualValues(t, 2, n, "soft-deleted")
	_, got, _ = e.call(other, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"title": "Discuss"})
	assert.EqualValues(t, 0, got.CommentCount)

	// A deleted card takes its comments off the API.
	e.raw(author, http.MethodDelete, teamBoardPath+"/"+itoa(card.ID), nil)
	resp, _ = e.raw(author, http.MethodGet, path, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestTeamBoardAttachments(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	op := testutil.CreateUser(t, db, models.RoleOperation)
	card := e.create(rep, map[string]interface{}{"title": "With files"})
	fields := map[string]string{"related_type": "team_card", "related_id": itoa(card.ID), "category": "Support"}

	// Every role that edits cards can upload, Operation included.
	for _, u := range []*models.User{rep, op} {
		var out struct {
			Data models.Attachment `json:"data"`
		}
		resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", fields, []string{"spec.pdf"}, testutil.Token(t, u.ID, u.Role)), &out)
		require.Equal(t, http.StatusCreated, resp.StatusCode, string(u.Role))
		assert.Equal(t, models.AttachmentRelatedTeamCard, out.Data.RelatedType)
	}
	resp, out := e.raw(op, http.MethodPost, "/api/v1/attachments", map[string]interface{}{
		"related_type": "team_card", "related_id": card.ID, "category": "Other", "file_name": "doc", "external_url": "https://example.com/x",
	})
	assert.Equal(t, http.StatusCreated, resp.StatusCode, out)

	list, listed := e.raw(op, http.MethodGet, "/api/v1/attachments?related_type=team_card&related_id="+itoa(card.ID), nil)
	require.Equal(t, http.StatusOK, list.StatusCode)
	assert.EqualValues(t, 3, listed["total"])
	_, got, _ := e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"title": "With files"})
	assert.EqualValues(t, 3, got.AttachmentCount)
	_, rows := e.raw(rep, http.MethodGet, teamBoardPath, nil)
	assert.EqualValues(t, 3, rows["data"].([]interface{})[0].(map[string]interface{})["attachment_count"])

	// Unknown or deleted card.
	bad := map[string]string{"related_type": "team_card", "related_id": "9999", "category": "Support"}
	resp2 := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", bad, []string{"x.pdf"}, testutil.Token(t, rep.ID, rep.Role)), nil)
	assert.Equal(t, http.StatusNotFound, resp2.StatusCode)

	// team_card exists only as an attachment parent: unknown types are still
	// 422, and Operation still cannot attach to a Deal.
	bogus := map[string]string{"related_type": "bogus", "related_id": "1", "category": "Support"}
	resp2 = doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", bogus, []string{"x.pdf"}, testutil.Token(t, rep.ID, rep.Role)), nil)
	assert.Equal(t, http.StatusUnprocessableEntity, resp2.StatusCode)
	deal := map[string]string{"related_type": "deal", "related_id": "1", "category": "Support"}
	resp2 = doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", deal, []string{"x.pdf"}, testutil.Token(t, op.ID, op.Role)), nil)
	assert.Equal(t, http.StatusForbidden, resp2.StatusCode)
	// models.ActivityRelatedType (Tasks, Activities, campaign targets) has no
	// team_card value.
	for _, v := range []models.ActivityRelatedType{models.RelatedTypeDeal, models.RelatedTypeContact, models.RelatedTypeCompany, models.RelatedTypeProspect, models.RelatedTypeLead} {
		assert.NotEqual(t, string(models.AttachmentRelatedTeamCard), string(v))
	}
}

func TestTeamBoardHistory(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleOperation)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)

	card := e.create(rep, map[string]interface{}{"title": "Tracked", "description": "secret text"})
	path := teamBoardPath + "/" + itoa(card.ID)
	e.call(other, http.MethodPatch, path, map[string]interface{}{"title": "Tracked 2", "description": "new secret", "labels": []string{"x"}})
	e.call(other, http.MethodPatch, path+"/move", map[string]interface{}{"status": "review"})
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": other.ID})
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": nil})
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"title": "Tracked 2"}) // no change: no entry

	resp, out := e.raw(other, http.MethodGet, path+"/history", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	items := out["data"].([]interface{})
	require.Len(t, items, 5)
	at := func(i int) map[string]interface{} { return items[i].(map[string]interface{}) }
	assert.Equal(t, "reassigned", at(0)["action"], "newest first")
	assert.Equal(t, map[string]interface{}{"added": []interface{}{}, "removed": []interface{}{float64(other.ID)}}, at(0)["details"])
	assert.Equal(t, map[string]interface{}{"added": []interface{}{float64(other.ID)}, "removed": []interface{}{}}, at(1)["details"])
	assert.EqualValues(t, rep.ID, at(0)["user_id"])
	assert.Equal(t, fullName(rep), at(0)["user_name"])
	assert.Equal(t, "moved", at(2)["action"])
	assert.Equal(t, map[string]interface{}{"from": "todo", "to": "review"}, at(2)["details"])
	assert.Equal(t, "updated", at(3)["action"])
	assert.Equal(t, map[string]interface{}{"fields": []interface{}{"title", "description", "labels"}}, at(3)["details"])
	assert.Equal(t, "created", at(4)["action"])
	assert.Nil(t, at(4)["details"])
	assert.NotContains(t, strings.ToLower(resp.Header.Get("Content-Type")+toJSONString(out)), "secret")
	assert.EqualValues(t, 5, out["total"])

	resp, _ = e.raw(rep, http.MethodGet, teamBoardPath+"/9999/history", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// A deleted card's history: managers only (and it shows deleted).
	e.raw(rep, http.MethodDelete, path, nil)
	resp, _ = e.raw(other, http.MethodGet, path+"/history", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	resp, out = e.raw(manager, http.MethodGet, path+"/history", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "deleted", out["data"].([]interface{})[0].(map[string]interface{})["action"])
}

func toJSONString(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestTeamBoardTrashAndRestore(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	keep := e.create(rep, map[string]interface{}{"title": "Keep", "status": "review"})
	gone := e.create(rep, map[string]interface{}{"title": "Gone", "status": "review", "labels": []string{"l"}})
	e.raw(rep, http.MethodDelete, teamBoardPath+"/"+itoa(gone.ID), nil)
	trash := teamBoardPath + "/trash"

	resp, _ := e.raw(rep, http.MethodGet, trash, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp, _ = e.raw(rep, http.MethodPost, teamBoardPath+"/"+itoa(gone.ID)+"/restore", nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	resp, out := e.raw(manager, http.MethodGet, trash, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	items := out["data"].([]interface{})
	require.Len(t, items, 1)
	assert.EqualValues(t, gone.ID, items[0].(map[string]interface{})["id"])
	assert.Equal(t, []interface{}{"l"}, items[0].(map[string]interface{})["labels"])
	resp, out = e.raw(admin, http.MethodGet, trash+"?search=zzz", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, out["data"])
	assert.Equal(t, []uint{keep.ID}, listIDs(t, app, teamBoardPath, rep.ID, rep.Role))

	resp, out = e.raw(manager, http.MethodPost, teamBoardPath+"/"+itoa(gone.ID)+"/restore", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "review", out["data"].(map[string]interface{})["status"])
	assert.ElementsMatch(t, []uint{keep.ID, gone.ID}, listIDs(t, app, teamBoardPath, rep.ID, rep.Role))
	var restored models.AuditLogEntry
	require.NoError(t, db.Where("entity_type = ? AND entity_id = ? AND action = ?", "team_board_card", gone.ID, "restored").First(&restored).Error)
	assert.EqualValues(t, manager.ID, restored.ActorID)
	resp, _ = e.raw(manager, http.MethodPost, teamBoardPath+"/"+itoa(gone.ID)+"/restore", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "not in the trash any more")

	// Its lane was deleted meanwhile: restored into the default lane, done cleared.
	done := e.create(rep, map[string]interface{}{"title": "Finished", "status": "review"})
	e.raw(rep, http.MethodDelete, teamBoardPath+"/"+itoa(done.ID), nil)
	review := e.lanes(admin, tbAdminLanesPath)[2]
	resp, _ = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(review.ID), nil)
	// "review" still holds Keep and Gone, so it is protected until they move.
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	for _, id := range []uint{keep.ID, gone.ID} {
		e.raw(rep, http.MethodPatch, teamBoardPath+"/"+itoa(id)+"/move", map[string]interface{}{"status": "todo"})
	}
	resp, _ = e.raw(admin, http.MethodDelete, tbAdminLanesPath+"/"+itoa(review.ID), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp, out = e.raw(admin, http.MethodPost, teamBoardPath+"/"+itoa(done.ID)+"/restore", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	data := out["data"].(map[string]interface{})
	assert.Equal(t, "todo", data["status"])
	assert.Nil(t, data["completed_at"])
	assert.EqualValues(t, 3, data["position"], "appended after the 2 cards in todo")
}

func TestTeamBoardNotifications(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	assignee := testutil.CreateUser(t, db, models.RoleOperation)

	// Assigned on create by someone else.
	card := e.create(rep, map[string]interface{}{"title": "Do it", "assigned_to": assignee.ID})
	rows, total := getNotifications(t, app, assignee, "")
	require.EqualValues(t, 1, total)
	assert.Equal(t, "team_card_assigned", rows[0].Kind)
	assert.Equal(t, "Do it", rows[0].Title)
	assert.Equal(t, "team_card", rows[0].RelatedType)
	assert.Equal(t, card.ID, rows[0].RelatedID)
	assert.Equal(t, "Do it", rows[0].RelatedName)
	assert.Equal(t, fullName(rep), rows[0].ActorName)
	assert.EqualValues(t, 1, unreadCount(t, app, assignee))

	// Not for self-assignment, nor when assignment is unchanged.
	e.create(rep, map[string]interface{}{"title": "Mine", "assigned_to": rep.ID})
	_, total = getNotifications(t, app, rep, "")
	assert.Zero(t, total)
	e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"assigned_to": assignee.ID, "priority": "low"})
	_, total = getNotifications(t, app, assignee, "")
	assert.EqualValues(t, 1, total)

	// Reassign by someone else.
	e.call(assignee, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"assigned_to": rep.ID})
	_, total = getNotifications(t, app, rep, "")
	assert.EqualValues(t, 1, total, "rep was assigned by the assignee")
	e.call(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"assigned_to": assignee.ID})
	_, total = getNotifications(t, app, assignee, "")
	assert.EqualValues(t, 2, total)

	// Marking read works and a deleted card hides its alerts.
	resp, _ := e.raw(assignee, http.MethodPatch, "/api/v1/notifications/"+itoa(rows[0].ID)+"/read", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	e.raw(rep, http.MethodDelete, teamBoardPath+"/"+itoa(card.ID), nil)
	_, total = getNotifications(t, app, assignee, "")
	assert.Zero(t, total)
}
