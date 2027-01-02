package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// scopingCall sends body as user and decodes the response's data.
func scopingCall[T any](t *testing.T, app *fiber.App, method, path string, body interface{}, user *models.User) (T, int) {
	t.Helper()
	var out struct {
		Data T `json:"data"`
	}
	req := testutil.AuthRequest(t, method, "/api/v1"+path, body, user.ID, user.Role)
	resp, err := app.Test(req, -1)
	require.NoError(t, err)
	if resp.StatusCode < 300 && resp.StatusCode != http.StatusNoContent {
		testutil.DecodeJSON(t, resp, &out)
	}
	return out.Data, resp.StatusCode
}

func seedBriefLead(t *testing.T, db *gorm.DB, owner *uint) *models.Lead {
	t.Helper()
	lead := &models.Lead{Name: "Somchai", Source: "Website", Status: "New", AssignedTo: owner}
	require.NoError(t, db.Create(lead).Error)
	return lead
}

type m = map[string]interface{}

// A brief written on the Lead is the Deal's brief too, and an edit from
// either side is the same row.
func TestProjectBrief_FollowsTheLeadIntoTheDeal(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := seedBriefLead(t, db, &rep.ID)
	leadPath := "/leads/" + itoa(lead.ID) + "/brief"

	none, status := scopingCall[*models.ProjectBrief](t, app, http.MethodGet, leadPath, nil, rep)
	require.Equal(t, http.StatusOK, status)
	assert.Nil(t, none)

	saved, status := scopingCall[models.ProjectBrief](t, app, http.MethodPut, leadPath, m{
		"problem": " Orders by phone ", "work_types": []string{"mobile_app", "web_app", "web_app"}, "deadline": "2027-06-30",
	}, rep)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "Orders by phone", saved.Problem)
	assert.Equal(t, pq.StringArray{"web_app", "mobile_app"}, saved.WorkTypes)

	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(deal).Update("lead_id", lead.ID).Error)
	require.NoError(t, db.Model(lead).Update("converted_deal_id", deal.ID).Error)
	dealPath := "/deals/" + itoa(deal.ID) + "/brief"

	fromDeal, _ := scopingCall[models.ProjectBrief](t, app, http.MethodGet, dealPath, nil, rep)
	assert.Equal(t, saved.ID, fromDeal.ID)
	edited, status := scopingCall[models.ProjectBrief](t, app, http.MethodPut, dealPath, m{"budget": "500k"}, rep)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, saved.ID, edited.ID)
	assert.Equal(t, "Orders by phone", edited.Problem, "keys not sent are kept")
	fromLead, _ := scopingCall[models.ProjectBrief](t, app, http.MethodGet, leadPath, nil, rep)
	assert.Equal(t, "500k", fromLead.Budget)

	// A second Deal from the same Lead writes its own.
	other := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(other).Update("lead_id", lead.ID).Error)
	second, status := scopingCall[models.ProjectBrief](t, app, http.MethodPut, "/deals/"+itoa(other.ID)+"/brief", m{"problem": "Phase 2"}, rep)
	require.Equal(t, http.StatusOK, status)
	assert.NotEqual(t, saved.ID, second.ID)
}

