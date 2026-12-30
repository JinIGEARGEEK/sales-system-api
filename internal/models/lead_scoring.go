package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// LeadScoringCriterion is an Admin-configurable rule that adds points to one
// part of a Lead's score (FR-CRM-006; formula in internal/scoring). Field
// picks what is checked (LeadScoringFields); MatchValue is what it's
// compared against where the field needs one; Threshold is the field's
// number (see LeadScoringFieldSpec.Threshold); Category is which part the
// points go to (fixed by the field for most fields); Track tags the points
// as Marketing or Sales engagement for the separate Marketing/Sales scores.
type LeadScoringCriterion struct {
	AuditedModel
	Name       string `gorm:"not null;uniqueIndex" json:"name"`
	Field      string `gorm:"not null" json:"field"`
	MatchValue string `json:"match_value"`
	// Weight is the criterion's points (negative allowed: a penalty).
	Weight    int               `gorm:"not null;default:0" json:"weight"`
	Threshold int               `gorm:"not null;default:0" json:"threshold"`
	Category  LeadScoreCategory `gorm:"type:varchar(16);not null;default:''" json:"category"`
	Track     LeadScoreTrack    `gorm:"type:varchar(16);not null;default:''" json:"track"`
	IsActive  bool              `gorm:"not null;default:true;index" json:"is_active"`
}

func (LeadScoringCriterion) TableName() string { return "lead_scoring_criteria" }

// AfterFind fills an empty Category (rows saved before it was stored) from
// the field's default.
func (c *LeadScoringCriterion) AfterFind(*gorm.DB) error {
	if c.Category == "" {
		c.Category = LeadScoringFields[c.Field].Categories[0]
	}
	return nil
}

// LeadScoreCategory is one of the four parts of a Lead's score.
type LeadScoreCategory string

const (
	LeadScoreFit      LeadScoreCategory = "fit"
	LeadScoreBehavior LeadScoreCategory = "behavior"
	LeadScoreIntent   LeadScoreCategory = "intent"
	LeadScoreRecency  LeadScoreCategory = "recency"
)

// LeadScoreTrack splits engagement points into the Marketing Score
// (content/email engagement) and the Sales Score (buying actions).
type LeadScoreTrack string

const (
	LeadScoreTrackNone      LeadScoreTrack = ""
	LeadScoreTrackMarketing LeadScoreTrack = "marketing"
	LeadScoreTrackSales     LeadScoreTrack = "sales"
)

func IsValidLeadScoreTrack(t LeadScoreTrack) bool {
	return t == LeadScoreTrackNone || t == LeadScoreTrackMarketing || t == LeadScoreTrackSales
}

// ThresholdKind says what a field's Threshold means.
type ThresholdKind string

const (
	ThresholdNone ThresholdKind = ""
	// ThresholdOccurrences: 0 = points for every occurrence (decayed by
	// age); N ≥ 1 = points once, when it happened at least N times.
	ThresholdOccurrences ThresholdKind = "occurrences"
	// ThresholdDays: matches when the last engagement is at least N days ago.
	ThresholdDays ThresholdKind = "days"
	// ThresholdPeople: matches when at least N Leads share the Lead's Company.
	ThresholdPeople ThresholdKind = "people"
)

// LeadScoringFieldSpec describes one Field a criterion can check.
type LeadScoringFieldSpec struct {
	// Categories the criterion may be put in; the first is the default.
	Categories []LeadScoreCategory
	// NeedsMatchValue: compared against MatchValue (a source, status, tag,
	// event type, ...); otherwise MatchValue is unused and cleared.
	NeedsMatchValue bool
	Threshold       ThresholdKind
	// MinThreshold is the smallest valid Threshold for this field.
	MinThreshold int
	// ActivityType, for the logged-activity fields.
	ActivityType ActivityType
	// DefaultTrack when the criterion doesn't set one (event: by event type).
	DefaultTrack LeadScoreTrack
}

