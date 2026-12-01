// Package scoring computes a Lead's score (FR-CRM-006/007), a weighted,
// normalized hybrid model:
//
//	Score (0–100) = Fit × w_fit + Behavior × w_behavior + Intent × w_intent + Recency × w_recency
//
// Each part is itself 0–100. Fit, Behavior and Intent add up the points of
// the active LeadScoringCriterion rows in that part that match the Lead,
// then normalize: part = clamp(round(points ÷ full points × 100), 0, 100).
// Points earned from engagement (logged activities and lead events, counted
// per occurrence) decay with age: they lose DecayPercent every
// DecayPeriodDays. Recency is a step table of days since the last
// engagement (within 1 day 100, 7 days 75, …). The weights sum to 100.
//
// The total then falls in a band — Cold / Warm / MQL / SQL / Hot by
// default, or grades A–D — and the engagement points are also split by
// track into a Marketing Score and a Sales Score (each clamped 0–100).
//
// Everything that changes a Lead's inputs calls into here — Lead
// create/update/status moves, bulk tagging, Prospect→Lead conversion,
// logging or deleting an activity or a lead event, a Company edit, a
// criteria or model change — and a daily background pass
// (notifier.StartLeadScoreRefresh) keeps Recency and decay current. Keep
// composables/utils/useLeadScoring.ts and pages/crm/lead-scoring.vue in
// sales-system in step with this file.
package scoring

import (
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

var criteriaParts = []models.LeadScoreCategory{models.LeadScoreFit, models.LeadScoreBehavior, models.LeadScoreIntent}

// Model is the scoring configuration in force.
type Model struct {
	Criteria        []models.LeadScoringCriterion
	Weights         map[models.LeadScoreCategory]int
	FullPoints      map[models.LeadScoreCategory]int
	RecencyTiers    models.RecencyTiers
	DecayPercent    int
	DecayPeriodDays int
	BandStyle       string
	// Stage thresholds (lower bounds): warm, mql, sql, hot.
	Warm, Mql, Sql, Hot int
	// Grade thresholds (lower bounds): c, b, a.
	GradeC, GradeB, GradeA int
}

// LoadModel reads the active criteria and the AppSettings singleton.
func LoadModel(db *gorm.DB) (Model, error) {
	var criteria []models.LeadScoringCriterion
	if err := db.Where("is_active = ?", true).Order("id ASC").Find(&criteria).Error; err != nil {
		return Model{}, err
	}
	return ModelFrom(criteria, utils.GetAppSettings(db)), nil
}

// ModelFrom builds a Model from already-loaded rows.
func ModelFrom(criteria []models.LeadScoringCriterion, s models.AppSettings) Model {
	tiers := append(models.RecencyTiers{}, s.LeadScoreRecencyTiers...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].WithinDays < tiers[j].WithinDays })
	return Model{
		Criteria: criteria,
		Weights: map[models.LeadScoreCategory]int{
			models.LeadScoreFit: s.LeadScoreFitWeight, models.LeadScoreBehavior: s.LeadScoreBehaviorWeight,
			models.LeadScoreIntent: s.LeadScoreIntentWeight, models.LeadScoreRecency: s.LeadScoreRecencyWeight,
		},
		FullPoints: map[models.LeadScoreCategory]int{
			models.LeadScoreFit: s.LeadScoreFitFullPoints, models.LeadScoreBehavior: s.LeadScoreBehaviorFullPoints,
			models.LeadScoreIntent: s.LeadScoreIntentFullPoints,
		},
		RecencyTiers:    tiers,
		DecayPercent:    s.LeadScoreDecayPercent,
		DecayPeriodDays: s.LeadScoreDecayPeriodDays,
		BandStyle:       s.LeadScoreBandStyle,
		Warm:            s.LeadScoreWarmThreshold, Mql: s.LeadScoringMqlThreshold, Sql: s.LeadScoreSqlThreshold, Hot: s.LeadScoreHotThreshold,
		GradeC: s.LeadScoreGradeCThreshold, GradeB: s.LeadScoreGradeBThreshold, GradeA: s.LeadScoreGradeAThreshold,
	}
}

// Engagement is one dated thing the Lead (or we) did: a logged activity or
// a lead event.
type Engagement struct {
	Kind string // "activity" or "event"
	Type string // ActivityType or LeadEventType
	At   time.Time
}

// Signals are the facts about a Lead that live outside its own row.
type Signals struct {
	Company *models.Company
	// Engagements: the Lead's call/email/meeting activities and its events.
	Engagements []Engagement
	// CompanyLeadCount: Leads (this one included) sharing its Company.
	CompanyLeadCount int
}

