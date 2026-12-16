package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func tbAssigneeCodes(out map[string]interface{}, field string) []string {
	var codes []string
	for _, c := range errCodes(out, field) {
		codes = append(codes, c.(string))
	}
	return codes
}

func TestTeamBoardAssignees_CreatePatchAndLegacy(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	a := testutil.CreateUser(t, db, models.RoleOperation)
	b := testutil.CreateUser(t, db, models.RoleSalesManager)

	none := e.create(rep, map[string]interface{}{"title": "Nobody"})
	assert.Equal(t, []uint{}, none.AssigneeIDs, "[] not null")
	assert.Nil(t, none.AssignedTo)

	card := e.create(rep, map[string]interface{}{"title": "Team", "assignee_ids": []uint{b.ID, a.ID}})
	assert.Equal(t, []uint{b.ID, a.ID}, card.AssigneeIDs, "request order on create")
	require.NotNil(t, card.AssignedTo)
	assert.Equal(t, b.ID, *card.AssignedTo, "assigned_to mirrors the first")
	path := teamBoardPath + "/" + itoa(card.ID)

	// GET returns the same list.
	resp, got, _ := e.call(rep, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []uint{b.ID, a.ID}, got.AssigneeIDs)

	// Omitted keeps; kept ones stay in order, new ones are appended.
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"priority": "low"})
	assert.Equal(t, []uint{b.ID, a.ID}, got.AssigneeIDs)
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{rep.ID, a.ID}})
	assert.Equal(t, []uint{a.ID, rep.ID}, got.AssigneeIDs)
	require.NotNil(t, got.AssignedTo)
	assert.Equal(t, a.ID, *got.AssignedTo)

	// Legacy: id means [id]; both sent = assignee_ids wins; null and [] clear.
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": b.ID})
	assert.Equal(t, []uint{b.ID}, got.AssigneeIDs)
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": a.ID, "assignee_ids": []uint{rep.ID}})
	assert.Equal(t, []uint{rep.ID}, got.AssigneeIDs)
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assigned_to": nil})
	assert.Equal(t, []uint{}, got.AssigneeIDs)
	assert.Nil(t, got.AssignedTo)
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{a.ID}})
	_, got, _ = e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{}})
	assert.Equal(t, []uint{}, got.AssigneeIDs)
	assert.Nil(t, got.AssignedTo)

	// Legacy on create.
	legacy := e.create(rep, map[string]interface{}{"title": "Legacy", "assigned_to": a.ID})
	assert.Equal(t, []uint{a.ID}, legacy.AssigneeIDs)

	// The old column is kept in step.
	var stored models.TeamBoardCard
	require.NoError(t, db.First(&stored, legacy.ID).Error)
	require.NotNil(t, stored.AssignedTo)
	assert.Equal(t, a.ID, *stored.AssignedTo)
}

