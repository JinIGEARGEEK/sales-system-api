package apitests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// PATCH /leads|prospects|deals|companies|contacts|tasks/:id change only the
// keys the body sends (handlers/patch.go): absent keeps, null clears, and
// everything else (permissions, 422s, audits, side effects) is the PUT's.

func patchReq(t *testing.T, app *fiber.App, path string, body interface{}, user *models.User, out interface{}) *http.Response {
	t.Helper()
	return doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, path, body, user.ID, user.Role), out)
}

func countAudits(t *testing.T, db *gorm.DB, entityType string, id uint, action string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(&models.AuditLogEntry{}).
		Where("entity_type = ? AND entity_id = ? AND action = ?", entityType, id, action).Count(&n).Error)
	return n
}

func TestPatchLead(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	bu, item, line := models.BusinessUnitProject, "Website", "line.lee"
	entered := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	lead := &models.Lead{
		Name: "Jordan Lee", CompanyID: &company.ID, Email: "jordan@example.com", Phone: "0812345678",
		LineID: &line, Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted, Notes: "first call",
		AssignedTo: &rep.ID, BusinessUnit: &bu, BusinessUnitItem: &item, JobTitle: "CTO", IsDecisionMaker: true,
		Location: "Bangkok", SalesReady: true, StageEnteredAt: &entered,
	}
	lead.UTMSource = "google"
	require.NoError(t, db.Create(lead).Error)
	path := "/api/v1/leads/" + itoa(lead.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"notes": "second call"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Lead
	require.NoError(t, db.First(&got, lead.ID).Error)
	assert.Equal(t, "second call", got.Notes)
	assert.Equal(t, "Jordan Lee", got.Name)
	assert.Equal(t, company.ID, *got.CompanyID)
	assert.Equal(t, "jordan@example.com", got.Email)
	assert.Equal(t, "0812345678", got.Phone)
	assert.Equal(t, "line.lee", *got.LineID)
	assert.Equal(t, models.LeadSourceWebsite, got.Source)
	assert.Equal(t, models.LeadStatusContacted, got.Status)
	assert.Equal(t, rep.ID, *got.AssignedTo)
	assert.Equal(t, bu, *got.BusinessUnit)
	assert.Equal(t, "Website", *got.BusinessUnitItem)
	assert.Equal(t, "CTO", got.JobTitle)
	assert.True(t, got.IsDecisionMaker)
	assert.Equal(t, "Bangkok", got.Location)
	assert.True(t, got.SalesReady, "the manual Sales Ready mark survives")
	assert.Equal(t, "google", got.UTMSource)
	assert.True(t, entered.Equal(*got.StageEnteredAt), "no status change, no stamp")
	assert.Zero(t, countAudits(t, db, "lead", lead.ID, "reassigned"))

	// null clears a nullable field.
	resp = patchReq(t, app, path, map[string]interface{}{"line_id": nil, "business_unit": nil}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, lead.ID).Error)
	assert.Nil(t, got.LineID)
	assert.Nil(t, got.BusinessUnit)
	assert.Equal(t, "second call", got.Notes)

	// A status change stamps stage_entered_at, as on PUT.
	resp = patchReq(t, app, path, map[string]interface{}{"status": "Qualified"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, lead.ID).Error)
	assert.Equal(t, models.LeadStatusQualified, got.Status)
	require.NotNil(t, got.StageEnteredAt)
	assert.True(t, got.StageEnteredAt.After(entered))
	require.NotNil(t, got.PreviousStage)
	assert.Equal(t, "Contacted", *got.PreviousStage)

	// 422 with error.fields, nothing saved.
	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"status": "Bogus", "notes": "x"}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "status"))
	require.NoError(t, db.First(&got, lead.ID).Error)
	assert.Equal(t, "second call", got.Notes)

	// Someone else's lead: 403.
	resp = patchReq(t, app, path, map[string]interface{}{"notes": "hijack"}, other, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// Owner change is audited.
	resp = patchReq(t, app, path, map[string]interface{}{"assigned_to": other.ID}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int64(1), countAudits(t, db, "lead", lead.ID, "reassigned"))

	// Not a JSON object: 400. Unknown id: 404.
	req := testutil.AuthRequest(t, http.MethodPatch, path, nil, other.ID, other.Role)
	req.Body = http.NoBody
	assert.Equal(t, http.StatusBadRequest, doJSON(t, app, req, nil).StatusCode)
	assert.Equal(t, http.StatusBadRequest, patchReq(t, app, path, []int{1}, other, nil).StatusCode)
	assert.Equal(t, http.StatusNotFound, patchReq(t, app, "/api/v1/leads/999999", map[string]interface{}{"notes": "x"}, other, nil).StatusCode)
}