func TestProjectBrief_RulesAndAccess(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	operation := testutil.CreateUser(t, db, models.RoleOperation)
	lead := seedBriefLead(t, db, &rep.ID)
	path := "/leads/" + itoa(lead.ID) + "/brief"

	_, status := scopingCall[models.ProjectBrief](t, app, http.MethodPut, path, m{"work_types": []string{"rocket"}}, rep)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	_, status = scopingCall[models.ProjectBrief](t, app, http.MethodPut, path, m{"problem": "x"}, other)
	assert.Equal(t, http.StatusForbidden, status)
	_, status = scopingCall[models.ProjectBrief](t, app, http.MethodGet, path, nil, operation)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestProjectBrief_LeadMergeKeepsAnswers(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	target, a, b := seedBriefLead(t, db, nil), seedBriefLead(t, db, nil), seedBriefLead(t, db, nil)
	require.NoError(t, db.Create(&models.ProjectBrief{LeadID: &a.ID, Problem: "From A"}).Error)
	require.NoError(t, db.Create(&models.ProjectBrief{LeadID: &b.ID, Problem: "From B", Budget: "1M", WorkTypes: pq.StringArray{"website"}}).Error)

	_, status := scopingCall[m](t, app, http.MethodPost, "/leads/"+itoa(target.ID)+"/merge", m{"source_ids": []uint{a.ID, b.ID}}, admin)
	require.Equal(t, http.StatusOK, status)
	got, _ := scopingCall[models.ProjectBrief](t, app, http.MethodGet, "/leads/"+itoa(target.ID)+"/brief", nil, admin)
	assert.Equal(t, "From A", got.Problem)
	assert.Equal(t, "1M", got.Budget)
	assert.Equal(t, pq.StringArray{"website"}, got.WorkTypes)
}

// An estimate keeps the rates it was made with, and only managers see what a
// day costs.
func TestEstimate_RateSnapshotAndCostVisibility(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	path := "/deals/" + itoa(deal.ID) + "/estimate"

	_, status := scopingCall[models.EstimateRole](t, app, http.MethodPost, "/estimate-roles", m{"name": "Dev", "day_rate": 1}, rep)
	assert.Equal(t, http.StatusForbidden, status)
	role, status := scopingCall[models.EstimateRole](t, app, http.MethodPost, "/estimate-roles", m{"name": "Developer", "day_rate": 8000, "day_cost": 4000}, admin)
	require.Equal(t, http.StatusCreated, status)
	assert.True(t, role.IsActive)
	_, status = scopingCall[models.EstimateRole](t, app, http.MethodPost, "/estimate-roles", m{"name": "developer", "day_rate": 1}, admin)
	assert.Equal(t, http.StatusConflict, status)

	card, _ := scopingCall[[]models.EstimateRole](t, app, http.MethodGet, "/estimate-roles", nil, rep)
	require.Len(t, card, 1)
	assert.Nil(t, card[0].DayCost)

	body := m{"buffer_percent": 10, "modules": []m{{"name": "Login", "efforts": []m{{"role_id": role.ID, "days": 2.5}}}}}
	saved, status := scopingCall[models.Estimate](t, app, http.MethodPut, path, body, rep)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, saved.Rates, 1)
	assert.Nil(t, saved.Rates[0].DayCost, "a rep never sees the cost")

	_, status = scopingCall[models.EstimateRole](t, app, http.MethodPatch, "/estimate-roles/"+itoa(role.ID), m{"day_rate": 9000}, admin)
	require.Equal(t, http.StatusOK, status)
	// A rep's save doesn't wipe the stored cost or move the rate.
	_, status = scopingCall[models.Estimate](t, app, http.MethodPut, path, body, rep)
	require.Equal(t, http.StatusOK, status)
	seen, _ := scopingCall[models.Estimate](t, app, http.MethodGet, path, nil, admin)
	assert.InDelta(t, 8000, seen.Rates[0].DayRate, 0.001)
	require.NotNil(t, seen.Rates[0].DayCost)
	assert.InDelta(t, 4000, *seen.Rates[0].DayCost, 0.001)

	body["refresh_rates"] = true
	refreshed, _ := scopingCall[models.Estimate](t, app, http.MethodPut, path, body, rep)
	assert.InDelta(t, 9000, refreshed.Rates[0].DayRate, 0.001)

	for name, bad := range map[string]m{
		"unknown role": {"modules": []m{{"name": "A", "efforts": []m{{"role_id": 9999, "days": 1}}}}},
		"zero days":    {"modules": []m{{"name": "A", "efforts": []m{{"role_id": role.ID, "days": 0}}}}},
		"no name":      {"modules": []m{{"name": " "}}},
		"buffer":       {"buffer_percent": 101},
	} {
		_, status = scopingCall[models.Estimate](t, app, http.MethodPut, path, bad, rep)
		assert.Equal(t, http.StatusUnprocessableEntity, status, name)
	}
}

