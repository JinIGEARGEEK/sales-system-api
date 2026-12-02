package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func seedCriterion(t *testing.T, db *gorm.DB, c models.LeadScoringCriterion) {
	t.Helper()
	c.Normalize()
	require.NoError(t, db.Create(&c).Error)
}

type breakdownBody struct {
	Data struct {
		Score          int            `json:"score"`
		ScoreExact     float64        `json:"score_exact"`
		Band           string         `json:"band"`
		Classification string         `json:"classification"`
		SalesReady     bool           `json:"sales_ready"`
		Parts          []scoring.Part `json:"parts"`
		SalesScore     int            `json:"sales_score"`
	} `json:"data"`
}

// TestLeadScore_WeightedOnCreateEventsAndActivities guards the score end to
// end: Fit from the Lead's new fields on create, Behavior from lead events
// and logged activities (rescored on create/delete), Recency 100 for a new
// Lead, the band, and the breakdown agreeing with the stored columns.
func TestLeadScore_WeightedOnCreateEventsAndActivities(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Decision maker", Field: "decision_maker", Weight: 45})
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Thailand", Field: "location", MatchValue: "Thailand", Weight: 30})
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Demo", Field: "event", MatchValue: "demo_request", Weight: 40})
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Meeting", Field: "activity_meeting", Weight: 20})

	var created struct {
		Data models.Lead `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
		"name": "Scored Lead", "source": "Referral", "is_decision_maker": true, "location": " Thailand ", "job_title": "CTO",
	}, admin.ID, admin.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	lead := created.Data
	assert.Equal(t, "Thailand", lead.Location)
	assert.Equal(t, 100, lead.ScoreFit) // 75 of 75
	assert.Equal(t, 100, lead.ScoreRecency)
	assert.Equal(t, 50, lead.Score) // 40 + 10
	assert.Equal(t, "mql", lead.ScoreBand)
	assert.Equal(t, "mql", lead.Classification)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/events", map[string]interface{}{
		"type": "demo_request",
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var act struct {
		Data models.Activity `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "meeting", "subject": "Demo", "related_type": "lead", "related_id": lead.ID,
	}, admin.ID, admin.Role), &act)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var stored models.Lead
	require.NoError(t, db.First(&stored, lead.ID).Error)
	assert.Equal(t, 60, stored.ScoreBehavior) // 40 + 20 of 100
	assert.Equal(t, 71, stored.Score)         // 40 + 21 + 10
	assert.Equal(t, "sql", stored.ScoreBand)
	assert.Equal(t, 60, stored.SalesScore)

	var bd breakdownBody
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads/"+itoa(lead.ID)+"/score-breakdown", nil, admin.ID, admin.Role), &bd)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 71, bd.Data.Score)
	assert.Equal(t, 71.0, bd.Data.ScoreExact)
	assert.Equal(t, "sql", bd.Data.Band)
	require.Len(t, bd.Data.Parts, 4)
	assert.Equal(t, 21.0, bd.Data.Parts[1].Weighted)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/activities/"+itoa(act.Data.ID), nil, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, db.First(&stored, lead.ID).Error)
	assert.Equal(t, 40, stored.ScoreBehavior)
}

// TestLeadEvents_ListCreateDeleteAndValidate guards the events API,
// including the Open API route an integration uses.
func TestLeadEvents_ListCreateDeleteAndValidate(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	lead := models.Lead{Name: "Visitor", Status: models.LeadStatusNew}
	require.NoError(t, db.Create(&lead).Error)
	base := "/api/v1/leads/" + itoa(lead.ID) + "/events"

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, base, map[string]interface{}{"type": "telepathy"}, admin.ID, admin.Role), nil)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, base, map[string]interface{}{
		"type": "website_visit", "occurred_at": time.Now().Add(48 * time.Hour),
	}, admin.ID, admin.Role), nil)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)

	var ev struct {
		Data models.LeadEvent `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, base, map[string]interface{}{
		"type": "pricing_page_visit", "occurred_at": time.Now().Add(-3 * 24 * time.Hour), "note": "from /pricing",
	}, admin.ID, admin.Role), &ev)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "manual", ev.Data.Source)

	var list struct {
		Data []models.LeadEvent `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, base, nil, rep.ID, rep.Role), &list)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 1)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, base+"/"+itoa(ev.Data.ID), nil, rep.ID, rep.Role), nil)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode, "only the recorder or a manager")
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, base+"/"+itoa(ev.Data.ID), nil, admin.ID, admin.Role), nil)
	assert.Equal(t, fiber.StatusNoContent, resp.StatusCode)
}