func TestPatchProspect(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	prospect := seedProspect(t, db, &company.ID)
	line := "riley"
	require.NoError(t, db.Model(prospect).Updates(map[string]interface{}{
		"email": "riley@example.com", "notes": "met at expo", "assigned_to": rep.ID, "line_id": line,
		"tags": "{vip}",
	}).Error)
	path := "/api/v1/prospects/" + itoa(prospect.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"phone": "0899999999"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Prospect
	require.NoError(t, db.First(&got, prospect.ID).Error)
	assert.Equal(t, "0899999999", got.Phone)
	assert.Equal(t, "Riley Chen", got.Name)
	assert.Equal(t, "riley@example.com", got.Email)
	assert.Equal(t, "met at expo", got.Notes)
	assert.Equal(t, company.ID, *got.CompanyID)
	assert.Equal(t, "riley", *got.LineID)
	assert.Equal(t, []string{"vip"}, []string(got.Tags))
	assert.Equal(t, models.ProspectStatusEngaging, got.Status)
	assert.Equal(t, models.ProspectSource("Social Media"), got.Source)

	resp = patchReq(t, app, path, map[string]interface{}{"company_id": nil}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, prospect.ID).Error)
	assert.Nil(t, got.CompanyID)

	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"source": "Carrier pigeon"}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "source"))

	assert.Equal(t, http.StatusForbidden, patchReq(t, app, path, map[string]interface{}{"notes": "x"}, other, nil).StatusCode)

	before := got.StageEnteredAt
	resp = patchReq(t, app, path, map[string]interface{}{"status": "Nurturing"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, prospect.ID).Error)
	assert.Equal(t, models.ProspectStatusNurturing, got.Status)
	require.NotNil(t, got.StageEnteredAt)
	assert.NotEqual(t, before, got.StageEnteredAt)
}

func TestPatchDeal(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "po", Type: "text", IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "seats", Type: "number", IsActive: true})
	deal := seedDeal(t, db, &rep.ID)
	closeDate, bu, prob := "2027-03-31", models.BusinessUnitProduct, 35
	require.NoError(t, db.Model(deal).Updates(map[string]interface{}{
		"expected_close_date": closeDate, "business_unit": bu, "probability": prob, "channel": "Website",
		"value": 120000, "custom_fields": models.CustomFieldValues{"po": "PO-1", "seats": 10},
		"utm_campaign": "spring",
	}).Error)
	path := "/api/v1/deals/" + itoa(deal.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"title": "Renamed"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := storedDeal(t, db, deal.ID)
	assert.Equal(t, "Renamed", got.Title)
	assert.InDelta(t, 120000, got.Value, 0.001)
	assert.Equal(t, models.DealStageLead, got.Stage)
	assert.Equal(t, models.DealStatusOpen, got.Status)
	assert.Equal(t, closeDate, *got.ExpectedCloseDate)
	assert.Equal(t, bu, *got.BusinessUnit)
	assert.Equal(t, 35, *got.Probability)
	assert.Equal(t, models.LeadSource("Website"), got.Channel)
	assert.Equal(t, rep.ID, *got.AssignedTo)
	assert.Equal(t, deal.CompanyID, got.CompanyID)
	assert.Equal(t, deal.ContactID, got.ContactID)
	assert.Equal(t, "PO-1", got.CustomFields["po"])
	assert.EqualValues(t, 10, got.CustomFields["seats"])
	assert.Equal(t, "spring", got.UTMCampaign)
	assert.Equal(t, deal.StageEnteredAt.UnixMicro(), got.StageEnteredAt.UnixMicro(), "no stage change, no stamp")
	assert.Zero(t, countAudits(t, db, "deal", deal.ID, "updated"), "value/company unchanged")

	// custom_fields merges by key; null clears a nullable field.
	resp = patchReq(t, app, path, map[string]interface{}{
		"custom_fields": map[string]interface{}{"po": nil}, "expected_close_date": nil,
	}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got = storedDeal(t, db, deal.ID)
	assert.Nil(t, got.ExpectedCloseDate)
	_, hasPO := got.CustomFields["po"]
	assert.False(t, hasPO)
	assert.EqualValues(t, 10, got.CustomFields["seats"])
	assert.Equal(t, "Renamed", got.Title)

	// A stage change stamps stage_entered_at and writes stage_changed.
	resp = patchReq(t, app, path, map[string]interface{}{"stage": "Qualified"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got = storedDeal(t, db, deal.ID)
	assert.Equal(t, models.DealStageQualified, got.Stage)
	require.NotNil(t, got.StageEnteredAt)
	require.NotNil(t, got.PreviousStage)
	assert.Equal(t, "Lead", *got.PreviousStage)
	assert.True(t, got.StageEnteredAt.After(*deal.StageEnteredAt))
	assert.Equal(t, int64(1), countAudits(t, db, "deal", deal.ID, "stage_changed"))

	// Validation: a Lost stage needs a lost_reason (the stored one is none).
	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"stage": "Lost"}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "lost_reason"))
	resp = patchReq(t, app, path, map[string]interface{}{"title": nil}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, "null on a required field is the PUT's 422")
	assert.True(t, errField(e, "title"))

	// Someone else's deal: 403. Owner change: audited.
	assert.Equal(t, http.StatusForbidden, patchReq(t, app, path, map[string]interface{}{"title": "x"}, other, nil).StatusCode)
	resp = patchReq(t, app, path, map[string]interface{}{"assigned_to": other.ID}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int64(1), countAudits(t, db, "deal", deal.ID, "reassigned"))
	assert.Equal(t, "Renamed", storedDeal(t, db, deal.ID).Title)
}

