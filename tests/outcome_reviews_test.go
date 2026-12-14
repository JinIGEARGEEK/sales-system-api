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

// Deal Outcome Factors (handlers/outcomes.go): closure reviews of Deals and
// Leads, their atomic capture on the quick-move endpoints, and post-closure
// notes.

type outcomeErrBody struct {
	Error struct {
		Code   string              `json:"code"`
		Fields map[string][]string `json:"fields"`
	} `json:"error"`
}

func outcomeToday() string { return time.Now().Format("2006-01-02") }

// closeDeal sets a seeded Deal's stage/status straight in the DB.
func closeDeal(t *testing.T, db *gorm.DB, deal *models.Deal, status models.DealStatus, lostReason *models.LostReason) {
	t.Helper()
	deal.Status = status
	deal.LostReason = lostReason
	switch status {
	case models.DealStatusWon:
		deal.Stage = models.DealStageWon
	case models.DealStatusLost:
		deal.Stage = models.DealStageLost
	}
	require.NoError(t, db.Save(deal).Error)
}

// validLostReview is a complete lost review body.
func validLostReview() map[string]interface{} {
	return map[string]interface{}{
		"result":          "lost",
		"primary_reason":  "competitor_pricing",
		"other_reasons":   []string{"slow_response"},
		"decision_date":   outcomeToday(),
		"summary":         "  Customer chose X, 12% cheaper  ",
		"factors":         map[string]string{"pricing": "poor", "relationship": "good"},
		"competitor_name": "X Co",
	}
}

func withOutcome(base map[string]interface{}, extra map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}

func sendOutcome(t *testing.T, app *fiber.App, method, path string, body interface{}, user *models.User) (int, outcomeErrBody) {
	t.Helper()
	var out outcomeErrBody
	resp := doJSON(t, app, testutil.AuthRequest(t, method, path, body, user.ID, user.Role), &out)
	return resp.StatusCode, out
}