// engagementActivityTypes count as engaging with the lead — a Note is
// internal, so it neither earns points nor resets Recency.
var engagementActivityTypes = []models.ActivityType{models.ActivityTypeCall, models.ActivityTypeEmail, models.ActivityTypeMeeting}

// Item is one matched criterion's contribution, for the breakdown.
type Item struct {
	ID         uint                  `json:"id"`
	Name       string                `json:"name"`
	Field      string                `json:"field"`
	MatchValue string                `json:"match_value"`
	Weight     int                   `json:"weight"`
	Track      models.LeadScoreTrack `json:"track"`
	// Count: how many occurrences matched (activities/events), else 1.
	Count int `json:"count"`
	// Points after decay, rounded to 0.1.
	Points float64 `json:"points"`
}

// Part is one category's result: Points is the raw sum of matched points,
// Full the points that make 100, Score the normalized 0–100 part score and
// Weighted its contribution to the total (Score × Weight ÷ 100).
type Part struct {
	Category models.LeadScoreCategory `json:"category"`
	Points   float64                  `json:"points"`
	Full     int                      `json:"full_points"`
	Score    int                      `json:"score"`
	Weight   int                      `json:"weight"`
	Weighted float64                  `json:"weighted"`
	Items    []Item                   `json:"items"`
}

// Result is a full score computation.
type Result struct {
	Total int `json:"score"`
	// Exact is the unrounded weighted sum (Total rounds it).
	Exact            float64   `json:"score_exact"`
	Band             string    `json:"band"`
	Parts            []Part    `json:"parts"` // fit, behavior, intent, recency
	MarketingScore   int       `json:"marketing_score"`
	SalesScore       int       `json:"sales_score"`
	LastEngagedAt    time.Time `json:"last_engaged_at"`
	DaysSinceEngaged int       `json:"days_since_engaged"`
}

// PartScore returns one part's 0–100 score.
func (r Result) PartScore(cat models.LeadScoreCategory) int {
	for _, p := range r.Parts {
		if p.Category == cat {
			return p.Score
		}
	}
	return 0
}

// LastEngagement is the newest non-negative engagement, or created.
func LastEngagement(created time.Time, engagements []Engagement) time.Time {
	last := created
	for _, e := range engagements {
		if e.Kind == "event" && models.LeadEventTypes[models.LeadEventType(e.Type)].Negative {
			continue
		}
		if e.At.After(last) {
			last = e.At
		}
	}
	return last
}

// DecayFactor is what an engagement of the given age is still worth:
// (1 − percent/100) ^ whole periods elapsed.
func DecayFactor(age time.Duration, percent, periodDays int) float64 {
	if percent <= 0 || periodDays <= 0 || age <= 0 {
		return 1
	}
	periods := math.Floor(age.Hours() / 24 / float64(periodDays))
	return math.Pow(1-float64(percent)/100, periods)
}

// RecencyScore maps time since the last engagement to 0–100 by tier: the
// first tier (by WithinDays) whose window still covers it.
func RecencyScore(tiers models.RecencyTiers, since time.Duration) int {
	for _, t := range tiers {
		if since <= time.Duration(t.WithinDays)*24*time.Hour {
			return t.Score
		}
	}
	return 0
}

// BandFor is the band a total falls in under the model's style.
func BandFor(m Model, total int) string {
	if m.BandStyle == models.BandStyleGrades {
		switch {
		case total >= m.GradeA:
			return "a"
		case total >= m.GradeB:
			return "b"
		case total >= m.GradeC:
			return "c"
		}
		return "d"
	}
	switch {
	case total >= m.Hot:
		return "hot"
	case total >= m.Sql:
		return "sql"
	case total >= m.Mql:
		return "mql"
	case total >= m.Warm:
		return "warm"
	}
	return "cold"
}

