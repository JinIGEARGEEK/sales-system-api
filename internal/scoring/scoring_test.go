package scoring

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/igeargeek/sales-system-api/internal/models"
)

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

const day = 24 * time.Hour

func crit(id uint, field, match string, weight int, opts ...func(*models.LeadScoringCriterion)) models.LeadScoringCriterion {
	c := models.LeadScoringCriterion{Name: field + match, Field: field, MatchValue: match, Weight: weight, IsActive: true}
	c.ID = id
	for _, o := range opts {
		o(&c)
	}
	c.Normalize()
	return c
}

func inCat(cat models.LeadScoreCategory) func(*models.LeadScoringCriterion) {
	return func(c *models.LeadScoringCriterion) { c.Category = cat }
}

func threshold(n int) func(*models.LeadScoringCriterion) {
	return func(c *models.LeadScoringCriterion) { c.Threshold = n }
}

// defaults: weights 40/35/15/10, full points 75/100/60, tiers 1/7/30/60 days,
// decay 10% per 30 days, stages 30/50/70/85.
func model(criteria ...models.LeadScoringCriterion) Model {
	return ModelFrom(criteria, models.DefaultAppSettings)
}

func event(t string, at time.Time) Engagement { return Engagement{Kind: "event", Type: t, At: at} }

func TestCompute_FitNormalizesToFullPoints(t *testing.T) {
	// The spec's example: 15 + 10 + 20 + 10 + 20 = 75 of 75 → Fit 100.
	companyID := uint(1)
	lead := &models.Lead{CompanyID: &companyID, IsDecisionMaker: true, JobTitle: "CTO", Location: "thailand", BudgetIdentified: true}
	lead.CreatedAt = ago(400 * day)
	m := model(
		crit(1, "company_industry", "SaaS", 15),
		crit(2, "company_size", "50-200", 10),
		crit(3, "decision_maker", "", 20),
		crit(4, "location", "Thailand", 10),
		crit(5, "budget_identified", "", 20),
	)
	r := Compute(m, lead, Signals{Company: &models.Company{Industry: "saas", Size: "50-200"}}, now)
	assert.Equal(t, 75.0, r.Parts[0].Points)
	assert.Equal(t, 100, r.PartScore(models.LeadScoreFit))
	assert.Equal(t, 40.0, r.Parts[0].Weighted)
	assert.Equal(t, 40, r.Total)
}

func TestCompute_WeightedTotalMatchesSpecExample(t *testing.T) {
	// Fit 80, Behavior 90, Intent 75, Recency 100 → 32 + 31.5 + 11.25 + 10 = 84.75.
	m := model(
		crit(1, "decision_maker", "", 60),                                                       // 60/75 = 80
		crit(2, "event", "demo_request", 90, threshold(1)),                                      // 90/100 = 90
		crit(3, "event", "pricing_page_visit", 45, inCat(models.LeadScoreIntent), threshold(3)), // 45/60 = 75
	)
	lead := &models.Lead{IsDecisionMaker: true}
	lead.CreatedAt = ago(30 * day)
	s := Signals{Engagements: []Engagement{
		event("demo_request", ago(20*time.Hour)),
		event("pricing_page_visit", ago(2*day)), event("pricing_page_visit", ago(3*day)), event("pricing_page_visit", ago(4*day)),
	}}
	r := Compute(m, lead, s, now)
	assert.Equal(t, 80, r.PartScore(models.LeadScoreFit))
	assert.Equal(t, 90, r.PartScore(models.LeadScoreBehavior))
	assert.Equal(t, 75, r.PartScore(models.LeadScoreIntent))
	assert.Equal(t, 100, r.PartScore(models.LeadScoreRecency))
	assert.Equal(t, 84.75, r.Exact)
	assert.Equal(t, 85, r.Total)
	assert.Equal(t, "hot", r.Band)
}

// A LINE chat is contact like a call: it earns its points and resets Recency.
func TestCompute_LineChatCounts(t *testing.T) {
	lead := &models.Lead{}
	lead.CreatedAt = ago(200 * day)
	m := model(crit(1, "activity_line", "", 10))
	r := Compute(m, lead, Signals{Engagements: []Engagement{{Kind: "activity", Type: "line", At: ago(2 * time.Hour)}}}, now)
	assert.Equal(t, 10, r.PartScore(models.LeadScoreBehavior))
	assert.Equal(t, 100, r.PartScore(models.LeadScoreRecency))
	assert.Equal(t, 10, r.SalesScore, "a Sales signal by default")
}

