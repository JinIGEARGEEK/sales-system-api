package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// PUT /activities/:id — only the author edits; what they wrote changes, the
// record it's on and its date don't, and edited_at is stamped.
func TestActivityUpdate_AuthorOnly(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)

	past := time.Now().AddDate(0, 0, -3).Truncate(time.Second)
	activity := &models.Activity{
		Type: models.ActivityTypeNote, Notes: "first draft", RelatedType: models.RelatedTypeCompany,
		RelatedID: company.ID, CreatedByID: author.ID,
	}
	activity.CreatedAt = past
	require.NoError(t, db.Create(activity).Error)
	path := "/api/v1/activities/" + itoa(activity.ID)
	body := map[string]interface{}{"type": "meeting", "notes": "final notes", "related_id": 999, "created_at": time.Now().Format(time.RFC3339)}

	for _, u := range []*models.User{other, admin} {
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, body, u.ID, u.Role), nil)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, "role %s isn't the author", u.Role)
	}

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{"notes": "  "}, author.ID, author.Role), nil)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, "can't blank a note")

	var out struct {
		Data models.Activity `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, body, author.ID, author.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "final notes", out.Data.Notes)
	assert.Equal(t, models.ActivityTypeMeeting, out.Data.Type)
	assert.Equal(t, author.ID, out.Data.CreatedByID)
	assert.Equal(t, fullName(author), out.Data.CreatedBy)
	require.NotNil(t, out.Data.EditedAt)

	var reloaded models.Activity
	require.NoError(t, db.First(&reloaded, activity.ID).Error)
	assert.Equal(t, "final notes", reloaded.Notes)
	assert.Equal(t, company.ID, reloaded.RelatedID, "the record it's on stays")
	assert.WithinDuration(t, past, reloaded.CreatedAt, time.Second, "its date stays")
	assert.NotNil(t, reloaded.EditedAt)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{"notes": "kept type"}, author.ID, author.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, models.ActivityTypeMeeting, out.Data.Type, "omitted type is kept")
}

// Editing in a new @mention notifies that teammate; one already mentioned
// isn't notified again, and a removed mention drops out of the list.
func TestActivityUpdate_NotifiesOnlyNewMentions(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	first := testutil.CreateUser(t, db, models.RoleSalesRep)
	second := testutil.CreateUser(t, db, models.RoleSalesManager)
	company := seedCompany(t, db)

	var created struct {
		Data models.Activity `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "notes": "ask @" + fullName(first), "related_type": "company", "related_id": company.ID,
		"mentioned_user_ids": []uint{first.ID},
	}, author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	path := "/api/v1/activities/" + itoa(created.Data.ID)

	var out struct {
		Data models.Activity `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{
		"notes": "ask @" + fullName(first) + " and @" + fullName(second), "mentioned_user_ids": []uint{first.ID, second.ID},
	}, author.ID, author.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.ElementsMatch(t, []int64{int64(first.ID), int64(second.ID)}, []int64(out.Data.MentionedUserIDs))
	assert.Equal(t, int64(1), unreadCount(t, app, first), "not notified twice")
	assert.Equal(t, int64(1), unreadCount(t, app, second))

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{
		"notes": "ask @" + fullName(second), "mentioned_user_ids": []uint{first.ID, second.ID},
	}, author.ID, author.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []int64{int64(second.ID)}, []int64(out.Data.MentionedUserIDs))
	assert.Equal(t, int64(1), unreadCount(t, app, second))
}