func outstandingOf(t *testing.T, app *fiber.App, dealID uint, user *models.User) (receivable, change float64) {
	t.Helper()
	rows, status := scopingCall[[]struct {
		DealID              uint    `json:"deal_id"`
		ReceivableAmount    float64 `json:"receivable_amount"`
		ChangeRequestAmount float64 `json:"change_request_amount"`
	}](t, app, http.MethodGet, "/reports/outstanding-balance", nil, user)
	require.Equal(t, http.StatusOK, status)
	for _, r := range rows {
		if r.DealID == dealID {
			return r.ReceivableAmount, r.ChangeRequestAmount
		}
	}
	t.Fatalf("deal %d is not in the outstanding balance report", dealID)
	return 0, 0
}

// Draft to approved adds an installment and raises what the Deal owes;
// cancelling takes both back.
func TestChangeRequest_ApproveAndCancel(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	listPath := "/deals/" + itoa(deal.ID) + "/change-requests"

	_, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, listPath, m{"title": "Export", "amount": 100}, rep)
	assert.Equal(t, http.StatusUnprocessableEntity, status, "the deal isn't Won")
	require.NoError(t, db.Model(deal).Updates(m{"status": "won", "stage": "Won"}).Error)

	cr, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, listPath, m{"title": "Export", "amount": 100}, rep)
	require.Equal(t, http.StatusCreated, status)
	assert.Equal(t, 1, cr.Number)
	assert.InDelta(t, 107, cr.TotalAmount, 0.001)
	path := "/change-requests/" + itoa(cr.ID)

	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPatch, path, m{"status": "approved"}, rep)
	assert.Equal(t, http.StatusUnprocessableEntity, status, "approved only through its endpoint")
	sent, status := scopingCall[models.ChangeRequest](t, app, http.MethodPatch, path, m{"status": "sent", "amount": 200}, rep)
	require.Equal(t, http.StatusOK, status)
	assert.InDelta(t, 214, sent.TotalAmount, 0.001)
	receivable, _ := outstandingOf(t, app, deal.ID, admin)
	assert.InDelta(t, 1000, receivable, 0.001, "nothing is owed before approval")

	for name, bad := range map[string]m{
		"no name":   {"due_date": "2027-03-01"},
		"no due":    {"approved_by_name": "Khun Ploy"},
		"in future": {"approved_by_name": "Khun Ploy", "due_date": "2027-03-01", "approved_on": time.Now().AddDate(0, 0, 3).Format("2006-01-02")},
	} {
		_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/approve", bad, rep)
		assert.Equal(t, http.StatusUnprocessableEntity, status, name)
	}
	approval := m{"approved_by_name": "Khun Ploy", "due_date": "2027-03-01"}
	approved, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/approve", approval, rep)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, approved.InstallmentID)
	var installment models.PaymentInstallment
	require.NoError(t, db.First(&installment, *approved.InstallmentID).Error)
	assert.InDelta(t, 214, installment.Amount, 0.001)
	assert.Equal(t, "2027-03-01", installment.DueDate.Local().Format("2006-01-02"))
	receivable, change := outstandingOf(t, app, deal.ID, admin)
	assert.InDelta(t, 1214, receivable, 0.001)
	assert.InDelta(t, 214, change, 0.001)

	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/approve", approval, rep)
	assert.Equal(t, http.StatusConflict, status, "approving twice")
	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPatch, path, m{"amount": 1}, rep)
	assert.Equal(t, http.StatusConflict, status, "an approved one is locked")
	_, status = scopingCall[m](t, app, http.MethodDelete, path, nil, rep)
	assert.Equal(t, http.StatusConflict, status)

	// The receivable includes it, so paying it all isn't an overpayment.
	pay := func(amount float64) int {
		_, s := scopingCall[models.Payment](t, app, http.MethodPost, "/deals/"+itoa(deal.ID)+"/payments", m{"amount": amount, "method": "transfer"}, rep)
		return s
	}
	require.Equal(t, http.StatusCreated, pay(1100))
	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/cancel", m{"reason": "x"}, rep)
	assert.Equal(t, http.StatusForbidden, status, "managers only")
	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/cancel", m{"reason": "x"}, admin)
	assert.Equal(t, http.StatusConflict, status, "part of it is paid")
	assert.Equal(t, http.StatusCreated, pay(114))
	assert.Equal(t, http.StatusUnprocessableEntity, pay(1))

	require.NoError(t, db.Unscoped().Where("deal_id = ?", deal.ID).Delete(&models.Payment{}).Error)
	_, status = scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/cancel", m{}, admin)
	assert.Equal(t, http.StatusUnprocessableEntity, status, "a reason is required")
	cancelled, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, path+"/cancel", m{"reason": "Customer changed their mind"}, admin)
	require.Equal(t, http.StatusOK, status)
	assert.Nil(t, cancelled.InstallmentID)
	assert.Equal(t, models.ChangeRequestCancelled, cancelled.Status)
	assert.ErrorIs(t, db.First(&models.PaymentInstallment{}, installment.ID).Error, gorm.ErrRecordNotFound)
	receivable, _ = outstandingOf(t, app, deal.ID, admin)
	assert.InDelta(t, 1000, receivable, 0.001)
}