func TestTeamBoardAssignees_Validation(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).Update("is_active", false).Error)

	many := make([]uint, 0, 11)
	for i := 0; i < 11; i++ {
		many = append(many, rep.ID)
	}
	for name, tc := range map[string]struct {
		body  map[string]interface{}
		field string
		code  string
	}{
		"missing user":  {map[string]interface{}{"assignee_ids": []uint{99999}}, "assignee_ids", "invalid"},
		"inactive user": {map[string]interface{}{"assignee_ids": []uint{rep.ID, inactive.ID}}, "assignee_ids", "invalid"},
		"duplicate":     {map[string]interface{}{"assignee_ids": []uint{rep.ID, rep.ID}}, "assignee_ids", "duplicate"},
		"too many":      {map[string]interface{}{"assignee_ids": many}, "assignee_ids", "too_many"},
		"not a list":    {map[string]interface{}{"assignee_ids": "x"}, "assignee_ids", "invalid"},
		"legacy":        {map[string]interface{}{"assigned_to": inactive.ID}, "assigned_to", "invalid"},
	} {
		body := map[string]interface{}{"title": "x"}
		for k, v := range tc.body {
			body[k] = v
		}
		resp, out := e.raw(rep, http.MethodPost, teamBoardPath, body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, name)
		assert.Contains(t, tbAssigneeCodes(out, tc.field), tc.code, name)
	}
	var n int64
	require.NoError(t, db.Model(&models.TeamBoardCard{}).Count(&n).Error)
	assert.Zero(t, n)

	// Ten distinct users are the limit.
	ids := []uint{}
	for i := 0; i < 10; i++ {
		ids = append(ids, testutil.CreateUser(t, db, models.RoleOperation).ID)
	}
	card := e.create(rep, map[string]interface{}{"title": "Ten", "assignee_ids": ids})
	assert.Len(t, card.AssigneeIDs, 10)
	extra := testutil.CreateUser(t, db, models.RoleOperation)
	resp, out := e.raw(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"assignee_ids": append(ids, extra.ID)})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, tbAssigneeCodes(out, "assignee_ids"), "too_many")

	// A since-deactivated assignee who stays on the card is not re-validated.
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", ids[0]).Update("is_active", false).Error)
	resp, _ = e.raw(rep, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"assignee_ids": ids[:3]})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestTeamBoardAssignees_Filters(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	a := testutil.CreateUser(t, db, models.RoleOperation)
	b := testutil.CreateUser(t, db, models.RoleSalesManager)

	solo := e.create(rep, map[string]interface{}{"title": "Solo", "assignee_ids": []uint{a.ID}})
	both := e.create(rep, map[string]interface{}{"title": "Both", "assignee_ids": []uint{a.ID, rep.ID}})
	bOnly := e.create(rep, map[string]interface{}{"title": "B", "assignee_ids": []uint{b.ID}})
	free := e.create(rep, map[string]interface{}{"title": "Free"})

	ids := func(q string) []uint { return listIDs(t, app, teamBoardPath+q, rep.ID, rep.Role) }
	assert.ElementsMatch(t, []uint{solo.ID, both.ID}, ids("?assigned_to="+itoa(a.ID)), "any assignee matches")
	assert.ElementsMatch(t, []uint{bOnly.ID}, ids("?assigned_to="+itoa(b.ID)))
	assert.ElementsMatch(t, []uint{free.ID}, ids("?assigned_to=unassigned"))
	assert.ElementsMatch(t, []uint{both.ID}, ids("?mine=true"))
	assert.ElementsMatch(t, []uint{both.ID}, ids("?mine=true&q=both"))
	assert.ElementsMatch(t, []uint{solo.ID, both.ID, bOnly.ID, free.ID}, ids(""))

	// The list carries assignee_ids, trash too.
	resp, out := e.raw(rep, http.MethodGet, teamBoardPath+"?q=Both", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	row := out["data"].([]interface{})[0].(map[string]interface{})
	assert.Equal(t, []interface{}{float64(a.ID), float64(rep.ID)}, row["assignee_ids"])
	e.raw(rep, http.MethodDelete, teamBoardPath+"/"+itoa(both.ID), nil)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	_, out = e.raw(admin, http.MethodGet, teamBoardPath+"/trash", nil)
	assert.Equal(t, []interface{}{float64(a.ID), float64(rep.ID)}, out["data"].([]interface{})[0].(map[string]interface{})["assignee_ids"])
	// Restore keeps the list.
	_, restored, _ := e.call(admin, http.MethodPost, teamBoardPath+"/"+itoa(both.ID)+"/restore", nil)
	assert.Equal(t, []uint{a.ID, rep.ID}, restored.AssigneeIDs)
}

func TestTeamBoardAssignees_NotificationsAndHistory(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	a := testutil.CreateUser(t, db, models.RoleOperation)
	b := testutil.CreateUser(t, db, models.RoleSalesManager)

	// Create: everyone but the actor.
	card := e.create(rep, map[string]interface{}{"title": "Shared", "assignee_ids": []uint{rep.ID, a.ID}})
	path := teamBoardPath + "/" + itoa(card.ID)
	_, total := getNotifications(t, app, a, "")
	assert.EqualValues(t, 1, total)
	_, total = getNotifications(t, app, rep, "")
	assert.Zero(t, total, "never the actor")

	// Patch: only the newly added b; a stays and is not notified again.
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{a.ID, b.ID}})
	_, total = getNotifications(t, app, a, "")
	assert.EqualValues(t, 1, total)
	_, total = getNotifications(t, app, b, "")
	assert.EqualValues(t, 1, total)

	// Removing someone and re-sending the same list sends nothing.
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{b.ID, a.ID}})
	_, total = getNotifications(t, app, a, "")
	assert.EqualValues(t, 1, total)
	// The actor adding themselves is not notified.
	e.call(b, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{a.ID, b.ID, rep.ID}})
	_, total = getNotifications(t, app, b, "")
	assert.EqualValues(t, 1, total)
	_, total = getNotifications(t, app, rep, "")
	assert.EqualValues(t, 1, total, "rep was added by b")

	// History: one reassigned entry per change with {added, removed}.
	e.call(rep, http.MethodPatch, path, map[string]interface{}{"assignee_ids": []uint{b.ID, rep.ID}})
	_, out := e.raw(rep, http.MethodGet, path+"/history", nil)
	items := out["data"].([]interface{})
	first := items[0].(map[string]interface{})
	assert.Equal(t, "reassigned", first["action"])
	assert.Equal(t, map[string]interface{}{"added": []interface{}{}, "removed": []interface{}{float64(a.ID)}}, first["details"])
	second := items[1].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{"added": []interface{}{float64(rep.ID)}, "removed": []interface{}{}}, second["details"])

	// An entry written before this change keeps {from, to}.
	require.NoError(t, db.Create(&models.AuditLogEntry{
		EntityType: "team_board_card", EntityID: card.ID, Action: "reassigned", ActorID: rep.ID,
		Before: models.JSONMap{"assigned_to": a.ID}, After: models.JSONMap{"assigned_to": nil},
	}).Error)
	_, out = e.raw(rep, http.MethodGet, path+"/history", nil)
	legacy := out["data"].([]interface{})[0].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{"from": float64(a.ID), "to": nil}, legacy["details"])
}

