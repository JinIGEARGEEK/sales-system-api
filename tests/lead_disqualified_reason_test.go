package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// A Lead's disqualified_reason (LeadHandler.Update/UpdateStatus,
// resolveLeadDisqualifiedReason): set while the Lead is in the disqualified
// stage, kept there when the key is omitted, cleared by null/"" or by any
// move out of Disqualified, and 422 for a value outside the list.
func TestLeadDisqualifiedReason(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := &models.Lead{
		Name: "Morgan Diaz", Email: "morgan@example.com", Source: models.LeadSourceWebsite,
		Status: models.LeadStatusContacted, AssignedTo: &rep.ID,
	}
	require.NoError(t, db.Create(lead).Error)
	path := "/api/v1/leads/" + itoa(lead.ID)

	reason := func() *string {
		t.Helper()
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		return got.DisqualifiedReason
	}
	send := func(method, target string, body map[string]interface{}) (int, map[string][]string) {
		t.Helper()
		var out struct {
			Error struct {
				Fields map[string][]string `json:"fields"`
			} `json:"error"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, method, target, body, rep.ID, rep.Role), &out)
		return resp.StatusCode, out.Error.Fields
	}
	putBody := func(extra map[string]interface{}) map[string]interface{} {
		b := map[string]interface{}{"name": "Morgan Diaz", "email": "morgan@example.com", "source": "Website", "assigned_to": rep.ID}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	setDisqualified := func(r string) {
		t.Helper()
		code, _ := send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Disqualified", "disqualified_reason": r})
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, reason())
		require.Equal(t, r, *reason())
	}

	t.Run("set on status PATCH, returned in the response", func(t *testing.T) {
		var out struct {
			Data models.Lead `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, path+"/status",
			map[string]interface{}{"status": "Disqualified", "disqualified_reason": "no_budget"}, rep.ID, rep.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.NotNil(t, out.Data.DisqualifiedReason)
		assert.Equal(t, "no_budget", *out.Data.DisqualifiedReason)
		assert.Equal(t, "no_budget", *reason())
	})

	t.Run("kept when omitted on PUT, PATCH and status PATCH", func(t *testing.T) {
		setDisqualified("competitor")
		code, _ := send(http.MethodPut, path, putBody(map[string]interface{}{"status": "Disqualified", "notes": "gone with a rival"}))
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, reason())
		assert.Equal(t, "competitor", *reason())

		code, _ = send(http.MethodPatch, path, map[string]interface{}{"notes": "still gone"})
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, reason())
		assert.Equal(t, "competitor", *reason())

		code, _ = send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Disqualified", "position": 5})
		require.Equal(t, http.StatusOK, code)
		require.NotNil(t, reason())
		assert.Equal(t, "competitor", *reason())
	})

	t.Run("changed on PUT and PATCH", func(t *testing.T) {
		setDisqualified("competitor")
		code, _ := send(http.MethodPut, path, putBody(map[string]interface{}{"status": "Disqualified", "disqualified_reason": "bad_timing"}))
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "bad_timing", *reason())
		code, _ = send(http.MethodPatch, path, map[string]interface{}{"disqualified_reason": "duplicate"})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "duplicate", *reason())
	})

	t.Run("null or empty clears it", func(t *testing.T) {
		setDisqualified("no_need")
		code, _ := send(http.MethodPatch, path, map[string]interface{}{"disqualified_reason": nil})
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason())

		setDisqualified("no_need")
		code, _ = send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Disqualified", "disqualified_reason": ""})
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason())
	})

	t.Run("leaving Disqualified clears it via status PATCH", func(t *testing.T) {
		setDisqualified("unreachable")
		code, _ := send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Nurturing", "disqualified_reason": "unreachable"})
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason(), "a reason sent with a non-disqualified status is dropped")
	})

	t.Run("leaving Disqualified clears it via PUT and PATCH", func(t *testing.T) {
		setDisqualified("not_a_fit")
		code, _ := send(http.MethodPut, path, putBody(map[string]interface{}{"status": "Contacted"}))
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason())

		setDisqualified("not_a_fit")
		code, _ = send(http.MethodPatch, path, map[string]interface{}{"status": "New"})
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason())
	})

	t.Run("not required", func(t *testing.T) {
		code, _ := send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Contacted"})
		require.Equal(t, http.StatusOK, code)
		code, _ = send(http.MethodPatch, path+"/status", map[string]interface{}{"status": "Disqualified"})
		require.Equal(t, http.StatusOK, code)
		assert.Nil(t, reason())
	})

	t.Run("an unknown value is a 422", func(t *testing.T) {
		setDisqualified("other")
		for _, req := range []struct {
			method, target string
			body           map[string]interface{}
		}{
			{http.MethodPatch, path + "/status", map[string]interface{}{"status": "Disqualified", "disqualified_reason": "too_pricey"}},
			{http.MethodPut, path, putBody(map[string]interface{}{"status": "Disqualified", "disqualified_reason": "too_pricey"})},
			{http.MethodPatch, path, map[string]interface{}{"disqualified_reason": "NO_BUDGET"}},
			// Invalid even where it would be cleared anyway.
			{http.MethodPatch, path + "/status", map[string]interface{}{"status": "Contacted", "disqualified_reason": "nope"}},
		} {
			code, fields := send(req.method, req.target, req.body)
			assert.Equal(t, http.StatusUnprocessableEntity, code, "%s %s", req.method, req.target)
			assert.Equal(t, []string{"invalid"}, fields["disqualified_reason"])
		}
		assert.Equal(t, "other", *reason(), "a rejected request changes nothing")
	})

	t.Run("converting clears it", func(t *testing.T) {
		setDisqualified("bad_timing")
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path+"/convert",
			map[string]interface{}{"company_name": "Diaz Co", "deal": map[string]interface{}{"title": "Diaz deal", "value": 1000, "channel": "Website"}},
			rep.ID, rep.Role), nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		assert.Equal(t, models.LeadStatusQualified, got.Status)
		assert.NotNil(t, got.ConvertedDealID)
		assert.Nil(t, got.DisqualifiedReason)
	})
}