// A free change is approved without a due date or an installment, and an
// approved one protects the Won Deal by itself.
func TestChangeRequest_FreeAndProtection(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(deal).Updates(m{"status": "won", "stage": "Won"}).Error)
	path := "/deals/" + itoa(deal.ID) + "/change-requests"

	_, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, path, m{"title": "Logo", "amount": 0}, other)
	assert.Equal(t, http.StatusForbidden, status)
	cr, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, path, m{"title": "Logo", "amount": 0}, rep)
	require.Equal(t, http.StatusCreated, status)
	done, status := scopingCall[models.ChangeRequest](t, app, http.MethodPost, "/change-requests/"+itoa(cr.ID)+"/approve", m{"approved_by_name": "Ploy"}, rep)
	require.Equal(t, http.StatusOK, status)
	assert.Nil(t, done.InstallmentID)
	_, status = scopingCall[m](t, app, http.MethodDelete, "/deals/"+itoa(deal.ID), nil, rep)
	assert.Equal(t, http.StatusConflict, status)
}

func TestCaseStudies_ManageAndMatch(t *testing.T) {
	app, db := testutil.App(t)
	marketer := testutil.CreateUser(t, db, models.RoleMarketing)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(&models.Company{}).Where("id = ?", deal.CompanyID).Update("industry", "Retail").Error)
	require.NoError(t, db.Create(&models.ProjectBrief{DealID: &deal.ID, WorkTypes: pq.StringArray{"mobile_app", "integration"}}).Error)

	_, status := scopingCall[models.CaseStudy](t, app, http.MethodPost, "/case-studies", m{"title": "x"}, rep)
	assert.Equal(t, http.StatusForbidden, status)
	_, status = scopingCall[models.CaseStudy](t, app, http.MethodPost, "/case-studies", m{"title": "x", "url": "javascript:alert(1)"}, marketer)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	add := func(body m) models.CaseStudy {
		cs, s := scopingCall[models.CaseStudy](t, app, http.MethodPost, "/case-studies", body, marketer)
		require.Equal(t, http.StatusCreated, s)
		return cs
	}
	one := add(m{"title": "One kind of work", "work_types": []string{"mobile_app"}})
	industry := add(m{"title": "Same industry", "industry": "retail"})
	best := add(m{"title": "Both", "industry": "Retail", "work_types": []string{"mobile_app", "website"}})
	add(m{"title": "Nothing in common", "work_types": []string{"website"}})
	add(m{"title": "Hidden", "industry": "Retail", "is_active": false})

	path := "/deals/" + itoa(deal.ID) + "/case-studies"
	assert.Equal(t, []uint{best.ID, industry.ID, one.ID}, listIDs(t, app, "/api/v1"+path, rep.ID, rep.Role))
	_, status = scopingCall[m](t, app, http.MethodDelete, "/case-studies/"+itoa(best.ID), nil, marketer)
	require.Equal(t, http.StatusNoContent, status)
	assert.Equal(t, []uint{industry.ID, one.ID}, listIDs(t, app, "/api/v1"+path, rep.ID, rep.Role))
}