var (
	fitOnly      = []LeadScoreCategory{LeadScoreFit}
	behaviorOnly = []LeadScoreCategory{LeadScoreBehavior}
	intentOnly   = []LeadScoreCategory{LeadScoreIntent}
)

// LeadScoringFields is the closed set of criterion Fields. Create/Update
// reject any other Field, or a Category the field doesn't allow.
// "has_company_name" checks Lead.CompanyID: the key predates the switch to
// a Company FK and is kept so existing rows keep matching.
var LeadScoringFields = map[string]LeadScoringFieldSpec{
	// Fit, who the lead is.
	"source":            {Categories: fitOnly, NeedsMatchValue: true},
	"has_company_name":  {Categories: fitOnly},
	"has_phone":         {Categories: fitOnly},
	"has_email":         {Categories: fitOnly},
	"personal_email":    {Categories: fitOnly},
	"company_industry":  {Categories: fitOnly, NeedsMatchValue: true},
	"company_size":      {Categories: fitOnly, NeedsMatchValue: true},
	"company_revenue":   {Categories: fitOnly, NeedsMatchValue: true},
	"business_unit":     {Categories: fitOnly, NeedsMatchValue: true},
	"job_title":         {Categories: fitOnly, NeedsMatchValue: true},
	"decision_maker":    {Categories: fitOnly},
	"location":          {Categories: fitOnly, NeedsMatchValue: true},
	"budget_identified": {Categories: fitOnly},
	// Behavior: what they (and we) did.
	"activity_call":    {Categories: behaviorOnly, Threshold: ThresholdOccurrences, ActivityType: ActivityTypeCall, DefaultTrack: LeadScoreTrackSales},
	"activity_email":   {Categories: behaviorOnly, Threshold: ThresholdOccurrences, ActivityType: ActivityTypeEmail, DefaultTrack: LeadScoreTrackSales},
	"activity_meeting": {Categories: behaviorOnly, Threshold: ThresholdOccurrences, ActivityType: ActivityTypeMeeting, DefaultTrack: LeadScoreTrackSales},
	"activity_line":    {Categories: behaviorOnly, Threshold: ThresholdOccurrences, ActivityType: ActivityTypeLine, DefaultTrack: LeadScoreTrackSales},
	"event":            {Categories: []LeadScoreCategory{LeadScoreBehavior, LeadScoreIntent}, NeedsMatchValue: true, Threshold: ThresholdOccurrences},
	"no_activity_days": {Categories: behaviorOnly, Threshold: ThresholdDays, MinThreshold: 1},
	// Intent: buying signals.
	"status":             {Categories: intentOnly, NeedsMatchValue: true, DefaultTrack: LeadScoreTrackSales},
	"has_interest_item":  {Categories: intentOnly, DefaultTrack: LeadScoreTrackSales},
	"company_lead_count": {Categories: intentOnly, Threshold: ThresholdPeople, MinThreshold: 2, DefaultTrack: LeadScoreTrackSales},
	"has_tag":            {Categories: []LeadScoreCategory{LeadScoreIntent, LeadScoreFit, LeadScoreBehavior}, NeedsMatchValue: true},
}

// DefaultTrackFor is the Track a criterion gets when it doesn't set one.
func DefaultTrackFor(field, matchValue string) LeadScoreTrack {
	if field == "event" {
		return LeadEventTypes[LeadEventType(matchValue)].Track
	}
	return LeadScoringFields[field].DefaultTrack
}

// ── Lead events ─────────────────────────────────────────────────────

// LeadEventType is a marketing/buying signal recorded against a Lead:
// logged by hand from the Lead page, or sent in by a website/marketing tool
// through the Open API (POST /open/leads/:id/events). The CRM tracks no
// web or email activity itself; these are how those signals get in.
type LeadEventType string

