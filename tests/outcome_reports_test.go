package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// GET /reports/outcomes and /reports/outcome-competitors
// (handlers/reports_outcomes.go).

func seedOutcomeDeal(t *testing.T, db *gorm.DB, status models.DealStatus, value float64, lostReason *models.LostReason) *models.Deal {
	t.Helper()
	deal := seedDeal(t, db, nil)
	deal.Value = value
	closeDeal(t, db, deal, status, lostReason)
	return deal
}

func seedOutcomeReview(t *testing.T, db *gorm.DB, deal *models.Deal, result, primary string, created time.Time, mod func(*models.OutcomeReview)) {
	t.Helper()
	r := &models.OutcomeReview{
		EntityType: "deal", EntityID: deal.ID, Result: result, PrimaryReason: primary,
		DecisionDate: outcomeToday(), Summary: "s", ReviewedBy: 1, UpdatedBy: 1,
		CreatedAt: created, OtherReasons: pq.StringArray{}, Factors: models.OutcomeFactors{},
	}
	if mod != nil {
		mod(r)
	}
	require.NoError(t, db.Create(r).Error)
}

type outcomesReportBody struct {
	Data struct {
		Won          int64   `json:"won"`
		Lost         int64   `json:"lost"`
		WinRate      float64 `json:"win_rate"`
		LostRate     float64 `json:"lost_rate"`
		ReviewedWon  int64   `json:"reviewed_won"`
		ReviewedLost int64   `json:"reviewed_lost"`
		WonValue     float64 `json:"won_value"`
		LostValue    float64 `json:"lost_value"`
		AvgValueWon  float64 `json:"avg_value_won"`
		AvgValueLost float64 `json:"avg_value_lost"`
		WonReasons   []struct {
			Reason string  `json:"reason"`
			Count  int64   `json:"count"`
			Value  float64 `json:"value"`
		} `json:"won_reasons"`
		LostReasons []struct {
			Reason string  `json:"reason"`
			Count  int64   `json:"count"`
			Value  float64 `json:"value"`
		} `json:"lost_reasons"`
		Pricing struct {
			WonDueToPricing  int64 `json:"won_due_to_pricing"`
			LostDueToPricing int64 `json:"lost_due_to_pricing"`
		} `json:"pricing"`
		Factors []struct {
			Factor string           `json:"factor"`
			Won    map[string]int64 `json:"won"`
			Lost   map[string]int64 `json:"lost"`
		} `json:"factors"`
	} `json:"data"`
}

type competitorsBody struct {
	Data []struct {
		Competitor     string  `json:"competitor"`
		Wins           int64   `json:"wins"`
		Losses         int64   `json:"losses"`
		LostValue      float64 `json:"lost_value"`
		TopLossReasons []struct {
			Reason string `json:"reason"`
			Count  int64  `json:"count"`
		} `json:"top_loss_reasons"`
	} `json:"data"`
}

