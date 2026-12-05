package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// lead_stages is a seed-once config table (not wiped between tests, like
// prospect_stages), so every test here puts back what it changed.
func restoreLeadStages(t *testing.T, db *gorm.DB, extra ...string) {
	t.Cleanup(func() {
		if len(extra) > 0 {
			db.Unscoped().Where("name IN ?", extra).Delete(&models.LeadStage{})
		}
		for _, d := range models.DefaultLeadStages {
			db.Model(&models.LeadStage{}).Where("sort_order = ? AND name IN ?", d.SortOrder, []string{d.Name, "Called", "Ready"}).
				Updates(map[string]interface{}{
					"name": d.Name, "is_active": true, "is_qualified_stage": d.IsQualifiedStage,
					"is_disqualified_stage": d.IsDisqualifiedStage, "is_parked_stage": d.IsParkedStage,
				})
		}
	})
}

func leadStageByName(t *testing.T, db *gorm.DB, name string) models.LeadStage {
	t.Helper()
	var s models.LeadStage
	require.NoError(t, db.Where("name = ?", name).First(&s).Error)
	return s
}

func TestLeadStages_SeededAndListOpen(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	var out struct {
		Data []models.LeadStage `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/admin/lead-stages", nil, rep.ID, rep.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	byName := map[string]models.LeadStage{}
	for _, s := range out.Data {
		byName[s.Name] = s
	}
	for _, name := range []string{"New", "Contacted", "Qualified", "Nurturing", "Disqualified"} {
		assert.Contains(t, byName, name)
	}
	assert.True(t, byName["Qualified"].IsQualifiedStage)
	assert.True(t, byName["Nurturing"].IsParkedStage)
	assert.True(t, byName["Disqualified"].IsDisqualifiedStage)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-stages", map[string]interface{}{"name": "Proposal"}, rep.ID, rep.Role), nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "writes are Admin-only")
}

func TestLeadStages_Validation(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	post := func(body map[string]interface{}) int {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-stages", body, admin.ID, admin.Role), nil).StatusCode
	}
	assert.Equal(t, http.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Converted"}), "reserved for the Overview lane")
	assert.Equal(t, http.StatusUnprocessableEntity, post(map[string]interface{}{"name": "A status name far too long"}), "leads.status is varchar(25)")
	assert.Equal(t, http.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Contacted"}), "duplicate")
	assert.Equal(t, http.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Both", "is_qualified_stage": true, "is_parked_stage": true}), "one meaning per status")
}

// A new status works on Leads at once; deactivating it stops new use.
func TestLeadStages_AddUseDeactivate(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	restoreLeadStages(t, db, "Proposal")

	var created struct {
		Data models.LeadStage `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-stages", map[string]interface{}{
		"name": "Proposal", "sort_order": 2, "stale_days": 5,
	}, admin.ID, admin.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.True(t, created.Data.IsActive)

	createLead := func() int {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
			"name": "Pat Doe", "source": "Website", "status": "Proposal",
		}, admin.ID, admin.Role), nil).StatusCode
	}
	assert.Equal(t, http.StatusCreated, createLead())

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/admin/lead-stages/"+itoa(created.Data.ID), nil, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, http.StatusUnprocessableEntity, createLead(), "a deactivated status can't be picked")

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
		"name": "Pat Doe", "source": "Website", "status": "Interested",
	}, admin.ID, admin.Role), nil)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, "an unknown status is refused")
}

// Renaming a status carries Leads and scoring rules along.
func TestLeadStages_RenameCarriesLeadsAndScoringRules(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	restoreLeadStages(t, db)

	lead := &models.Lead{Name: "Jordan Lee", Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted}
	require.NoError(t, db.Create(lead).Error)
	rule := &models.LeadScoringCriterion{Name: "Was contacted", Field: "status", MatchValue: "Contacted", Weight: 5, IsActive: true}
	require.NoError(t, db.Create(rule).Error)
	t.Cleanup(func() { db.Unscoped().Delete(&models.LeadScoringCriterion{}, rule.ID) })

	contacted := leadStageByName(t, db, "Contacted")
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/lead-stages/"+itoa(contacted.ID), map[string]interface{}{
		"name": "Called", "sort_order": contacted.SortOrder,
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var reloaded models.Lead
	require.NoError(t, db.First(&reloaded, lead.ID).Error)
	assert.Equal(t, models.LeadStatus("Called"), reloaded.Status)
	var reRule models.LeadScoringCriterion
	require.NoError(t, db.Unscoped().First(&reRule, rule.ID).Error)
	assert.Equal(t, "Called", reRule.MatchValue)
}