// LeadEventTypeSpec: Track is the default Marketing/Sales split; Negative
// events (unsubscribe, bounced email) don't count as engagement for Recency.
type LeadEventTypeSpec struct {
	Track    LeadScoreTrack
	Negative bool
}

var LeadEventTypes = map[LeadEventType]LeadEventTypeSpec{
	"email_open":                 {Track: LeadScoreTrackMarketing},
	"email_click":                {Track: LeadScoreTrackMarketing},
	"website_visit":              {Track: LeadScoreTrackMarketing},
	"case_study_download":        {Track: LeadScoreTrackMarketing},
	"whitepaper_download":        {Track: LeadScoreTrackMarketing},
	"webinar_attended":           {Track: LeadScoreTrackMarketing},
	"pricing_page_visit":         {Track: LeadScoreTrackSales},
	"demo_request":               {Track: LeadScoreTrackSales},
	"contact_sales":              {Track: LeadScoreTrackSales},
	"trial_signup":               {Track: LeadScoreTrackSales},
	"enterprise_plan_view":       {Track: LeadScoreTrackSales},
	"competitor_comparison_view": {Track: LeadScoreTrackSales},
	"integration_docs_view":      {Track: LeadScoreTrackSales},
	"product_category_search":    {Track: LeadScoreTrackSales},
	"unsubscribe":                {Track: LeadScoreTrackMarketing, Negative: true},
	"email_bounced":              {Track: LeadScoreTrackMarketing, Negative: true},
}

// LeadEvent is one recorded signal. Hard-deleted, like Activity.
type LeadEvent struct {
	ID         uint          `gorm:"primaryKey" json:"id"`
	LeadID     uint          `gorm:"not null;index" json:"lead_id"`
	Type       LeadEventType `gorm:"type:varchar(48);not null;index" json:"type"`
	Note       string        `json:"note"`
	OccurredAt time.Time     `gorm:"not null;index" json:"occurred_at"`
	// Source: "manual" (logged in the app) or "api" (Open API).
	Source      string    `gorm:"type:varchar(16);not null;default:'manual'" json:"source"`
	CreatedByID *uint     `json:"created_by_id"`
	CreatedAt   time.Time `json:"created_at"`
}

func (LeadEvent) TableName() string { return "lead_events" }

// ── Model settings stored on AppSettings ───────────────────────────

// RecencyTier: a Lead whose last engagement is within WithinDays days gets
// Score (0–100) for Recency. Tiers are kept sorted by WithinDays; past the
// last tier Recency is 0.
type RecencyTier struct {
	WithinDays int `json:"within_days"`
	Score      int `json:"score"`
}

// RecencyTiers is []RecencyTier stored as jsonb.
type RecencyTiers []RecencyTier

func (r RecencyTiers) Value() (driver.Value, error) {
	if r == nil {
		return "[]", nil
	}
	return json.Marshal(r)
}

func (r *RecencyTiers) Scan(value interface{}) error {
	if value == nil {
		*r = RecencyTiers{}
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		s, ok := value.(string)
		if !ok {
			return errors.New("RecencyTiers: unsupported scan type")
		}
		bytes = []byte(s)
	}
	return json.Unmarshal(bytes, r)
}

// DefaultRecencyTiers: within 24h 100, 7 days 75, 30 days 50, 60 days 25.
var DefaultRecencyTiers = RecencyTiers{{1, 100}, {7, 75}, {30, 50}, {60, 25}}

// Lead score bands (Lead.ScoreBand). BandStyle "stages" uses Cold … Hot;
// "grades" uses A–D.
const (
	BandStyleStages = "stages"
	BandStyleGrades = "grades"
)

