package apitests

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func newLead(t *testing.T, db *gorm.DB, status models.LeadStatus, owner *models.User, companyID *uint) *models.Lead {
	t.Helper()
	lead := &models.Lead{Name: "Somchai", Status: status, CompanyID: companyID}
	if owner != nil {
		lead.AssignedTo = &owner.ID
	}
	require.NoError(t, db.Create(lead).Error)
	return lead
}

func activityOn(lead *models.Lead, kind models.ActivityType) map[string]interface{} {
	return map[string]interface{}{"type": kind, "subject": "First contact", "related_type": "lead", "related_id": lead.ID}
}

func leadStatusOf(t *testing.T, db *gorm.DB, id uint) models.LeadStatus {
	t.Helper()
	var lead models.Lead
	require.NoError(t, db.First(&lead, id).Error)
	return lead.Status
}

// A call, email or meeting logged on a New Lead moves it to Contacted with
// everything PATCH /leads/:id/status does.
func TestFirstContact_MovesTheLead(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	require.NoError(t, db.Create(&models.WebhookSubscription{Name: "sync", URL: "https://example.com/hook", Secret: "s", IsActive: true,
		Events: []string{models.EventLeadUpdated}}).Error)
	require.NoError(t, db.Create(&models.Lead{Name: "Already there", Status: models.LeadStatusContacted, Position: 7}).Error)

	kinds := []models.ActivityType{models.ActivityTypeCall, models.ActivityTypeEmail, models.ActivityTypeMeeting, models.ActivityTypeLine}
	for _, kind := range kinds {
		lead := newLead(t, db, models.LeadStatusNew, rep, &company.ID)
		var out struct {
			Data map[string]interface{} `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", activityOn(lead, kind), rep.ID, rep.Role), &out)
		require.Equal(t, fiber.StatusCreated, resp.StatusCode)
		assert.Equal(t, "Contacted", out.Data["lead_status"], kind)
		assert.Equal(t, "First contact", out.Data["subject"], "the activity's own fields are where they were")
		assert.Equal(t, string(kind), out.Data["type"])
		assert.NotZero(t, out.Data["id"])
		assert.Equal(t, rep.FirstName+" "+rep.LastName, out.Data["created_by"])

		var moved models.Lead
		require.NoError(t, db.First(&moved, lead.ID).Error)
		assert.Equal(t, models.LeadStatusContacted, moved.Status)
		require.NotNil(t, moved.PreviousStage)
		assert.Equal(t, "New", *moved.PreviousStage)
		assert.True(t, moved.StageEnteredAt.After(*lead.StageEnteredAt))
		assert.Greater(t, moved.Position, 7.0, "at the end of the new lane")
		assert.NotZero(t, moved.Score, "rescored, with the activity counted")
	}

	var companyLog []models.Activity
	require.NoError(t, db.Where("related_type = ? AND related_id = ?", models.RelatedTypeCompany, company.ID).Find(&companyLog).Error)
	require.Len(t, companyLog, len(kinds))
	assert.Equal(t, "Lead status changed: New → Contacted", companyLog[0].Subject)
	assert.Equal(t, rep.ID, companyLog[0].CreatedByID)
	var events int64
	db.Model(&models.WebhookDelivery{}).Where("event = ?", models.EventLeadUpdated).Count(&events)
	assert.EqualValues(t, len(kinds), events)
}

func TestFirstContact_LeavesTheLeadAlone(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	operation := testutil.CreateUser(t, db, models.RoleOperation)
	deal := seedDeal(t, db, nil)
	converted := newLead(t, db, models.LeadStatusNew, rep, nil)
	require.NoError(t, db.Model(converted).UpdateColumn("converted_deal_id", deal.ID).Error)

	for name, tc := range map[string]struct {
		lead *models.Lead
		kind models.ActivityType
		by   *models.User
	}{
		"a note":               {newLead(t, db, models.LeadStatusNew, rep, nil), models.ActivityTypeNote, rep},
		"already contacted":    {newLead(t, db, models.LeadStatusContacted, rep, nil), models.ActivityTypeCall, rep},
		"parked":               {newLead(t, db, models.LeadStatusNurturing, rep, nil), models.ActivityTypeCall, rep},
		"converted":            {converted, models.ActivityTypeCall, rep},
		"someone else's lead":  {newLead(t, db, models.LeadStatusNew, other, nil), models.ActivityTypeCall, rep},
		"a role without leads": {newLead(t, db, models.LeadStatusNew, nil, nil), models.ActivityTypeCall, operation},
	} {
		t.Run(name, func(t *testing.T) {
			var out struct {
				Data map[string]interface{} `json:"data"`
			}
			resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", activityOn(tc.lead, tc.kind), tc.by.ID, tc.by.Role), &out)
			require.Equal(t, fiber.StatusCreated, resp.StatusCode, "the activity is saved either way")
			assert.NotContains(t, out.Data, "lead_status")
			assert.Equal(t, tc.lead.Status, leadStatusOf(t, db, tc.lead.ID))
		})
	}

	t.Run("a manager may, on anyone's lead", func(t *testing.T) {
		manager := testutil.CreateUser(t, db, models.RoleSalesManager)
		lead := newLead(t, db, models.LeadStatusNew, other, nil)
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", activityOn(lead, models.ActivityTypeCall), manager.ID, manager.Role), nil)
		require.Equal(t, fiber.StatusCreated, resp.StatusCode)
		assert.Equal(t, models.LeadStatusContacted, leadStatusOf(t, db, lead.ID))
	})
}

// The statuses are the Admin's: whichever comes next by order, unless it
// carries a meaning.
func TestFirstContact_FollowsConfiguredStatuses(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	call := func(lead *models.Lead) models.LeadStatus {
		t.Helper()
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", activityOn(lead, models.ActivityTypeCall), rep.ID, rep.Role), nil)
		require.Equal(t, fiber.StatusCreated, resp.StatusCode)
		return leadStatusOf(t, db, lead.ID)
	}

	t.Run("renamed", func(t *testing.T) {
		restoreLeadStages(t, db)
		require.NoError(t, db.Model(&models.LeadStage{}).Where("name = ?", "Contacted").Update("name", "Called").Error)
		assert.EqualValues(t, "Called", call(newLead(t, db, models.LeadStatusNew, rep, nil)))
	})
	t.Run("next one is flagged", func(t *testing.T) {
		restoreLeadStages(t, db)
		// Without Contacted the next status is Qualified: that's a decision.
		require.NoError(t, db.Model(&models.LeadStage{}).Where("name = ?", "Contacted").Update("is_active", false).Error)
		assert.Equal(t, models.LeadStatusNew, call(newLead(t, db, models.LeadStatusNew, rep, nil)))
	})
}

// An API key needs leads:write to move the Lead, as on
// PATCH /open/leads/:id/status; without it only the activity is logged.
func TestFirstContact_OpenAPIScope(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	for scopes, want := range map[string]models.LeadStatus{
		models.ScopeActivitiesWrite:                                models.LeadStatusNew,
		models.ScopeActivitiesWrite + " " + models.ScopeLeadsWrite: models.LeadStatusContacted,
	} {
		t.Run(scopes, func(t *testing.T) {
			list := []string{models.ScopeActivitiesWrite}
			if want == models.LeadStatusContacted {
				list = append(list, models.ScopeLeadsWrite)
			}
			var key struct {
				Data struct {
					Key string `json:"key"`
				} `json:"data"`
			}
			req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/api-keys",
				map[string]interface{}{"name": "Key " + scopes, "owner_user_id": admin.ID, "scopes": list}, admin.ID, admin.Role)
			require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, &key).StatusCode)

			lead := newLead(t, db, models.LeadStatusNew, nil, nil)
			require.Equal(t, fiber.StatusCreated, openStatus(t, app, http.MethodPost, "/api/v1/open/activities", activityOn(lead, models.ActivityTypeCall), key.Data.Key))
			assert.Equal(t, want, leadStatusOf(t, db, lead.ID))
		})
	}
}

// The activity is what the person asked for: a move that can't be saved
// doesn't take it down.
func TestFirstContact_MoveFailureKeepsTheActivity(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := newLead(t, db, models.LeadStatusNew, rep, nil)
	require.NoError(t, db.Exec("ALTER TABLE leads ADD CONSTRAINT test_no_contacted CHECK (status <> 'Contacted')").Error)
	t.Cleanup(func() { db.Exec("ALTER TABLE leads DROP CONSTRAINT IF EXISTS test_no_contacted") })

	var out struct {
		Data map[string]interface{} `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", activityOn(lead, models.ActivityTypeCall), rep.ID, rep.Role), &out)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	assert.NotContains(t, out.Data, "lead_status")
	assert.Equal(t, models.LeadStatusNew, leadStatusOf(t, db, lead.ID))
	var saved int64
	db.Model(&models.Activity{}).Where("related_type = ? AND related_id = ?", models.RelatedTypeLead, lead.ID).Count(&saved)
	assert.EqualValues(t, 1, saved)
}