// The value of a Deal synced from an Accepted quote can't be PATCHed (422,
// as PUT), but other fields can, and the link survives.
func TestPatchDeal_ValueSyncedFromQuote(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)
	q := seedLifecycleQuote(t, db, deal.ID, models.QuoteStatusSent, "QT-PATCH")
	q.Items = models.JSONItems{{Description: "Build", Qty: 1, Price: 2500}}
	require.NoError(t, db.Save(q).Error)
	resp, _ := putQuote(t, app, admin, q.ID, map[string]interface{}{"status": "accepted"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	path := "/api/v1/deals/" + itoa(deal.ID)

	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"value": 9999}, admin, &e)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"synced_from_quote"}, e.Error.Fields["value"])

	resp = patchReq(t, app, path, map[string]interface{}{"title": "Renamed"}, admin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := storedDeal(t, db, deal.ID)
	assert.Equal(t, "Renamed", got.Title)
	assert.InDelta(t, 2500, got.Value, 0.001)
	require.NotNil(t, got.ValueQuoteID)
}

// Leaving Won with money attached goes through the same guard as PUT.
func TestPatchDeal_WonGuard(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	deal := seedWonDealWithPayment(t, db, &rep.ID)
	path := "/api/v1/deals/" + itoa(deal.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"title": "Still won"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, "editing a Won Deal that stays Won")
	assert.Equal(t, models.DealStatusWon, storedDeal(t, db, deal.ID).Status)

	var body errBody
	resp = patchReq(t, app, path, map[string]interface{}{"stage": "Negotiation"}, rep, &body)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "WON_DEAL_PROTECTED", body.Error.Code)

	resp = patchReq(t, app, path, map[string]interface{}{"stage": "Negotiation"}, manager, &body)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "REASON_REQUIRED", body.Error.Code)

	resp = patchReq(t, app, withReason(path, "scope change"), map[string]interface{}{"stage": "Negotiation"}, manager, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := storedDeal(t, db, deal.ID)
	assert.Equal(t, models.DealStatusOpen, got.Status)
	assert.Equal(t, "Still won", got.Title)
	require.NotNil(t, lastAudit(t, db, "deal", deal.ID, "won_reversed"))
}

func TestPatchCompany(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "company", Key: "region", Type: "text", IsActive: true})
	legal, tax, branch, postal, province := "Acme Co., Ltd.", "0105551234567", "00000", "10110", "Bangkok"
	company := &models.Company{
		Name: "Acme", Industry: "Software", Website: "https://acme.example", Notes: "key account",
		Status: models.StatusActive, LegalName: &legal, TaxID: &tax, BranchCode: &branch, PostalCode: &postal,
		Province: &province, Tags: []string{"enterprise"}, CustomFields: models.CustomFieldValues{"region": "North"},
	}
	require.NoError(t, db.Create(company).Error)
	path := "/api/v1/companies/" + itoa(company.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"notes": "renewal due"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Company
	require.NoError(t, db.First(&got, company.ID).Error)
	assert.Equal(t, "renewal due", got.Notes)
	assert.Equal(t, "Acme", got.Name)
	assert.Equal(t, "Software", got.Industry)
	assert.Equal(t, "https://acme.example", got.Website)
	assert.Equal(t, models.StatusActive, got.Status)
	assert.Equal(t, legal, *got.LegalName)
	assert.Equal(t, tax, *got.TaxID)
	assert.Equal(t, branch, *got.BranchCode)
	assert.Equal(t, postal, *got.PostalCode)
	assert.Equal(t, province, *got.Province)
	assert.Equal(t, []string{"enterprise"}, []string(got.Tags))
	assert.Equal(t, "North", got.CustomFields["region"])

	resp = patchReq(t, app, path, map[string]interface{}{"legal_name": nil, "postal_code": nil}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, company.ID).Error)
	assert.Nil(t, got.LegalName)
	assert.Nil(t, got.PostalCode)
	assert.Equal(t, branch, *got.BranchCode)

	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"branch_code": "12"}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "branch_code"))

	other := &models.Company{Name: "Other", Website: "https://other.example", Domain: "other.example", Status: models.StatusActive}
	require.NoError(t, db.Create(other).Error)
	resp = patchReq(t, app, path, map[string]interface{}{"website": "other.example"}, rep, nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "duplicate domain, as PUT")

	operation := testutil.CreateUser(t, db, models.RoleOperation)
	assert.Equal(t, http.StatusForbidden, patchReq(t, app, path, map[string]interface{}{"notes": "x"}, operation, nil).StatusCode)
}