// DefaultLeadScoringCriteria is seeded on first run: a starting point an
// Admin is expected to tune (the B2B benchmark this feature was specified
// from), not a fixed business rule. On an existing install,
// seedLeadScoringCriteria adds a category's rows only when that category has
// none yet. Points are raw: each part is normalized against its "full
// points" setting (Fit 75, Behavior 100, Intent 60) before weighting.
var DefaultLeadScoringCriteria = []LeadScoringCriterion{
	// Fit
	{Name: "Industry matches ICP", Field: "company_industry", MatchValue: "Technology", Weight: 15},
	{Name: "Ideal company size", Field: "company_size", MatchValue: "51-200 คน", Weight: 10},
	{Name: "Decision maker", Field: "decision_maker", Weight: 20},
	{Name: "In target market", Field: "location", MatchValue: "Thailand", Weight: 10},
	{Name: "Budget identified", Field: "budget_identified", Weight: 20},
	{Name: "Competitor customer", Field: "has_tag", MatchValue: "competitor-customer", Category: LeadScoreFit, Weight: 10},
	{Name: "Student / personal email", Field: "personal_email", Weight: -20},
	// Behavior
	{Name: "Opened email", Field: "event", MatchValue: "email_open", Weight: 2},
	{Name: "Clicked email", Field: "event", MatchValue: "email_click", Weight: 5},
	{Name: "Visited website", Field: "event", MatchValue: "website_visit", Weight: 3},
	{Name: "Visited pricing page", Field: "event", MatchValue: "pricing_page_visit", Weight: 15},
	{Name: "Downloaded case study", Field: "event", MatchValue: "case_study_download", Weight: 15},
	{Name: "Downloaded whitepaper", Field: "event", MatchValue: "whitepaper_download", Weight: 10},
	{Name: "Attended webinar", Field: "event", MatchValue: "webinar_attended", Weight: 20},
	{Name: "Requested demo", Field: "event", MatchValue: "demo_request", Weight: 40},
	{Name: "Contacted sales", Field: "event", MatchValue: "contact_sales", Weight: 50},
	{Name: "Free trial signup", Field: "event", MatchValue: "trial_signup", Weight: 50},
	{Name: "Call logged", Field: "activity_call", Weight: 5},
	{Name: "Meeting held", Field: "activity_meeting", Weight: 20},
	{Name: "LINE chat logged", Field: "activity_line", Weight: 5},
	{Name: "No activity for 30 days", Field: "no_activity_days", Threshold: 30, Weight: -20},
	{Name: "Unsubscribed", Field: "event", MatchValue: "unsubscribe", Threshold: 1, Weight: -50},
	{Name: "Fake / bounced email", Field: "event", MatchValue: "email_bounced", Threshold: 1, Weight: -100},
	// Intent
	{Name: "Multiple pricing page visits", Field: "event", MatchValue: "pricing_page_visit", Category: LeadScoreIntent, Threshold: 2, Weight: 20},
	{Name: "Viewed competitor comparison", Field: "event", MatchValue: "competitor_comparison_view", Category: LeadScoreIntent, Threshold: 1, Weight: 20},
	{Name: "Searched product category", Field: "event", MatchValue: "product_category_search", Category: LeadScoreIntent, Threshold: 1, Weight: 15},
	{Name: "Reviewed integration docs", Field: "event", MatchValue: "integration_docs_view", Category: LeadScoreIntent, Threshold: 1, Weight: 15},
	{Name: "Multiple people from the same company", Field: "company_lead_count", Threshold: 2, Weight: 30},
	{Name: "Viewed enterprise plan", Field: "event", MatchValue: "enterprise_plan_view", Category: LeadScoreIntent, Threshold: 1, Weight: 30},
}

// Normalize fills a criterion's defaults (Category, Track, IsActive for a
// seed): used by the seed and by Create.
func (c *LeadScoringCriterion) Normalize() {
	if c.Category == "" {
		if spec, ok := LeadScoringFields[c.Field]; ok {
			c.Category = spec.Categories[0]
		}
	}
	if c.Track == "" {
		c.Track = DefaultTrackFor(c.Field, c.MatchValue)
	}
}
