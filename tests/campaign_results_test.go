package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func createCampaign(t *testing.T, app *fiber.App, user *models.User) models.Campaign {
	t.Helper()
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/campaigns", map[string]interface{}{
		"name": "Results", "type": "upsell",
	}, user.ID, user.Role)
	var out struct {
		Data models.Campaign `json:"data"`
	}
	require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, &out).StatusCode)
	return out.Data
}

func seedCampaignTask(t *testing.T, db *gorm.DB, campaignID uint, relatedType models.ActivityRelatedType, relatedID uint) *models.Task {
	t.Helper()
	task := &models.Task{RelatedType: relatedType, RelatedID: relatedID, Title: "Follow up", DueDate: time.Now(), Status: models.TaskStatusPending, CampaignID: &campaignID}
	require.NoError(t, db.Create(task).Error)
	return task
}

type campaignProgressBody struct {
	Data struct {
		Done          int64                        `json:"done"`
		Outcomes      map[models.TaskOutcome]int64 `json:"outcomes"`
		OpenDeals     int64                        `json:"open_deals"`
		PipelineValue float64                      `json:"pipeline_value"`
		WonDeals      int64                        `json:"won_deals"`
		WonValue      float64                      `json:"won_value"`
	} `json:"data"`
}

// TestTaskToggle_RecordsOutcome guards the optional outcome on
// PATCH /tasks/:id/toggle: set when marking done, rejected when unknown,
// cleared when the task is reopened, and the body stays optional.
func TestTaskToggle_RecordsOutcome(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	campaign := createCampaign(t, app, admin)
	task := seedCampaignTask(t, db, campaign.ID, models.RelatedTypeCompany, company.ID)
	path := "/api/v1/tasks/" + itoa(task.ID) + "/toggle"

	bad := testutil.AuthRequest(t, http.MethodPatch, path, map[string]interface{}{"outcome": "maybe"}, admin.ID, admin.Role)
	require.Equal(t, fiber.StatusUnprocessableEntity, doJSON(t, app, bad, nil).StatusCode)

	var out struct {
		Data models.Task `json:"data"`
	}
	done := testutil.AuthRequest(t, http.MethodPatch, path, map[string]interface{}{"outcome": "interested"}, admin.ID, admin.Role)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, done, &out).StatusCode)
	require.Equal(t, models.TaskStatusDone, out.Data.Status)
	require.NotNil(t, out.Data.Outcome)
	require.Equal(t, models.TaskOutcomeInterested, *out.Data.Outcome)

	reopen := testutil.AuthRequest(t, http.MethodPatch, path, nil, admin.ID, admin.Role)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, reopen, &out).StatusCode)
	require.Equal(t, models.TaskStatusPending, out.Data.Status)
	require.Nil(t, out.Data.Outcome)

	noBody := testutil.AuthRequest(t, http.MethodPatch, path, nil, admin.ID, admin.Role)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, noBody, &out).StatusCode)
	require.Equal(t, models.TaskStatusDone, out.Data.Status)
	require.Nil(t, out.Data.Outcome)
}

// TestCampaignProgress_OutcomesAndDealValue guards the results half of
// GET /campaigns/:id/progress: outcome tallies, and pipeline/won value from
// Deals the targets opened since the campaign started — each Deal once even
// when two targets (a Company and its Contact) lead to it, and excluding
// older, lost and trashed Deals.
func TestCampaignProgress_OutcomesAndDealValue(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	contact := seedContact(t, db, company.ID)
	lead := seedLead(t, db, nil)

	// A Deal from before the campaign must not count.
	before := &models.Deal{CompanyID: company.ID, ContactID: contact.ID, Title: "Old", Value: 999, Stage: models.DealStageLead, Status: models.DealStatusWon}
	require.NoError(t, db.Create(before).Error)
	require.NoError(t, db.Model(before).UpdateColumn("created_at", time.Now().Add(-48*time.Hour)).Error)

	campaign := createCampaign(t, app, admin)
	t1 := seedCampaignTask(t, db, campaign.ID, models.RelatedTypeCompany, company.ID)
	seedCampaignTask(t, db, campaign.ID, models.RelatedTypeContact, contact.ID)
	t3 := seedCampaignTask(t, db, campaign.ID, models.RelatedTypeLead, lead.ID)

	for _, step := range []struct {
		id      uint
		outcome string
	}{{t1.ID, "interested"}, {t3.ID, "no_answer"}} {
		req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(step.id)+"/toggle", map[string]interface{}{"outcome": step.outcome}, admin.ID, admin.Role)
		require.Equal(t, fiber.StatusOK, doJSON(t, app, req, nil).StatusCode)
	}

	otherCompany := seedCompany(t, db)
	otherContact := seedContact(t, db, otherCompany.ID)
	deals := []*models.Deal{
		{CompanyID: company.ID, ContactID: contact.ID, Title: "Open", Value: 1000, Stage: models.DealStageLead, Status: models.DealStatusOpen},
		{CompanyID: company.ID, ContactID: contact.ID, Title: "Won", Value: 5000, Stage: models.DealStageLead, Status: models.DealStatusWon},
		{CompanyID: company.ID, ContactID: contact.ID, Title: "Lost", Value: 7000, Stage: models.DealStageLead, Status: models.DealStatusLost},
		// Converted from the targeted Lead, under a Company no target points at.
		{CompanyID: otherCompany.ID, ContactID: otherContact.ID, Title: "From lead", Value: 300, Stage: models.DealStageLead, Status: models.DealStatusOpen, LeadID: &lead.ID},
		// Not linked to any target.
		{CompanyID: otherCompany.ID, ContactID: otherContact.ID, Title: "Unrelated", Value: 50000, Stage: models.DealStageLead, Status: models.DealStatusWon},
	}
	trashed := &models.Deal{CompanyID: company.ID, ContactID: contact.ID, Title: "Trashed", Value: 8000, Stage: models.DealStageLead, Status: models.DealStatusWon}
	for _, d := range append(deals, trashed) {
		require.NoError(t, db.Create(d).Error)
	}
	require.NoError(t, db.Delete(trashed).Error)

	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/campaigns/"+itoa(campaign.ID)+"/progress", nil, admin.ID, admin.Role)
	var body campaignProgressBody
	require.Equal(t, fiber.StatusOK, doJSON(t, app, req, &body).StatusCode)

	require.Equal(t, int64(2), body.Data.Done)
	require.Equal(t, int64(1), body.Data.Outcomes[models.TaskOutcomeInterested])
	require.Equal(t, int64(1), body.Data.Outcomes[models.TaskOutcomeNoAnswer])
	require.Equal(t, int64(0), body.Data.Outcomes[models.TaskOutcomeWrongContact])
	require.Equal(t, int64(2), body.Data.OpenDeals)
	require.InDelta(t, 1300, body.Data.PipelineValue, 0.001)
	require.Equal(t, int64(1), body.Data.WonDeals)
	require.InDelta(t, 5000, body.Data.WonValue, 0.001)
}