func TestTeamBoardAssignees_RecurrenceCopiesList(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	a := testutil.CreateUser(t, db, models.RoleOperation)
	b := testutil.CreateUser(t, db, models.RoleSalesManager)

	card := e.create(rep, map[string]interface{}{"title": "Weekly", "due_date": day(2), "recurrence": "weekly", "assignee_ids": []uint{b.ID, a.ID, rep.ID}})
	e.call(a, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID)+"/move", map[string]interface{}{"status": "done"})
	var next models.TeamBoardCard
	require.NoError(t, db.Where("id <> ?", card.ID).First(&next).Error)
	resp, got, _ := e.call(rep, http.MethodGet, teamBoardPath+"/"+itoa(next.ID), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []uint{b.ID, a.ID, rep.ID}, got.AssigneeIDs)
	require.NotNil(t, got.AssignedTo)
	assert.Equal(t, b.ID, *got.AssignedTo)
	// b got create + recurrence; a (actor) only create; rep got create (actor was rep: none) + recurrence.
	_, total := getNotifications(t, app, b, "")
	assert.EqualValues(t, 2, total)
	_, total = getNotifications(t, app, a, "")
	assert.EqualValues(t, 1, total)
	_, total = getNotifications(t, app, rep, "")
	assert.EqualValues(t, 1, total)
	// The original keeps its list.
	_, orig, _ := e.call(rep, http.MethodGet, teamBoardPath+"/"+itoa(card.ID), nil)
	assert.Equal(t, []uint{b.ID, a.ID, rep.ID}, orig.AssigneeIDs)
}

func TestTeamBoardAssignees_Backfill(t *testing.T) {
	_, db := testutil.App(t)
	u := testutil.CreateUser(t, db, models.RoleOperation)
	v := testutil.CreateUser(t, db, models.RoleSalesRep)
	// Written the old way: only the column.
	old := models.TeamBoardCard{Title: "old", Status: "todo", AssignedTo: &u.ID}
	noOne := models.TeamBoardCard{Title: "none", Status: "todo"}
	has := models.TeamBoardCard{Title: "has rows", Status: "todo", AssignedTo: &u.ID}
	require.NoError(t, db.Create(&old).Error)
	require.NoError(t, db.Create(&noOne).Error)
	require.NoError(t, db.Create(&has).Error)
	require.NoError(t, db.Create(&models.TeamBoardCardAssignee{CardID: has.ID, UserID: v.ID}).Error)

	require.NoError(t, database.BackfillTeamBoardAssignees(db))
	require.NoError(t, database.BackfillTeamBoardAssignees(db), "idempotent")

	var rows []models.TeamBoardCardAssignee
	require.NoError(t, db.Order("id").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, has.ID, rows[0].CardID)
	assert.Equal(t, v.ID, rows[0].UserID, "a card with rows is left alone")
	assert.Equal(t, old.ID, rows[1].CardID)
	assert.Equal(t, u.ID, rows[1].UserID)
}

func TestTeamBoardAssignees_DeactivatedUserStaysOnCard(t *testing.T) {
	// Team Board cards are not part of a deactivate/delete hand-off (like the
	// legacy assigned_to): the assignment stays as history and the card stays
	// editable.
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	a := testutil.CreateUser(t, db, models.RoleOperation)
	b := testutil.CreateUser(t, db, models.RoleSalesRep)
	card := e.create(admin, map[string]interface{}{"title": "Keep", "assignee_ids": []uint{a.ID, b.ID}})

	resp, _ := e.raw(admin, http.MethodPut, "/api/v1/users/"+itoa(a.ID), map[string]interface{}{
		"email": a.Email, "first_name": a.FirstName, "last_name": a.LastName, "role": a.Role, "status": "inactive", "reassign_to": b.ID,
	})
	require.Equal(t, http.StatusOK, resp.StatusCode)

	_, got, _ := e.call(admin, http.MethodGet, teamBoardPath+"/"+itoa(card.ID), nil)
	assert.Equal(t, []uint{a.ID, b.ID}, got.AssigneeIDs)
	resp, got, _ = e.call(admin, http.MethodPatch, teamBoardPath+"/"+itoa(card.ID), map[string]interface{}{"priority": "high"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []uint{a.ID, b.ID}, got.AssigneeIDs)
}