func TestCompute_PerOccurrenceDecaysWithAge(t *testing.T) {
	lead := &models.Lead{}
	lead.CreatedAt = ago(200 * day)
	m := model(crit(1, "event", "webinar_attended", 20), crit(2, "activity_call", "", 10))
	s := Signals{Engagements: []Engagement{
		event("webinar_attended", ago(5*day)),              // 20
		event("webinar_attended", ago(45*day)),             // 20 × 0.9 = 18
		event("webinar_attended", ago(65*day)),             // 20 × 0.81 = 16.2
		{Kind: "activity", Type: "call", At: ago(1 * day)}, // 10
	}}
	r := Compute(m, lead, s, now)
	assert.Equal(t, 64.2, r.Parts[1].Points)
	assert.Equal(t, 3, r.Parts[1].Items[0].Count)
	assert.Equal(t, 54.2, r.Parts[1].Items[0].Points)
	assert.Equal(t, 64, r.PartScore(models.LeadScoreBehavior))
}

func TestCompute_ThresholdsAndPenalties(t *testing.T) {
	lead := &models.Lead{Email: "someone@Gmail.com"}
	lead.CreatedAt = ago(100 * day)
	m := model(
		crit(1, "event", "pricing_page_visit", 20, inCat(models.LeadScoreIntent), threshold(2)),
		crit(2, "company_lead_count", "", 30, threshold(2)),
		crit(3, "no_activity_days", "", -20, threshold(30)),
		crit(4, "event", "unsubscribe", -50, threshold(1)),
		crit(5, "personal_email", "", -20),
		crit(6, "has_email", "", 30),
	)
	s := Signals{CompanyLeadCount: 3, Engagements: []Engagement{
		event("pricing_page_visit", ago(40*day)), event("pricing_page_visit", ago(41*day)),
		event("unsubscribe", ago(1*day)), // negative: doesn't count as engagement
	}}
	r := Compute(m, lead, s, now)
	assert.Equal(t, 50.0, r.Parts[2].Points, "pricing ×2 once (+20) + 3 people (+30)")
	assert.Equal(t, 83, r.PartScore(models.LeadScoreIntent))
	assert.Equal(t, -70.0, r.Parts[1].Points, "no activity 40 days (−20) + unsubscribe (−50)")
	assert.Equal(t, 0, r.PartScore(models.LeadScoreBehavior), "a part never goes below 0")
	assert.Equal(t, 10.0, r.Parts[0].Points, "email +30, personal email −20")
	assert.Equal(t, 40, r.DaysSinceEngaged)
	assert.Equal(t, 25, r.PartScore(models.LeadScoreRecency))
}

func TestRecencyScoreTiers(t *testing.T) {
	tiers := models.DefaultRecencyTiers
	cases := map[time.Duration]int{12 * time.Hour: 100, 24 * time.Hour: 100, 3 * day: 75, 20 * day: 50, 45 * day: 25, 60 * day: 25, 61 * day: 0}
	for since, want := range cases {
		assert.Equal(t, want, RecencyScore(tiers, since), since.String())
	}
}

func TestDecayFactor(t *testing.T) {
	assert.Equal(t, 1.0, DecayFactor(29*day, 10, 30))
	assert.InDelta(t, 0.9, DecayFactor(30*day, 10, 30), 1e-9)
	assert.InDelta(t, 0.81, DecayFactor(75*day, 10, 30), 1e-9)
	assert.Equal(t, 1.0, DecayFactor(400*day, 0, 30))
}

func TestBandsAndClassification(t *testing.T) {
	m := model()
	for total, band := range map[int]string{0: "cold", 29: "cold", 30: "warm", 50: "mql", 69: "mql", 70: "sql", 85: "hot", 100: "hot"} {
		assert.Equal(t, band, BandFor(m, total), "%d", total)
	}
	m.BandStyle = models.BandStyleGrades
	for total, band := range map[int]string{39: "d", 40: "c", 60: "b", 80: "a"} {
		assert.Equal(t, band, BandFor(m, total), "%d", total)
	}
	assert.Equal(t, "sql", Classification("hot", false))
	assert.Equal(t, "sql", Classification("b", false))
	assert.Equal(t, "mql", Classification("mql", false))
	assert.Equal(t, "none", Classification("warm", false))
	assert.Equal(t, "sql", Classification("cold", true), "a manual Sales Ready mark wins")
}

func TestCompute_MarketingAndSalesScores(t *testing.T) {
	lead := &models.Lead{}
	lead.CreatedAt = now
	m := model(
		crit(1, "event", "email_click", 5),   // marketing by default
		crit(2, "event", "demo_request", 40), // sales by default
		crit(3, "activity_meeting", "", 20),  // sales by default
		crit(4, "decision_maker", "", 20),    // no track
	)
	s := Signals{Engagements: []Engagement{
		event("email_click", now), event("email_click", now), event("demo_request", now),
		{Kind: "activity", Type: "meeting", At: now},
	}}
	r := Compute(m, lead, s, now)
	assert.Equal(t, 10, r.MarketingScore)
	assert.Equal(t, 60, r.SalesScore)
}

func TestIsPersonalEmail(t *testing.T) {
	assert.True(t, IsPersonalEmail("a@hotmail.com"))
	assert.False(t, IsPersonalEmail("a@igeargeek.com"))
	assert.False(t, IsPersonalEmail(""))
}