// TestLeadList_TagAndScoreBandFilters guards the campaign-audience filters on
// GET /leads: tag (case-insensitive) and score_band (one or a comma list).
func TestLeadList_TagAndScoreBandFilters(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	hot := seedLead(t, db, nil)
	warm := seedLead(t, db, nil)
	cold := seedLead(t, db, nil)
	require.NoError(t, db.Model(hot).UpdateColumns(map[string]interface{}{"score_band": "hot", "tags": pq.StringArray{"Manufacturing"}}).Error)
	require.NoError(t, db.Model(warm).UpdateColumns(map[string]interface{}{"score_band": "warm", "tags": pq.StringArray{"retail"}}).Error)
	require.NoError(t, db.Model(cold).UpdateColumn("score_band", "cold").Error)

	ids := func(query string) []uint {
		req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads?"+query, nil, admin.ID, admin.Role)
		var out struct {
			Data []models.Lead `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, doJSON(t, app, req, &out).StatusCode)
		got := make([]uint, 0, len(out.Data))
		for _, l := range out.Data {
			got = append(got, l.ID)
		}
		return got
	}

	require.ElementsMatch(t, []uint{hot.ID}, ids("tag=manufacturing"))
	require.ElementsMatch(t, []uint{hot.ID}, ids("score_band=hot"))
	require.ElementsMatch(t, []uint{hot.ID, warm.ID}, ids("score_band=hot,warm"))
	require.Empty(t, ids("score_band=hot&tag=retail"))
}

// TestCampaignProgress_DealFieldsNeedDealAccess guards that the deal counts
// and values on GET /campaigns/:id/progress are only returned to callers who
// could read the deals themselves: Production (no /deals access) and an Open
// API key without deals:read still get task progress, but no deal fields.
func TestCampaignProgress_DealFieldsNeedDealAccess(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	prod := testutil.CreateUser(t, db, models.RoleProduction)
	company := seedCompany(t, db)
	contact := seedContact(t, db, company.ID)
	campaign := createCampaign(t, app, admin)
	seedCampaignTask(t, db, campaign.ID, models.RelatedTypeCompany, company.ID)
	require.NoError(t, db.Create(&models.Deal{CompanyID: company.ID, ContactID: contact.ID, Title: "Won", Value: 5000, Stage: models.DealStageLead, Status: models.DealStatusWon}).Error)

	dealKeys := []string{"open_deals", "pipeline_value", "won_deals", "won_value"}
	check := func(req *http.Request, wantDeals bool) {
		t.Helper()
		var body struct {
			Data map[string]interface{} `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, doJSON(t, app, req, &body).StatusCode)
		require.Contains(t, body.Data, "total")
		for _, k := range dealKeys {
			if wantDeals {
				require.Contains(t, body.Data, k)
			} else {
				require.NotContains(t, body.Data, k)
			}
		}
	}

	path := "/api/v1/campaigns/" + itoa(campaign.ID) + "/progress"
	check(testutil.AuthRequest(t, http.MethodGet, path, nil, admin.ID, admin.Role), true)
	check(testutil.AuthRequest(t, http.MethodGet, path, nil, prod.ID, prod.Role), false)

	openPath := "/api/v1/open/campaigns/" + itoa(campaign.ID) + "/progress"
	noDeals := createScopedKey(t, app, admin.ID, admin.ID, "", models.ScopeCampaignsRead)
	check(openRequest(t, http.MethodGet, openPath, nil, noDeals), false)
	withDeals := createScopedKey(t, app, admin.ID, admin.ID, "", models.ScopeCampaignsRead, models.ScopeDealsRead)
	check(openRequest(t, http.MethodGet, openPath, nil, withDeals), true)
}