// Compute scores a Lead. Pure: no database access.
func Compute(m Model, lead *models.Lead, s Signals, now time.Time) Result {
	created := lead.CreatedAt
	if created.IsZero() {
		created = now
	}
	lastEngaged := LastEngagement(created, s.Engagements)
	since := now.Sub(lastEngaged)
	if since < 0 {
		since = 0
	}

	parts := map[models.LeadScoreCategory]*Part{}
	for _, cat := range criteriaParts {
		parts[cat] = &Part{Category: cat, Full: m.FullPoints[cat], Weight: m.Weights[cat], Items: []Item{}}
	}
	track := map[models.LeadScoreTrack]float64{}

	for _, cr := range m.Criteria {
		spec, ok := models.LeadScoringFields[cr.Field]
		if !ok {
			continue // unknown fields never match
		}
		p, ok := parts[cr.Category]
		if !ok {
			continue
		}
		count, points := evaluate(m, cr, spec, lead, s, since, now)
		if count == 0 {
			continue
		}
		p.Points += points
		track[cr.Track] += points
		p.Items = append(p.Items, Item{
			ID: cr.ID, Name: cr.Name, Field: cr.Field, MatchValue: cr.MatchValue, Weight: cr.Weight,
			Track: cr.Track, Count: count, Points: round1(points),
		})
	}

	result := Result{LastEngagedAt: lastEngaged, DaysSinceEngaged: int(since.Hours() / 24)}
	for _, cat := range criteriaParts {
		p := parts[cat]
		if p.Full > 0 {
			p.Score = clamp(int(math.Round(p.Points/float64(p.Full)*100)), 0, 100)
		}
		p.Points = round1(p.Points)
		p.Weighted = float64(p.Score*p.Weight) / 100
		result.Parts = append(result.Parts, *p)
		result.Exact += p.Weighted
	}
	recency := Part{
		Category: models.LeadScoreRecency, Score: RecencyScore(m.RecencyTiers, since),
		Weight: m.Weights[models.LeadScoreRecency], Full: 100, Items: []Item{},
	}
	recency.Points = float64(recency.Score)
	recency.Weighted = float64(recency.Score*recency.Weight) / 100
	result.Parts = append(result.Parts, recency)
	result.Exact += recency.Weighted

	result.Exact = math.Round(result.Exact*100) / 100
	result.Total = clamp(int(math.Round(result.Exact)), 0, 100)
	result.Band = BandFor(m, result.Total)
	result.MarketingScore = clamp(int(math.Round(track[models.LeadScoreTrackMarketing])), 0, 100)
	result.SalesScore = clamp(int(math.Round(track[models.LeadScoreTrackSales])), 0, 100)
	return result
}

// evaluate returns how many times a criterion matched (0 = no match) and
// the points it adds.
func evaluate(m Model, cr models.LeadScoringCriterion, spec models.LeadScoringFieldSpec, lead *models.Lead, s Signals, since time.Duration, now time.Time) (int, float64) {
	switch spec.Threshold {
	case models.ThresholdOccurrences:
		var times []time.Time
		for _, e := range s.Engagements {
			if (spec.ActivityType != "" && e.Kind == "activity" && e.Type == string(spec.ActivityType)) ||
				(cr.Field == "event" && e.Kind == "event" && e.Type == cr.MatchValue) {
				times = append(times, e.At)
			}
		}
		if len(times) == 0 {
			return 0, 0
		}
		if cr.Threshold >= 1 {
			if len(times) < cr.Threshold {
				return 0, 0
			}
			return len(times), float64(cr.Weight)
		}
		points := 0.0
		for _, at := range times {
			points += float64(cr.Weight) * DecayFactor(now.Sub(at), m.DecayPercent, m.DecayPeriodDays)
		}
		return len(times), points
	case models.ThresholdDays:
		if since >= time.Duration(cr.Threshold)*24*time.Hour {
			return 1, float64(cr.Weight)
		}
		return 0, 0
	case models.ThresholdPeople:
		if s.CompanyLeadCount >= cr.Threshold {
			return s.CompanyLeadCount, float64(cr.Weight)
		}
		return 0, 0
	}
	if matches(cr, lead, s) {
		return 1, float64(cr.Weight)
	}
	return 0, 0
}

// personalEmailDomains are free-mail domains: a lead on one is likely
// personal use rather than a company buyer.
var personalEmailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "hotmail.com": true, "outlook.com": true, "live.com": true,
	"yahoo.com": true, "yahoo.co.th": true, "icloud.com": true, "me.com": true, "aol.com": true, "proton.me": true, "protonmail.com": true,
}

// IsPersonalEmail reports whether an email is on a free-mail domain.
func IsPersonalEmail(email string) bool {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	return personalEmailDomains[strings.ToLower(strings.TrimSpace(email[at+1:]))]
}

