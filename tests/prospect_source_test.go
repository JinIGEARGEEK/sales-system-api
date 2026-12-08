package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// TestProspectCreate_UsesLeadSourceList guards that Prospect.source
// validates against the Lead source list (LeadSourceOption) since
// 2026-12-08: a Lead source is accepted, a value from the retired
// Prospect-only list is not.
func TestProspectCreate_UsesLeadSourceList(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)

	create := func(source string) int {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "Riley Chen", "source": source,
		}, marketing.ID, marketing.Role)
		return doJSON(t, app, req, nil).StatusCode
	}
	assert.Equal(t, http.StatusCreated, create("Website"))
	assert.Equal(t, http.StatusUnprocessableEntity, create("LINE OA"))
}

// TestProspectUpdate_KeepsUnchangedRetiredSource guards that a Prospect
// saved with a source from the retired Prospect-only list stays editable
// while its source is left unchanged, but can't be switched to another
// value outside the Lead source list.
func TestProspectUpdate_KeepsUnchangedRetiredSource(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)
	prospect := &models.Prospect{Name: "Pran B.", Source: "LINE OA", Status: models.ProspectStatusNew}
	require.NoError(t, db.Create(prospect).Error)

	put := func(source string) int {
		req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/prospects/"+itoa(prospect.ID), map[string]interface{}{
			"name": "Pran B.", "source": source, "status": "New",
		}, marketing.ID, marketing.Role)
		return doJSON(t, app, req, nil).StatusCode
	}
	assert.Equal(t, http.StatusOK, put("LINE OA"))
	assert.Equal(t, http.StatusUnprocessableEntity, put("Cold Outreach"))
	assert.Equal(t, http.StatusOK, put("Referral"))
}

// TestProspectSources_EndpointRemoved guards that the separate Prospect
// source list is gone: Admins manage one source list at /admin/lead-sources.
func TestProspectSources_EndpointRemoved(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/admin/prospect-sources", nil, admin.ID, admin.Role)
	assert.Equal(t, http.StatusNotFound, doJSON(t, app, req, nil).StatusCode)
}

// TestProspectCreate_DeactivatedLeadSourceRejected guards that deactivating
// a Lead source also stops new Prospects from using it.
func TestProspectCreate_DeactivatedLeadSourceRejected(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)

	// lead_source_options is a seed-once config table excluded from
	// TruncateAll: hard-delete this test's row so a rerun doesn't collide
	// with the unique name.
	t.Cleanup(func() {
		db.Unscoped().Where("name = ?", "Trade Show").Delete(&models.LeadSourceOption{})
	})

	var created struct {
		Data models.LeadSourceOption `json:"data"`
	}
	createReq := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-sources", map[string]interface{}{
		"name": "Trade Show",
	}, admin.ID, admin.Role)
	require.Equal(t, http.StatusCreated, doJSON(t, app, createReq, &created).StatusCode)

	prospect := func(name string) int {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": name, "source": "Trade Show",
		}, marketing.ID, marketing.Role)
		return doJSON(t, app, req, nil).StatusCode
	}
	require.Equal(t, http.StatusCreated, prospect("Jamie Park"))

	deleteReq := testutil.AuthRequest(t, http.MethodDelete, "/api/v1/admin/lead-sources/"+itoa(created.Data.ID), nil, admin.ID, admin.Role)
	require.Equal(t, http.StatusNoContent, doJSON(t, app, deleteReq, nil).StatusCode)

	assert.Equal(t, http.StatusUnprocessableEntity, prospect("Alex Kim"), "deactivated source must no longer validate")
}