// Convert follows the flag, not the name "Qualified"; only one stage holds it.
func TestLeadStages_ConvertUsesQualifiedFlag(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	restoreLeadStages(t, db)

	qualified := leadStageByName(t, db, "Qualified")
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/lead-stages/"+itoa(qualified.ID), map[string]interface{}{
		"name": "Ready", "sort_order": qualified.SortOrder, "is_qualified_stage": true,
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	company := seedCompany(t, db)
	lead := &models.Lead{Name: "Jordan Lee", CompanyID: &company.ID, Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	require.NoError(t, db.Create(lead).Error)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/convert", map[string]interface{}{
		"deal": map[string]interface{}{"title": "Acme Deal", "value": 5000, "stage": "Lead"},
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var reloaded models.Lead
	require.NoError(t, db.First(&reloaded, lead.ID).Error)
	assert.Equal(t, models.LeadStatus("Ready"), reloaded.Status)

	// Flagging another stage moves the flag rather than doubling it.
	contacted := leadStageByName(t, db, "Contacted")
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/lead-stages/"+itoa(contacted.ID), map[string]interface{}{
		"name": "Contacted", "sort_order": contacted.SortOrder, "is_qualified_stage": true,
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var flagged []models.LeadStage
	require.NoError(t, db.Where("is_qualified_stage = ?", true).Find(&flagged).Error)
	require.Len(t, flagged, 1)
	assert.Equal(t, "Contacted", flagged[0].Name)
}

// sort=status follows the configured order.
func TestLeadStages_SortByStatusFollowsOrder(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	restoreLeadStages(t, db, "Hot")

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-stages", map[string]interface{}{
		"name": "Hot", "sort_order": -1,
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	for _, l := range []models.Lead{
		{Name: "B", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew},
		{Name: "A", Source: models.LeadSourceWebsite, Status: "Hot"},
		{Name: "C", Source: models.LeadSourceWebsite, Status: models.LeadStatusDisqualified},
	} {
		require.NoError(t, db.Create(&l).Error)
	}
	var out struct {
		Data []models.Lead `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads?sort=status", nil, admin.ID, admin.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, out.Data, 3)
	assert.Equal(t, []string{"A", "B", "C"}, []string{out.Data[0].Name, out.Data[1].Name, out.Data[2].Name})
}

// A Lead created without a status gets the first plain status; with none
// active, the first active status (the frontend's defaultStatus rule).
func TestLeadStages_DefaultStatus(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	restoreLeadStages(t, db)

	create := func() string {
		var out struct {
			Data models.Lead `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
			"name": "Pat Doe", "source": "Website",
		}, admin.ID, admin.Role), &out)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		return string(out.Data.Status)
	}
	assert.Equal(t, "New", create())

	require.NoError(t, db.Model(&models.LeadStage{}).Where("name = ?", "New").Update("is_active", false).Error)
	assert.Equal(t, "Contacted", create())

	require.NoError(t, db.Model(&models.LeadStage{}).Where("name = ?", "Contacted").Update("is_active", false).Error)
	assert.Equal(t, "Qualified", create(), "no plain status left: the first active one")
}

// Names up to 25 characters (2026-12-05; was 16) work end to end, on a Lead.
func TestLeadStages_TwentyFiveCharacterName(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	name := "Waiting for customer call" // 25 characters
	require.Len(t, []rune(name), 25)
	restoreLeadStages(t, db, name)
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-stages", map[string]interface{}{"name": name, "sort_order": 3}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
		"name": "Pat Doe", "source": "Website", "status": name,
	}, admin.ID, admin.Role), nil)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
}
