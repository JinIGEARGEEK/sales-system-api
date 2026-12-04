package apitests

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// TestConsent_StaffRecordsAndAudits guards the staff consent routes the
// detail pages use: any sales-pipeline user can record it (no ownership
// rule), an opt-out stamps unsubscribed_at, and each change is audit-logged.
func TestConsent_StaffRecordsAndAudits(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := seedLead(t, db, nil)
	require.NoError(t, db.Model(lead).UpdateColumn("assigned_to", other.ID).Error)

	var out struct {
		Data models.Lead `json:"data"`
	}
	req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/leads/"+itoa(lead.ID)+"/consent", map[string]interface{}{
		"marketing_consent": false, "source": "crm",
	}, rep.ID, rep.Role)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, req, &out).StatusCode)
	require.NotNil(t, out.Data.MarketingConsent)
	require.False(t, *out.Data.MarketingConsent)
	require.NotNil(t, out.Data.UnsubscribedAt)

	var audit models.AuditLogEntry
	require.NoError(t, db.Where("entity_type = ? AND entity_id = ? AND action = ?", "lead", lead.ID, "consent_updated").First(&audit).Error)
	require.Equal(t, rep.ID, audit.ActorID)

	missing := testutil.AuthRequest(t, http.MethodPut, "/api/v1/contacts/"+itoa(seedContact(t, db, seedCompany(t, db).ID).ID)+"/consent", map[string]interface{}{}, rep.ID, rep.Role)
	require.Equal(t, fiber.StatusUnprocessableEntity, doJSON(t, app, missing, nil).StatusCode)
}

// TestConsentFilter_NotDeclined guards ?marketing_consent=not_declined —
// agreed and never-asked people, without the ones who opted out.
func TestConsentFilter_NotDeclined(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	agreed := seedContact(t, db, company.ID)
	declined := seedContact(t, db, company.ID)
	unknown := seedContact(t, db, company.ID)
	require.NoError(t, db.Model(agreed).UpdateColumn("marketing_consent", true).Error)
	require.NoError(t, db.Model(declined).UpdateColumn("marketing_consent", false).Error)

	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/contacts?marketing_consent=not_declined", nil, admin.ID, admin.Role)
	var out struct {
		Data []models.Contact `json:"data"`
	}
	require.Equal(t, fiber.StatusOK, doJSON(t, app, req, &out).StatusCode)
	ids := []uint{}
	for _, c := range out.Data {
		ids = append(ids, c.ID)
	}
	require.ElementsMatch(t, []uint{agreed.ID, unknown.ID}, ids)
}

// TestCampaignTasks_SkipOptedOut guards POST /campaigns/:id/tasks leaving out
// Leads/Contacts who opted out of marketing (PDPA), and refusing a batch
// where everyone did.
func TestCampaignTasks_SkipOptedOut(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	agreed := seedContact(t, db, company.ID)
	declined := seedContact(t, db, company.ID)
	declinedLead := seedLead(t, db, nil)
	require.NoError(t, db.Model(declined).UpdateColumn("marketing_consent", false).Error)
	require.NoError(t, db.Model(declinedLead).UpdateColumn("marketing_consent", false).Error)
	campaign := createCampaign(t, app, admin)
	path := "/api/v1/campaigns/" + itoa(campaign.ID) + "/tasks"
	body := func(targets ...map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"targets": targets, "title": "Follow up", "priority": "medium"}
	}

	req := testutil.AuthRequest(t, http.MethodPost, path, body(
		map[string]interface{}{"related_type": "company", "related_id": company.ID},
		map[string]interface{}{"related_type": "contact", "related_id": agreed.ID},
		map[string]interface{}{"related_type": "contact", "related_id": declined.ID},
		map[string]interface{}{"related_type": "lead", "related_id": declinedLead.ID},
	), admin.ID, admin.Role)
	require.Equal(t, fiber.StatusNoContent, doJSON(t, app, req, nil).StatusCode)

	var tasks []models.Task
	require.NoError(t, db.Where("campaign_id = ?", campaign.ID).Find(&tasks).Error)
	got := map[string]bool{}
	for _, task := range tasks {
		got[string(task.RelatedType)+":"+itoa(task.RelatedID)] = true
	}
	require.Equal(t, map[string]bool{"company:" + itoa(company.ID): true, "contact:" + itoa(agreed.ID): true}, got)

	allOut := testutil.AuthRequest(t, http.MethodPost, path, body(
		map[string]interface{}{"related_type": "contact", "related_id": declined.ID},
	), admin.ID, admin.Role)
	require.Equal(t, fiber.StatusUnprocessableEntity, doJSON(t, app, allOut, nil).StatusCode)
}