func TestOutcomeReview_Validation(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	closeDeal(t, db, deal, models.DealStatusLost, nil)
	path := "/api/v1/deals/" + itoa(deal.ID) + "/outcome-reviews"
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	cases := []struct {
		name  string
		body  map[string]interface{}
		field string
		code  string
	}{
		{"result required", withOutcome(validLostReview(), map[string]interface{}{"result": nil}), "result", "required"},
		{"result must match the deal", withOutcome(validLostReview(), map[string]interface{}{"result": "won"}), "result", "invalid"},
		{"result of the other entity", withOutcome(validLostReview(), map[string]interface{}{"result": "disqualified"}), "result", "invalid"},
		{"primary required", withOutcome(validLostReview(), map[string]interface{}{"primary_reason": ""}), "primary_reason", "required"},
		{"primary unknown", withOutcome(validLostReview(), map[string]interface{}{"primary_reason": "competitive_pricing"}), "primary_reason", "invalid"},
		{"other unknown", withOutcome(validLostReview(), map[string]interface{}{"other_reasons": []string{"nope"}}), "other_reasons", "invalid"},
		{"other repeats primary", withOutcome(validLostReview(), map[string]interface{}{"other_reasons": []string{"competitor_pricing"}}), "other_reasons", "invalid"},
		{"other duplicate", withOutcome(validLostReview(), map[string]interface{}{"other_reasons": []string{"other", "other"}}), "other_reasons", "invalid"},
		{"other more than 5", withOutcome(validLostReview(), map[string]interface{}{"other_reasons": []string{
			"price_too_high", "slow_response", "delivery_timeline", "budget_constraints", "internal_decision", "other"}}), "other_reasons", "too_long"},
		{"date required", withOutcome(validLostReview(), map[string]interface{}{"decision_date": nil}), "decision_date", "required"},
		{"date malformed", withOutcome(validLostReview(), map[string]interface{}{"decision_date": "2026-13-01"}), "decision_date", "invalid"},
		{"date in the future", withOutcome(validLostReview(), map[string]interface{}{"decision_date": tomorrow}), "decision_date", "invalid"},
		{"summary required", withOutcome(validLostReview(), map[string]interface{}{"summary": "   "}), "summary", "required"},
		{"summary too long", withOutcome(validLostReview(), map[string]interface{}{"summary": strings.Repeat("ก", 2001)}), "summary", "too_long"},
		{"competitor name required", withOutcome(validLostReview(), map[string]interface{}{"competitor_name": " "}), "competitor_name", "required"},
		{"competitor name too long", withOutcome(validLostReview(), map[string]interface{}{"competitor_name": strings.Repeat("x", 201)}), "competitor_name", "too_long"},
		{"factor unknown", withOutcome(validLostReview(), map[string]interface{}{"factors": map[string]string{"mood": "good"}}), "factors", "invalid"},
		{"rating unknown", withOutcome(validLostReview(), map[string]interface{}{"factors": map[string]string{"pricing": "awful"}}), "factors", "invalid"},
		{"criteria unknown", withOutcome(validLostReview(), map[string]interface{}{"decision_criteria": []string{"vibes"}}), "decision_criteria", "invalid"},
		{"decision maker too long", withOutcome(validLostReview(), map[string]interface{}{"decision_maker": strings.Repeat("x", 201)}), "decision_maker", "too_long"},
		{"feedback too long", withOutcome(validLostReview(), map[string]interface{}{"customer_feedback": strings.Repeat("x", 2001)}), "customer_feedback", "too_long"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := sendOutcome(t, app, http.MethodPost, path, tc.body, rep)
			require.Equal(t, http.StatusUnprocessableEntity, code)
			assert.Equal(t, []string{tc.code}, out.Error.Fields[tc.field], "fields: %v", out.Error.Fields)
		})
	}

	t.Run("several errors at once", func(t *testing.T) {
		code, out := sendOutcome(t, app, http.MethodPost, path, map[string]interface{}{"result": "lost"}, rep)
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, []string{"required"}, out.Error.Fields["primary_reason"])
		assert.Equal(t, []string{"required"}, out.Error.Fields["decision_date"])
		assert.Equal(t, []string{"required"}, out.Error.Fields["summary"])
	})

	var count int64
	db.Model(&models.OutcomeReview{}).Count(&count)
	assert.Zero(t, count, "nothing saved by a 422")

	t.Run("valid review is saved with server-set fields", func(t *testing.T) {
		var out struct {
			Data models.OutcomeReview `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path,
			withOutcome(validLostReview(), map[string]interface{}{"deal_value": 1, "reviewed_by": 999}), rep.ID, rep.Role), &out)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		r := out.Data
		assert.Equal(t, "deal", r.EntityType)
		assert.Equal(t, deal.ID, r.EntityID)
		assert.Equal(t, "lost", r.Result)
		assert.Equal(t, "Customer chose X, 12% cheaper", r.Summary)
		require.NotNil(t, r.DealValue)
		assert.Equal(t, 1000.0, *r.DealValue)
		assert.Equal(t, rep.ID, r.ReviewedBy)
		assert.Equal(t, rep.ID, r.UpdatedBy)
		assert.Equal(t, outcomeToday(), r.DecisionDate)
		assert.Equal(t, []string{"slow_response"}, []string(r.OtherReasons))
		assert.Equal(t, models.OutcomeFactors{"pricing": "poor", "relationship": "good"}, r.Factors)
		assert.Equal(t, []string{}, []string(r.DecisionCriteria))

		var got models.Deal
		require.NoError(t, db.First(&got, deal.ID).Error)
		require.NotNil(t, got.LostReason)
		assert.Equal(t, models.LostReasonCompetitor, *got.LostReason, "the newest review of a lost deal sets lost_reason")

		var audits int64
		db.Model(&models.AuditLogEntry{}).Where("entity_type = 'deal' AND entity_id = ? AND action = 'outcome_reviewed'", deal.ID).Count(&audits)
		assert.EqualValues(t, 1, audits)
	})

	t.Run("lists render empty lists as [] not null", func(t *testing.T) {
		resp, err := app.Test(testutil.AuthRequest(t, http.MethodGet, path, nil, rep.ID, rep.Role), -1)
		require.NoError(t, err)
		var raw struct {
			Data []map[string]interface{} `json:"data"`
		}
		testutil.DecodeJSON(t, resp, &raw)
		require.Len(t, raw.Data, 1)
		assert.Equal(t, []interface{}{}, raw.Data[0]["decision_criteria"])
		assert.Equal(t, "", raw.Data[0]["decision_maker"])
	})

	t.Run("an open deal can't be reviewed", func(t *testing.T) {
		open := seedDeal(t, db, &rep.ID)
		code, out := sendOutcome(t, app, http.MethodPost, "/api/v1/deals/"+itoa(open.ID)+"/outcome-reviews",
			withOutcome(validLostReview(), nil), rep)
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, []string{"invalid"}, out.Error.Fields["result"])
	})
}

func TestOutcomeReview_PermissionsAndList(t *testing.T) {
	app, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	deal := seedDeal(t, db, &owner.ID)
	closeDeal(t, db, deal, models.DealStatusLost, nil)
	path := "/api/v1/deals/" + itoa(deal.ID) + "/outcome-reviews"

	code, _ := sendOutcome(t, app, http.MethodPost, path, validLostReview(), other)
	assert.Equal(t, http.StatusForbidden, code, "a rep can't review someone else's deal")

	code, _ = sendOutcome(t, app, http.MethodPost, path, validLostReview(), manager)
	require.Equal(t, http.StatusCreated, code)
	code, _ = sendOutcome(t, app, http.MethodPost, path, withOutcome(validLostReview(), map[string]interface{}{"primary_reason": "price_too_high"}), owner)
	require.Equal(t, http.StatusCreated, code)

	var list struct {
		Data []models.OutcomeReview `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, path, nil, other.ID, other.Role), &list)
	require.Equal(t, http.StatusOK, resp.StatusCode, "a teammate may read")
	require.Len(t, list.Data, 2)
	assert.Equal(t, "price_too_high", list.Data[0].PrimaryReason, "newest first")

	// PUT is checked against the parent.
	code, _ = sendOutcome(t, app, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(list.Data[0].ID), validLostReview(), other)
	assert.Equal(t, http.StatusForbidden, code)

	code, _ = sendOutcome(t, app, http.MethodGet, "/api/v1/deals/999999/outcome-reviews", nil, owner)
	assert.Equal(t, http.StatusNotFound, code)

	// A soft-deleted parent is gone.
	require.NoError(t, db.Delete(&models.Deal{}, deal.ID).Error)
	code, _ = sendOutcome(t, app, http.MethodGet, path, nil, owner)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = sendOutcome(t, app, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(list.Data[0].ID), validLostReview(), manager)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestOutcomeReview_UpdateResyncsReason(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	deal := seedDeal(t, db, &rep.ID)
	closeDeal(t, db, deal, models.DealStatusLost, nil)
	path := "/api/v1/deals/" + itoa(deal.ID) + "/outcome-reviews"

	var older, newer struct {
		Data models.OutcomeReview `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path,
		withOutcome(validLostReview(), map[string]interface{}{"primary_reason": "delivery_timeline", "competitor_name": ""}), rep.ID, rep.Role), &older)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path, validLostReview(), rep.ID, rep.Role), &newer)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	lostReason := func() models.LostReason {
		t.Helper()
		var got models.Deal
		require.NoError(t, db.First(&got, deal.ID).Error)
		require.NotNil(t, got.LostReason)
		return *got.LostReason
	}
	require.Equal(t, models.LostReasonCompetitor, lostReason())

	// The newest review's primary_reason change re-syncs lost_reason; result
	// and deal_value stay whatever the body says.
	var out struct {
		Data models.OutcomeReview `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(newer.Data.ID),
		withOutcome(validLostReview(), map[string]interface{}{
			"result": "won", "deal_value": 5, "primary_reason": "budget_constraints", "competitor_name": "",
			"other_reasons": []string{}, "factors": map[string]string{},
		}), manager.ID, manager.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "lost", out.Data.Result)
	assert.Equal(t, "budget_constraints", out.Data.PrimaryReason)
	assert.Equal(t, rep.ID, out.Data.ReviewedBy)
	assert.Equal(t, manager.ID, out.Data.UpdatedBy)
	require.NotNil(t, out.Data.DealValue)
	assert.Equal(t, 1000.0, *out.Data.DealValue)
	assert.Equal(t, []string{}, []string(out.Data.OtherReasons))
	assert.Equal(t, models.OutcomeFactors{}, out.Data.Factors)
	assert.Equal(t, models.LostReasonNoBudget, lostReason())

	// Editing an older review doesn't touch the deal.
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(older.Data.ID),
		withOutcome(validLostReview(), map[string]interface{}{"primary_reason": "price_too_high"}), rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, models.LostReasonNoBudget, lostReason())

	// Same validation as create.
	code, body := sendOutcome(t, app, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(newer.Data.ID),
		withOutcome(validLostReview(), map[string]interface{}{"summary": ""}), rep)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"required"}, body.Error.Fields["summary"])

	// Reopened: no re-sync (lost_reason was cleared by the reopen).
	deal.Status, deal.Stage, deal.LostReason = models.DealStatusOpen, models.DealStageNegotiation, nil
	require.NoError(t, db.Save(deal).Error)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(newer.Data.ID),
		withOutcome(validLostReview(), map[string]interface{}{"primary_reason": "price_too_high"}), rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var got models.Deal
	require.NoError(t, db.First(&got, deal.ID).Error)
	assert.Nil(t, got.LostReason)

	code, _ = sendOutcome(t, app, http.MethodPut, "/api/v1/outcome-reviews/999999", validLostReview(), rep)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestOutcomeReview_Lead(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := &models.Lead{Name: "Morgan Diaz", Source: models.LeadSourceWebsite, Status: models.LeadStatusDisqualified, AssignedTo: &rep.ID}
	require.NoError(t, db.Create(lead).Error)
	path := "/api/v1/leads/" + itoa(lead.ID) + "/outcome-reviews"
	body := map[string]interface{}{
		"result": "disqualified", "primary_reason": "no_budget", "decision_date": outcomeToday(),
		"summary": "No budget this year", "factors": map[string]string{"pricing": "poor"},
		"competitor_name": "X Co", "competitor_selected": true, "competitor_advantage": "cheaper",
		"decision_criteria": []string{"price"},
	}

	code, out := sendOutcome(t, app, http.MethodPost, path, withOutcome(body, map[string]interface{}{"result": "qualified"}), rep)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["result"])
	code, out = sendOutcome(t, app, http.MethodPost, path, withOutcome(body, map[string]interface{}{"primary_reason": "price_too_high"}), rep)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["primary_reason"])
	code, _ = sendOutcome(t, app, http.MethodPost, path, body, other)
	assert.Equal(t, http.StatusForbidden, code)

	var created struct {
		Data models.OutcomeReview `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path, body, rep.ID, rep.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	r := created.Data
	assert.Equal(t, "lead", r.EntityType)
	assert.Nil(t, r.DealValue, "deal-only fields stripped")
	assert.Equal(t, models.OutcomeFactors{}, r.Factors)
	assert.Equal(t, "", r.CompetitorName)
	assert.Nil(t, r.CompetitorSelected)
	assert.Equal(t, "", r.CompetitorAdvantage)
	assert.Equal(t, []string{"price"}, []string(r.DecisionCriteria))

	disqReason := func() *string {
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		return got.DisqualifiedReason
	}
	require.NotNil(t, disqReason())
	assert.Equal(t, "no_budget", *disqReason())

	// PUT re-syncs while still Disqualified...
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(r.ID),
		withOutcome(body, map[string]interface{}{"primary_reason": "competitor"}), rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "competitor", *disqReason())

	// ...but not once the Lead left that stage.
	require.NoError(t, db.Model(&models.Lead{}).Where("id = ?", lead.ID).
		Updates(map[string]interface{}{"status": "Contacted", "disqualified_reason": nil}).Error)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/outcome-reviews/"+itoa(r.ID),
		withOutcome(body, map[string]interface{}{"primary_reason": "bad_timing"}), rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Nil(t, disqReason())

	// A Contacted Lead has no outcome to review.
	code, out = sendOutcome(t, app, http.MethodPost, path, body, rep)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["result"])
}

func TestOutcomeReview_DealStageCapture(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	review := map[string]interface{}{
		"primary_reason": "competitor_pricing", "decision_date": outcomeToday(),
		"summary": "Lost on price to X", "competitor_name": "X Co",
	}
	reviewsOf := func(dealID uint) []models.OutcomeReview {
		var rs []models.OutcomeReview
		require.NoError(t, db.Where("entity_type = 'deal' AND entity_id = ?", dealID).Order("id").Find(&rs).Error)
		return rs
	}
	stage := func(deal *models.Deal, body map[string]interface{}) (int, outcomeErrBody) {
		return sendOutcome(t, app, http.MethodPatch, "/api/v1/deals/"+itoa(deal.ID)+"/stage", body, rep)
	}

	t.Run("into Lost derives lost_reason and creates the review atomically", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, _ := stage(deal, map[string]interface{}{"stage": "Lost", "outcome_review": review})
		require.Equal(t, http.StatusOK, code)
		var got models.Deal
		require.NoError(t, db.First(&got, deal.ID).Error)
		assert.Equal(t, models.DealStatusLost, got.Status)
		require.NotNil(t, got.LostReason)
		assert.Equal(t, models.LostReasonCompetitor, *got.LostReason)
		rs := reviewsOf(deal.ID)
		require.Len(t, rs, 1)
		assert.Equal(t, "lost", rs[0].Result)
		assert.Equal(t, rep.ID, rs[0].ReviewedBy)
		require.NotNil(t, rs[0].DealValue)
		assert.Equal(t, 1000.0, *rs[0].DealValue)
		var audits int64
		db.Model(&models.AuditLogEntry{}).Where("entity_type = 'deal' AND entity_id = ? AND action = 'outcome_reviewed'", deal.ID).Count(&audits)
		assert.EqualValues(t, 1, audits)
	})

	t.Run("an explicit lost_reason wins over the derived one", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, _ := stage(deal, map[string]interface{}{"stage": "Lost", "lost_reason": "price", "outcome_review": review})
		require.Equal(t, http.StatusOK, code)
		var got models.Deal
		require.NoError(t, db.First(&got, deal.ID).Error)
		assert.Equal(t, models.LostReasonPrice, *got.LostReason)
	})

	t.Run("an invalid review rolls the move back", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, out := stage(deal, map[string]interface{}{"stage": "Lost", "outcome_review": withOutcome(review, map[string]interface{}{"summary": "", "competitor_name": ""})})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, []string{"required"}, out.Error.Fields["outcome_review.summary"])
		assert.Equal(t, []string{"required"}, out.Error.Fields["outcome_review.competitor_name"])
		var got models.Deal
		require.NoError(t, db.First(&got, deal.ID).Error)
		assert.Equal(t, models.DealStageLead, got.Stage, "stage unchanged")
		assert.Equal(t, models.DealStatusOpen, got.Status)
		assert.Empty(t, reviewsOf(deal.ID))
	})

	t.Run("into Won creates a won review", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, _ := stage(deal, map[string]interface{}{"stage": "Won", "outcome_review": map[string]interface{}{
			"primary_reason": "strong_proposal", "decision_date": outcomeToday(), "summary": "Best proposal", "result": "lost",
		}})
		require.Equal(t, http.StatusOK, code)
		rs := reviewsOf(deal.ID)
		require.Len(t, rs, 1)
		assert.Equal(t, "won", rs[0].Result, "the move decides the result, not the body")
	})

	t.Run("ignored on a move to an open stage", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, _ := stage(deal, map[string]interface{}{"stage": "Qualified", "outcome_review": map[string]interface{}{"summary": ""}})
		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, reviewsOf(deal.ID))
	})

	t.Run("ignored on a reposition within Lost", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		lr := models.LostReasonPrice
		closeDeal(t, db, deal, models.DealStatusLost, &lr)
		code, _ := stage(deal, map[string]interface{}{"stage": "Lost", "position": 3, "outcome_review": map[string]interface{}{"summary": ""}})
		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, reviewsOf(deal.ID))
	})

	t.Run("without a review lost_reason is still required", func(t *testing.T) {
		deal := seedDeal(t, db, &rep.ID)
		code, out := stage(deal, map[string]interface{}{"stage": "Lost"})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, []string{"required"}, out.Error.Fields["lost_reason"])
	})
}

func TestOutcomeReview_LeadStatusCapture(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	newLead := func() *models.Lead {
		lead := &models.Lead{Name: "Sam Park", Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted, AssignedTo: &rep.ID}
		require.NoError(t, db.Create(lead).Error)
		return lead
	}
	move := func(lead *models.Lead, body map[string]interface{}) (int, outcomeErrBody) {
		return sendOutcome(t, app, http.MethodPatch, "/api/v1/leads/"+itoa(lead.ID)+"/status", body, rep)
	}
	reviewsOf := func(id uint) []models.OutcomeReview {
		var rs []models.OutcomeReview
		require.NoError(t, db.Where("entity_type = 'lead' AND entity_id = ?", id).Find(&rs).Error)
		return rs
	}
	review := map[string]interface{}{
		"primary_reason": "no_budget", "decision_date": outcomeToday(), "summary": "No budget",
		"factors": map[string]string{"pricing": "poor"}, "competitor_name": "X Co",
	}

	t.Run("into Disqualified defaults disqualified_reason", func(t *testing.T) {
		lead := newLead()
		code, _ := move(lead, map[string]interface{}{"status": "Disqualified", "outcome_review": review})
		require.Equal(t, http.StatusOK, code)
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		assert.Equal(t, models.LeadStatusDisqualified, got.Status)
		require.NotNil(t, got.DisqualifiedReason)
		assert.Equal(t, "no_budget", *got.DisqualifiedReason)
		rs := reviewsOf(lead.ID)
		require.Len(t, rs, 1)
		assert.Equal(t, "disqualified", rs[0].Result)
		assert.Nil(t, rs[0].DealValue)
		assert.Empty(t, rs[0].Factors)
		assert.Equal(t, "", rs[0].CompetitorName)
	})

	t.Run("a sent disqualified_reason is kept", func(t *testing.T) {
		lead := newLead()
		code, _ := move(lead, map[string]interface{}{"status": "Disqualified", "disqualified_reason": "unreachable", "outcome_review": review})
		require.Equal(t, http.StatusOK, code)
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		assert.Equal(t, "unreachable", *got.DisqualifiedReason)
	})

	t.Run("an invalid review rolls the move back", func(t *testing.T) {
		lead := newLead()
		code, out := move(lead, map[string]interface{}{"status": "Disqualified", "outcome_review": withOutcome(review, map[string]interface{}{"primary_reason": "price_too_high"})})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, []string{"invalid"}, out.Error.Fields["outcome_review.primary_reason"])
		var got models.Lead
		require.NoError(t, db.First(&got, lead.ID).Error)
		assert.Equal(t, models.LeadStatusContacted, got.Status)
		assert.Empty(t, reviewsOf(lead.ID))
	})

	t.Run("into Qualified creates a qualified review", func(t *testing.T) {
		lead := newLead()
		code, _ := move(lead, map[string]interface{}{"status": "Qualified", "outcome_review": map[string]interface{}{
			"primary_reason": "budget_confirmed", "other_reasons": []string{"clear_need"}, "decision_date": outcomeToday(), "summary": "Ready",
		}})
		require.Equal(t, http.StatusOK, code)
		rs := reviewsOf(lead.ID)
		require.Len(t, rs, 1)
		assert.Equal(t, "qualified", rs[0].Result)
	})

	t.Run("ignored on any other move", func(t *testing.T) {
		lead := newLead()
		code, _ := move(lead, map[string]interface{}{"status": "Nurturing", "outcome_review": map[string]interface{}{}})
		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, reviewsOf(lead.ID))
	})
}

func TestOutcomeNotes(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	deal := seedDeal(t, db, nil) // unassigned: both reps may write it
	path := "/api/v1/deals/" + itoa(deal.ID) + "/outcome-notes"
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	code, out := sendOutcome(t, app, http.MethodPost, path, map[string]interface{}{}, author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"required"}, out.Error.Fields["note_date"])
	assert.Empty(t, out.Error.Fields["note_types"], "tags are optional")
	assert.Equal(t, []string{"required"}, out.Error.Fields["content"])
	code, out = sendOutcome(t, app, http.MethodPost, path, map[string]interface{}{"note_date": tomorrow, "note_types": []string{"gossip"}, "content": strings.Repeat("x", 2001)}, author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["note_date"])
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["note_types"])
	assert.Equal(t, []string{"too_long"}, out.Error.Fields["content"])
	code, out = sendOutcome(t, app, http.MethodPost, path, map[string]interface{}{"note_date": yesterday, "note_types": []string{"upsell", "upsell"}, "content": "x"}, author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"duplicate"}, out.Error.Fields["note_types"])

	var older, newer struct {
		Data models.OutcomeNote `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path,
		map[string]interface{}{"note_date": yesterday, "note_types": []string{"upsell", "follow_up"}, "content": " Wants a second site "}, author.ID, author.Role), &older)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "Wants a second site", older.Data.Content)
	assert.Equal(t, []string{"upsell", "follow_up"}, []string(older.Data.NoteTypes))
	assert.Equal(t, author.ID, older.Data.CreatedBy)
	assert.Equal(t, "deal", older.Data.EntityType)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path,
		map[string]interface{}{"note_date": outcomeToday(), "content": "Happy"}, author.ID, author.Role), &newer)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "a note with no tags yet")
	assert.NotNil(t, newer.Data.NoteTypes)
	assert.Empty(t, newer.Data.NoteTypes)

	var list struct {
		Data []models.OutcomeNote `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, path, nil, other.ID, other.Role), &list)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 2)
	assert.Equal(t, newer.Data.ID, list.Data[0].ID, "note_date DESC")

	notePath := "/api/v1/outcome-notes/" + itoa(older.Data.ID)
	edit := map[string]interface{}{"note_date": yesterday, "note_types": []string{"cross_sell"}, "content": "Edited"}
	code, _ = sendOutcome(t, app, http.MethodPut, notePath, edit, other)
	assert.Equal(t, http.StatusForbidden, code, "only the author or a manager")
	code, _ = sendOutcome(t, app, http.MethodDelete, notePath, nil, other)
	assert.Equal(t, http.StatusForbidden, code)

	var edited struct {
		Data models.OutcomeNote `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, notePath, edit, author.ID, author.Role), &edited)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []string{"cross_sell"}, []string(edited.Data.NoteTypes))
	assert.Equal(t, "Edited", edited.Data.Content)
	code, out = sendOutcome(t, app, http.MethodPut, notePath, map[string]interface{}{"note_date": yesterday, "note_types": []string{"upsell"}, "content": ""}, author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"required"}, out.Error.Fields["content"])
	code, _ = sendOutcome(t, app, http.MethodPut, notePath, edit, manager)
	assert.Equal(t, http.StatusOK, code)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, notePath, nil, author.ID, author.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	code, _ = sendOutcome(t, app, http.MethodPut, notePath, edit, author)
	assert.Equal(t, http.StatusNotFound, code)

	// A rep can't add a note to someone else's record; a manager can.
	owned := seedDeal(t, db, &other.ID)
	ownedPath := "/api/v1/deals/" + itoa(owned.ID) + "/outcome-notes"
	note := map[string]interface{}{"note_date": outcomeToday(), "note_types": []string{"follow_up"}, "content": "Call in Q2"}
	code, _ = sendOutcome(t, app, http.MethodPost, ownedPath, note, author)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = sendOutcome(t, app, http.MethodPost, ownedPath, note, manager)
	assert.Equal(t, http.StatusCreated, code)

	// Lead notes work the same way.
	lead := seedLead(t, db, nil)
	code, _ = sendOutcome(t, app, http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/outcome-notes", note, author)
	assert.Equal(t, http.StatusCreated, code)

	// A deleted parent hides its notes.
	require.NoError(t, db.Delete(&models.Deal{}, deal.ID).Error)
	code, _ = sendOutcome(t, app, http.MethodGet, path, nil, author)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = sendOutcome(t, app, http.MethodDelete, "/api/v1/outcome-notes/"+itoa(newer.Data.ID), nil, author)
	assert.Equal(t, http.StatusNotFound, code)
}