// TestLeadScore_RefreshDecaysAndKeepsSalesReady guards the daily refresh:
// Recency steps down as days pass, and a rep's Sales Ready mark survives.
func TestLeadScore_RefreshDecaysAndKeepsSalesReady(t *testing.T) {
	_, db := testutil.App(t)
	keepSeedConfig(t, db)
	old := models.Lead{Name: "Old", Status: models.LeadStatusNew, SalesReady: true}
	require.NoError(t, db.Create(&old).Error)
	require.NoError(t, db.Model(&old).UpdateColumn("created_at", time.Now().Add(-10*24*time.Hour)).Error)

	changed, err := scoring.RefreshAll(db, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, changed)
	var stored models.Lead
	require.NoError(t, db.First(&stored, old.ID).Error)
	assert.Equal(t, 50, stored.ScoreRecency) // within 30 days
	assert.Equal(t, 5, stored.Score)
	assert.Equal(t, "cold", stored.ScoreBand)
	assert.Equal(t, "sql", stored.Classification, "manual Sales Ready")

	changed, err = scoring.RefreshAll(db, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 0, changed, "an unchanged score isn't rewritten")
}

// TestLeadUpdate_KeepsOmittedScoringFieldsAndSalesReady guards the full PUT:
// omitted scoring fields and Sales Ready keep their values; sales_ready:
// false clears the mark.
func TestLeadUpdate_KeepsOmittedScoringFieldsAndSalesReady(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	lead := models.Lead{Name: "Kept", Status: models.LeadStatusNew, Source: "Referral", JobTitle: "CEO", IsDecisionMaker: true, SalesReady: true}
	require.NoError(t, db.Create(&lead).Error)
	put := func(extra map[string]interface{}) models.Lead {
		body := map[string]interface{}{"name": "Kept", "source": "Referral", "status": "New"}
		for k, v := range extra {
			body[k] = v
		}
		var out struct {
			Data models.Lead `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/leads/"+itoa(lead.ID), body, admin.ID, admin.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return out.Data
	}
	got := put(nil)
	assert.Equal(t, "CEO", got.JobTitle)
	assert.True(t, got.IsDecisionMaker)
	assert.True(t, got.SalesReady)
	assert.Equal(t, "sql", got.Classification)

	got = put(map[string]interface{}{"sales_ready": false, "is_decision_maker": false})
	assert.False(t, got.SalesReady)
	assert.False(t, got.IsDecisionMaker)
	assert.Equal(t, "none", got.Classification)
}

// TestLeadScore_SameCompanyRescoresColleagues guards "multiple people from
// the same company": a second Lead at a Company lifts the first one too.
func TestLeadScore_SameCompanyRescoresColleagues(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Two people", Field: "company_lead_count", Threshold: 2, Weight: 30})
	first := models.Lead{Name: "First", Status: models.LeadStatusNew, CompanyID: &company.ID}
	require.NoError(t, db.Create(&first).Error)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
		"name": "Second", "source": "Referral", "company_id": company.ID,
	}, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var stored models.Lead
	require.NoError(t, db.First(&stored, first.ID).Error)
	assert.Equal(t, 50, stored.ScoreIntent) // 30 of 60
}

// TestLeadScoringModel_GetAndUpdate guards GET /leads/scoring-model (any
// sales role) and PUT /admin/lead-scoring-model (Admin, validated, every
// open Lead rescored).
func TestLeadScoringModel_GetAndUpdate(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	seedCriterion(t, db, models.LeadScoringCriterion{Name: "Has phone", Field: "has_phone", Weight: 75})
	lead := models.Lead{Name: "Caller", Phone: "0812345678", Status: models.LeadStatusNew}
	require.NoError(t, db.Create(&lead).Error)

	type modelBody struct {
		Weights struct {
			Fit, Behavior, Intent, Recency int
		} `json:"weights"`
		BandStyle  string                        `json:"band_style"`
		Criteria   []models.LeadScoringCriterion `json:"criteria"`
		EventTypes []struct {
			Type string `json:"type"`
		} `json:"event_types"`
	}
	var got struct {
		Data modelBody `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads/scoring-model", nil, rep.ID, rep.Role), &got)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 40, got.Data.Weights.Fit)
	assert.Equal(t, "stages", got.Data.BandStyle)
	require.Len(t, got.Data.Criteria, 1)
	assert.Equal(t, models.LeadScoreFit, got.Data.Criteria[0].Category)
	assert.Len(t, got.Data.EventTypes, len(models.LeadEventTypes))

	body := func(fit, behavior int) map[string]interface{} {
		return map[string]interface{}{
			"weights":       map[string]int{"fit": fit, "behavior": behavior, "intent": 0, "recency": 0},
			"full_points":   map[string]int{"fit": 75, "behavior": 100, "intent": 60},
			"recency_tiers": []map[string]int{{"within_days": 7, "score": 80}, {"within_days": 1, "score": 100}},
			"decay_percent": 10, "decay_period_days": 30, "band_style": "grades",
			"stage_thresholds": map[string]int{"warm": 30, "mql": 50, "sql": 70, "hot": 85},
			"grade_thresholds": map[string]int{"c": 40, "b": 60, "a": 80},
		}
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/admin/lead-scoring-model", body(50, 50), rep.ID, rep.Role), nil)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/admin/lead-scoring-model", body(50, 40), admin.ID, admin.Role), nil)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode, "weights must sum to 100")
	bad := body(50, 50)
	bad["stage_thresholds"] = map[string]int{"warm": 60, "mql": 50, "sql": 70, "hot": 85}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/admin/lead-scoring-model", bad, admin.ID, admin.Role), nil)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode, "thresholds must ascend")

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/admin/lead-scoring-model", body(50, 50), admin.ID, admin.Role), &got)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "grades", got.Data.BandStyle)

	var stored models.Lead
	require.NoError(t, db.First(&stored, lead.ID).Error)
	assert.Equal(t, 50, stored.Score, "Fit 100 × 50%")
	assert.Equal(t, "c", stored.ScoreBand)
	assert.Equal(t, "mql", stored.Classification)
}