func TestOutcomeReports(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	base := time.Now().Add(-time.Hour)
	timing := models.LostReasonTiming

	// Won, reviewed: competitive pricing, beat "X Co".
	d1 := seedOutcomeDeal(t, db, models.DealStatusWon, 1000, nil)
	seedOutcomeReview(t, db, d1, "won", "competitive_pricing", base, func(r *models.OutcomeReview) {
		r.Factors = models.OutcomeFactors{"pricing": "excellent"}
		r.CompetitorName = "X Co"
	})
	// Won, unreviewed.
	seedOutcomeDeal(t, db, models.DealStatusWon, 2000, nil)
	// Won, but only a lost review from an earlier closure: unreviewed.
	d7 := seedOutcomeDeal(t, db, models.DealStatusWon, 700, nil)
	seedOutcomeReview(t, db, d7, "lost", "price_too_high", base, nil)
	// Lost to "X CO" (another spelling, newest), on price.
	d3 := seedOutcomeDeal(t, db, models.DealStatusLost, 500, nil)
	seedOutcomeReview(t, db, d3, "lost", "competitor_pricing", base.Add(time.Minute), func(r *models.OutcomeReview) {
		r.CompetitorName = "  X CO "
		r.OtherReasons = pq.StringArray{"slow_response"}
		r.Factors = models.OutcomeFactors{"pricing": "poor", "response_time": "poor"}
	})
	// Lost, reviewed twice: only the newest (price_too_high) counts.
	d4 := seedOutcomeDeal(t, db, models.DealStatusLost, 300, nil)
	seedOutcomeReview(t, db, d4, "lost", "internal_decision", base, nil)
	seedOutcomeReview(t, db, d4, "lost", "price_too_high", base.Add(2*time.Minute), nil)
	// Lost, unreviewed, legacy lost_reason.
	seedOutcomeDeal(t, db, models.DealStatusLost, 200, &timing)
	// Lost, unreviewed, no lost_reason.
	seedOutcomeDeal(t, db, models.DealStatusLost, 100, nil)
	// Lost to "Y Ltd"; a pricing reason among other_reasons counts for pricing.
	d8 := seedOutcomeDeal(t, db, models.DealStatusLost, 400, nil)
	seedOutcomeReview(t, db, d8, "lost", "competitor_relationship", base, func(r *models.OutcomeReview) {
		r.CompetitorName = "Y Ltd"
		r.OtherReasons = pq.StringArray{"price_too_high"}
	})
	// Not counted: open, and a deleted closed deal.
	seedDeal(t, db, nil)
	gone := seedOutcomeDeal(t, db, models.DealStatusLost, 9999, nil)
	seedOutcomeReview(t, db, gone, "lost", "other", base, func(r *models.OutcomeReview) { r.CompetitorName = "Z" })
	require.NoError(t, db.Delete(&models.Deal{}, gone.ID).Error)

	var out outcomesReportBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcomes", nil, admin.ID, admin.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	r := out.Data
	assert.EqualValues(t, 3, r.Won)
	assert.EqualValues(t, 5, r.Lost)
	assert.Equal(t, 37.5, r.WinRate)
	assert.Equal(t, 62.5, r.LostRate)
	assert.EqualValues(t, 1, r.ReviewedWon)
	assert.EqualValues(t, 3, r.ReviewedLost)
	assert.Equal(t, 3700.0, r.WonValue)
	assert.Equal(t, 1500.0, r.LostValue)
	assert.InDelta(t, 1233.33, r.AvgValueWon, 0.01)
	assert.Equal(t, 300.0, r.AvgValueLost)

	require.Len(t, r.WonReasons, 2)
	assert.Equal(t, "unreviewed", r.WonReasons[0].Reason)
	assert.EqualValues(t, 2, r.WonReasons[0].Count)
	assert.Equal(t, 2700.0, r.WonReasons[0].Value)
	assert.Equal(t, "competitive_pricing", r.WonReasons[1].Reason)

	lost := map[string]float64{}
	counts := map[string]int64{}
	for _, row := range r.LostReasons {
		lost[row.Reason] = row.Value
		counts[row.Reason] = row.Count
	}
	assert.Equal(t, map[string]float64{
		"competitor_pricing": 500, "price_too_high": 300, "competitor_relationship": 400,
		"legacy_timing": 200, "unreviewed": 100,
	}, lost)
	assert.NotContains(t, counts, "internal_decision", "an older review doesn't count")

	assert.EqualValues(t, 1, r.Pricing.WonDueToPricing)
	assert.EqualValues(t, 3, r.Pricing.LostDueToPricing)

	require.Len(t, r.Factors, len(models.OutcomeFactorKeys))
	assert.Equal(t, "pricing", r.Factors[0].Factor)
	assert.Equal(t, map[string]int64{"excellent": 1}, r.Factors[0].Won)
	assert.Equal(t, map[string]int64{"poor": 1}, r.Factors[0].Lost)
	assert.Equal(t, "proposal_quality", r.Factors[1].Factor)
	assert.Equal(t, map[string]int64{}, r.Factors[1].Won, "{} not null")

	var comp competitorsBody
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcome-competitors", nil, admin.ID, admin.Role), &comp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, comp.Data, 2)
	x := comp.Data[0]
	assert.Equal(t, "X CO", x.Competitor, "grouped case-insensitively, newest spelling")
	assert.EqualValues(t, 1, x.Wins)
	assert.EqualValues(t, 1, x.Losses)
	assert.Equal(t, 500.0, x.LostValue)
	require.Len(t, x.TopLossReasons, 1)
	assert.Equal(t, "competitor_pricing", x.TopLossReasons[0].Reason)
	y := comp.Data[1]
	assert.Equal(t, "Y Ltd", y.Competitor)
	assert.EqualValues(t, 0, y.Wins)
	assert.EqualValues(t, 1, y.Losses)

	t.Run("filters narrow the deals", func(t *testing.T) {
		d1.AssignedTo = &rep.ID
		require.NoError(t, db.Save(d1).Error)
		var out outcomesReportBody
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcomes?assigned_to="+itoa(rep.ID), nil, admin.ID, admin.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.EqualValues(t, 1, out.Data.Won)
		assert.EqualValues(t, 0, out.Data.Lost)
		assert.Equal(t, 100.0, out.Data.WinRate)

		future := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
		resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcomes?date_from="+future, nil, admin.ID, admin.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.EqualValues(t, 0, out.Data.Won+out.Data.Lost)
		assert.Equal(t, 0.0, out.Data.WinRate)
		assert.NotNil(t, out.Data.WonReasons)

		resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcomes?date_from=nope", nil, admin.ID, admin.Role), nil)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	})

	t.Run("managers only", func(t *testing.T) {
		for _, p := range []string{"/api/v1/reports/outcomes", "/api/v1/reports/outcome-competitors"} {
			resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, p, nil, rep.ID, rep.Role), nil)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode, p)
		}
	})
}

func TestOutcomeReports_Empty(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	resp, err := app.Test(testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcome-competitors", nil, admin.ID, admin.Role), -1)
	require.NoError(t, err)
	var raw struct {
		Data []interface{} `json:"data"`
	}
	testutil.DecodeJSON(t, resp, &raw)
	assert.NotNil(t, raw.Data, "[] not null")

	var out outcomesReportBody
	r := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/outcomes", nil, admin.ID, admin.Role), &out)
	require.Equal(t, http.StatusOK, r.StatusCode)
	assert.EqualValues(t, 0, out.Data.Won)
	assert.NotNil(t, out.Data.LostReasons)
	assert.Len(t, out.Data.Factors, len(models.OutcomeFactorKeys))
}