func TestPatchContact(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	line := "jane.doe"
	contact := &models.Contact{
		CompanyID: company.ID, Name: "Jane Doe", Email: "jane@example.com", Phone: "0811111111", LineID: &line,
		Tags: []string{"champion"}, Status: models.StatusActive, IsPrimary: true,
	}
	require.NoError(t, db.Create(contact).Error)
	path := "/api/v1/contacts/" + itoa(contact.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"phone": "0822222222"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Contact
	require.NoError(t, db.First(&got, contact.ID).Error)
	assert.Equal(t, "0822222222", got.Phone)
	assert.Equal(t, "Jane Doe", got.Name)
	assert.Equal(t, "jane@example.com", got.Email)
	assert.Equal(t, "jane.doe", *got.LineID)
	assert.Equal(t, []string{"champion"}, []string(got.Tags))
	assert.True(t, got.IsPrimary)
	assert.Equal(t, company.ID, got.CompanyID)

	resp = patchReq(t, app, path, map[string]interface{}{"line_id": nil}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, contact.ID).Error)
	assert.Nil(t, got.LineID)

	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"name": ""}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "name"))
}

func TestPatchTask(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	task := seedTask(t, db, &rep.ID)
	stamped := time.Now()
	require.NoError(t, db.Model(task).Updates(map[string]interface{}{
		"description": "bring the contract", "priority": models.TaskPriorityHigh, "notified_at": stamped,
	}).Error)
	require.NoError(t, db.First(task, task.ID).Error)
	path := "/api/v1/tasks/" + itoa(task.ID)

	resp := patchReq(t, app, path, map[string]interface{}{"title": "Call back"}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Task
	require.NoError(t, db.First(&got, task.ID).Error)
	assert.Equal(t, "Call back", got.Title)
	assert.Equal(t, "bring the contract", got.Description)
	assert.Equal(t, models.TaskPriorityHigh, got.Priority)
	assert.True(t, task.DueDate.Equal(got.DueDate))
	assert.Equal(t, rep.ID, *got.AssignedTo)
	assert.NotNil(t, got.NotifiedAt, "same due date keeps the reminder stamp")

	resp = patchReq(t, app, path, map[string]interface{}{"due_date": task.DueDate.Add(24 * time.Hour).Format(time.RFC3339)}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got = models.Task{}
	require.NoError(t, db.First(&got, task.ID).Error)
	assert.Nil(t, got.NotifiedAt, "a new due date re-arms the reminder")
	assert.Equal(t, "Call back", got.Title)

	var e sessionErrBody
	resp = patchReq(t, app, path, map[string]interface{}{"priority": "urgent"}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.True(t, errField(e, "priority"))
	resp = patchReq(t, app, path, map[string]interface{}{"title": ""}, rep, &e)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

	assert.Equal(t, http.StatusForbidden, patchReq(t, app, path, map[string]interface{}{"title": "x"}, other, nil).StatusCode)

	resp = patchReq(t, app, path, map[string]interface{}{"assigned_to": other.ID}, rep, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int64(1), countAudits(t, db, "task", task.ID, "reassigned"))

	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	resp = patchReq(t, app, path, map[string]interface{}{"assigned_to": nil}, admin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, db.First(&got, task.ID).Error)
	assert.Nil(t, got.AssignedTo, "null unassigns")
	assert.Equal(t, "Call back", got.Title)
}

// PUT still replaces: an omitted Lead notes is cleared (unchanged contract).
func TestPutLead_StillFullReplace(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	lead := seedLead(t, db, nil)
	require.NoError(t, db.Model(lead).Update("notes", "keep me?").Error)
	req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/leads/"+itoa(lead.ID), map[string]interface{}{
		"name": lead.Name, "source": lead.Source, "status": lead.Status,
	}, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
	var got models.Lead
	require.NoError(t, db.First(&got, lead.ID).Error)
	assert.Empty(t, strings.TrimSpace(got.Notes))
}