// TestLeadScoringCriteria_ValidatesFieldCategoryAndThreshold guards the
// closed field list, match values, allowed categories and thresholds.
func TestLeadScoringCriteria_ValidatesFieldCategoryAndThreshold(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	post := func(body map[string]interface{}, out interface{}) int {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/lead-scoring-criteria", body, admin.ID, admin.Role), out).StatusCode
	}

	assert.Equal(t, fiber.StatusUnprocessableEntity, post(map[string]interface{}{"name": "X", "field": "budget", "weight": 5}, nil))
	assert.Equal(t, fiber.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Tag", "field": "has_tag", "weight": 5}, nil))
	assert.Equal(t, fiber.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Ev", "field": "event", "match_value": "telepathy", "weight": 5}, nil))
	assert.Equal(t, fiber.StatusUnprocessableEntity, post(map[string]interface{}{"name": "Cat", "field": "decision_maker", "category": "intent", "weight": 5}, nil))
	assert.Equal(t, fiber.StatusUnprocessableEntity, post(map[string]interface{}{"name": "People", "field": "company_lead_count", "threshold": 1, "weight": 5}, nil))

	var created struct {
		Data models.LeadScoringCriterion `json:"data"`
	}
	require.Equal(t, fiber.StatusCreated, post(map[string]interface{}{"name": "Pricing x2", "field": "event", "match_value": "pricing_page_visit", "category": "intent", "threshold": 2, "weight": 20}, &created))
	assert.Equal(t, models.LeadScoreIntent, created.Data.Category)
	assert.Equal(t, models.LeadScoreTrackSales, created.Data.Track, "default track by event type")

	require.Equal(t, fiber.StatusCreated, post(map[string]interface{}{"name": "Calls", "field": "activity_call", "match_value": "ignored", "track": "", "weight": 5}, &created))
	assert.Equal(t, models.LeadScoreBehavior, created.Data.Category)
	assert.Equal(t, "", created.Data.MatchValue, "unused match_value is cleared")
	assert.Equal(t, models.LeadScoreTrackNone, created.Data.Track, "explicit empty track kept")
}

// TestLeadList_SortsByScore guards sort=-score on GET /leads.
func TestLeadList_SortsByScore(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	recent, older := time.Now().Add(-time.Hour), time.Now().Add(-48*time.Hour)
	low := models.Lead{Name: "Low", Status: models.LeadStatusNew, Score: 10}
	tieRecent := models.Lead{Name: "Tie recent", Status: models.LeadStatusNew, Score: 60, LastEngagedAt: &recent}
	tieOlder := models.Lead{Name: "Tie older", Status: models.LeadStatusNew, Score: 60, LastEngagedAt: &older}
	high := models.Lead{Name: "High", Status: models.LeadStatusNew, Score: 90}
	for _, l := range []*models.Lead{&low, &tieRecent, &tieOlder, &high} {
		require.NoError(t, db.Create(l).Error)
	}

	ids := listIDs(t, app, "/api/v1/leads?sort=-score", admin.ID, admin.Role)
	require.Equal(t, []uint{high.ID, tieRecent.ID, tieOlder.ID, low.ID}, ids, "equal scores: most recent activity first")
}

// TestLeadList_SortsByStatusOrder guards sort=status: workflow order (not
// alphabetical), newest first within a status.
func TestLeadList_SortsByStatusOrder(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	mk := func(name string, status models.LeadStatus, age time.Duration) uint {
		l := models.Lead{Name: name, Status: status}
		require.NoError(t, db.Create(&l).Error)
		require.NoError(t, db.Model(&l).UpdateColumn("created_at", time.Now().Add(-age)).Error)
		return l.ID
	}
	disq := mk("Disq", models.LeadStatusDisqualified, time.Hour)
	qual := mk("Qual", models.LeadStatusQualified, time.Hour)
	contacted := mk("Contacted", models.LeadStatusContacted, time.Hour)
	newOld := mk("New old", models.LeadStatusNew, 48*time.Hour)
	newRecent := mk("New recent", models.LeadStatusNew, time.Hour)

	ids := listIDs(t, app, "/api/v1/leads?sort=status", admin.ID, admin.Role)
	require.Equal(t, []uint{newRecent, newOld, contacted, qual, disq}, ids)
	ids = listIDs(t, app, "/api/v1/leads?sort=-status", admin.ID, admin.Role)
	require.Equal(t, []uint{disq, qual, contacted, newRecent, newOld}, ids)
}