func eqFold(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func matches(cr models.LeadScoringCriterion, lead *models.Lead, s Signals) bool {
	switch cr.Field {
	case "source":
		return string(lead.Source) == cr.MatchValue
	case "has_company_name":
		return lead.CompanyID != nil
	case "has_phone":
		return strings.TrimSpace(lead.Phone) != ""
	case "has_email":
		return strings.TrimSpace(lead.Email) != ""
	case "personal_email":
		return IsPersonalEmail(lead.Email)
	case "company_industry":
		return s.Company != nil && eqFold(s.Company.Industry, cr.MatchValue)
	case "company_size":
		return s.Company != nil && s.Company.Size == cr.MatchValue
	case "company_revenue":
		return s.Company != nil && s.Company.RevenueSize == cr.MatchValue
	case "business_unit":
		return lead.BusinessUnit != nil && string(*lead.BusinessUnit) == cr.MatchValue
	case "job_title":
		// Contains, so "CTO" also matches "CTO & Co-founder".
		want := strings.ToLower(strings.TrimSpace(cr.MatchValue))
		return want != "" && strings.Contains(strings.ToLower(lead.JobTitle), want)
	case "decision_maker":
		return lead.IsDecisionMaker
	case "location":
		return eqFold(lead.Location, cr.MatchValue)
	case "budget_identified":
		return lead.BudgetIdentified
	case "status":
		return string(lead.Status) == cr.MatchValue
	case "has_tag":
		for _, tag := range lead.Tags {
			if eqFold(tag, cr.MatchValue) {
				return true
			}
		}
		return false
	case "has_interest_item":
		return lead.BusinessUnitItem != nil && strings.TrimSpace(*lead.BusinessUnitItem) != ""
	}
	return false
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Classification is the 3-way bucket kept for older consumers: "sql" for a
// manual Sales Ready mark or a sales band (sql/hot, a/b), "mql" for the mql
// band (c), else "none".
func Classification(band string, salesReady bool) string {
	switch {
	case salesReady, band == "sql", band == "hot", band == "a", band == "b":
		return string(models.LeadClassificationSQL)
	case band == "mql", band == "c":
		return string(models.LeadClassificationMQL)
	}
	return string(models.LeadClassificationNone)
}

// Apply writes a Result onto the Lead in memory.
func Apply(lead *models.Lead, r Result) {
	lead.Score = r.Total
	lead.ScoreFit = r.PartScore(models.LeadScoreFit)
	lead.ScoreBehavior = r.PartScore(models.LeadScoreBehavior)
	lead.ScoreIntent = r.PartScore(models.LeadScoreIntent)
	lead.ScoreRecency = r.PartScore(models.LeadScoreRecency)
	lead.ScoreBand = r.Band
	lead.MarketingScore = r.MarketingScore
	lead.SalesScore = r.SalesScore
	engaged := r.LastEngagedAt
	lead.LastEngagedAt = &engaged
	lead.Classification = Classification(r.Band, lead.SalesReady)
}

// Score loads everything a Lead's score needs, computes it and applies it in
// memory — the caller saves the Lead. Works for an unsaved Lead (ID 0).
func Score(db *gorm.DB, lead *models.Lead, now time.Time) (Result, error) {
	m, err := LoadModel(db)
	if err != nil {
		return Result{}, err
	}
	s, err := LoadSignals(db, lead)
	if err != nil {
		return Result{}, err
	}
	r := Compute(m, lead, s, now)
	Apply(lead, r)
	return r, nil
}

// LoadSignals reads one Lead's Company, engagements and company lead count.
func LoadSignals(db *gorm.DB, lead *models.Lead) (Signals, error) {
	all, err := loadSignals(db, []*models.Lead{lead})
	if err != nil {
		return Signals{}, err
	}
	return all[lead], nil
}

func loadSignals(db *gorm.DB, leads []*models.Lead) (map[*models.Lead]Signals, error) {
	ids, companyIDs := []uint{}, []uint{}
	for _, l := range leads {
		if l.ID != 0 {
			ids = append(ids, l.ID)
		}
		if l.CompanyID != nil {
			companyIDs = append(companyIDs, *l.CompanyID)
		}
	}

	companies := map[uint]*models.Company{}
	companyCounts := map[uint]int{}
	if len(companyIDs) > 0 {
		var rows []models.Company
		if err := db.Unscoped().Where("id IN ?", companyIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for i := range rows {
			companies[rows[i].ID] = &rows[i]
		}
		var counts []struct {
			CompanyID uint
			N         int
		}
		if err := db.Model(&models.Lead{}).Select("company_id, COUNT(*) AS n").
			Where("company_id IN ?", companyIDs).Group("company_id").Scan(&counts).Error; err != nil {
			return nil, err
		}
		for _, c := range counts {
			companyCounts[c.CompanyID] = c.N
		}
	}

	engagements := map[uint][]Engagement{}
	if len(ids) > 0 {
		var acts []struct {
			RelatedID uint
			Type      string
			CreatedAt time.Time
		}
		if err := db.Model(&models.Activity{}).Select("related_id, type, created_at").
			Where("related_type = ? AND related_id IN ? AND type IN ?", models.RelatedTypeLead, ids, engagementActivityTypes).
			Scan(&acts).Error; err != nil {
			return nil, err
		}
		for _, a := range acts {
			engagements[a.RelatedID] = append(engagements[a.RelatedID], Engagement{Kind: "activity", Type: a.Type, At: a.CreatedAt})
		}
		var events []models.LeadEvent
		if err := db.Select("lead_id, type, occurred_at").Where("lead_id IN ?", ids).Find(&events).Error; err != nil {
			return nil, err
		}
		for _, e := range events {
			engagements[e.LeadID] = append(engagements[e.LeadID], Engagement{Kind: "event", Type: string(e.Type), At: e.OccurredAt})
		}
	}

	out := map[*models.Lead]Signals{}
	for _, l := range leads {
		s := Signals{Engagements: engagements[l.ID]}
		if l.CompanyID != nil {
			s.Company = companies[*l.CompanyID]
			s.CompanyLeadCount = companyCounts[*l.CompanyID]
			if l.ID == 0 {
				s.CompanyLeadCount++ // this unsaved Lead is one more
			}
		}
		out[l] = s
	}
	return out, nil
}

// scoreColumns are the columns a refresh writes. UpdateColumns leaves
// updated_at alone: a recompute isn't an edit of the Lead.
func scoreColumns(l *models.Lead) map[string]interface{} {
	return map[string]interface{}{
		"score": l.Score, "score_fit": l.ScoreFit, "score_behavior": l.ScoreBehavior,
		"score_intent": l.ScoreIntent, "score_recency": l.ScoreRecency, "score_band": l.ScoreBand,
		"marketing_score": l.MarketingScore, "sales_score": l.SalesScore,
		"classification": l.Classification, "last_engaged_at": l.LastEngagedAt,
	}
}

func sameScore(a, b *models.Lead) bool {
	sameTime := (a.LastEngagedAt == nil) == (b.LastEngagedAt == nil) &&
		(a.LastEngagedAt == nil || a.LastEngagedAt.Equal(*b.LastEngagedAt))
	return a.Score == b.Score && a.ScoreFit == b.ScoreFit && a.ScoreBehavior == b.ScoreBehavior &&
		a.ScoreIntent == b.ScoreIntent && a.ScoreRecency == b.ScoreRecency && a.ScoreBand == b.ScoreBand &&
		a.MarketingScore == b.MarketingScore && a.SalesScore == b.SalesScore &&
		a.Classification == b.Classification && sameTime
}

// RefreshWhere recomputes and saves the score of every Lead matching the
// scope (nil = every not-yet-converted Lead), in batches. Returns how many
// Leads changed.
func RefreshWhere(db *gorm.DB, scope func(*gorm.DB) *gorm.DB, now time.Time) (int, error) {
	m, err := LoadModel(db)
	if err != nil {
		return 0, err
	}
	q := db.Model(&models.Lead{})
	if scope != nil {
		q = scope(q)
	} else {
		q = q.Where("converted_deal_id IS NULL")
	}
	changed := 0
	var batch []models.Lead
	err = q.FindInBatches(&batch, 500, func(_ *gorm.DB, _ int) error {
		ptrs := make([]*models.Lead, len(batch))
		for i := range batch {
			ptrs[i] = &batch[i]
		}
		signals, err := loadSignals(db, ptrs)
		if err != nil {
			return err
		}
		for _, lead := range ptrs {
			before := *lead
			Apply(lead, Compute(m, lead, signals[lead], now))
			if sameScore(&before, lead) {
				continue
			}
			if err := db.Model(&models.Lead{}).Where("id = ?", lead.ID).UpdateColumns(scoreColumns(lead)).Error; err != nil {
				return err
			}
			changed++
		}
		return nil
	}).Error
	return changed, err
}

// RefreshAll recomputes every not-yet-converted Lead — after a criteria or
// model change, and daily for Recency and decay. A converted Lead keeps the
// score it had when it became a Deal.
func RefreshAll(db *gorm.DB, now time.Time) (int, error) {
	return RefreshWhere(db, nil, now)
}

// RefreshIDs recomputes the given Leads.
func RefreshIDs(db *gorm.DB, ids []uint, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := RefreshWhere(db, func(q *gorm.DB) *gorm.DB { return q.Where("id IN ?", ids) }, now)
	return err
}

// RefreshCompany recomputes the open Leads of one Company (its details, or
// how many Leads it has, changed).
func RefreshCompany(db *gorm.DB, companyID uint, now time.Time) error {
	_, err := RefreshWhere(db, func(q *gorm.DB) *gorm.DB {
		return q.Where("company_id = ? AND converted_deal_id IS NULL", companyID)
	}, now)
	return err
}
