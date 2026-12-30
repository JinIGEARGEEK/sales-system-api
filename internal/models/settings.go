package models

import "time"

// AppSettings is a singleton row (always ID=1) holding Admin-configurable,
// app-wide settings that don't warrant their own table: starting with the
// quarterly sales quota used by dashboard.go's pipeline_coverage_ratio
// (previously the hardcoded `quarterlySalesTarget` const, FR-CRM-058), and
// now also the annual revenue goal used by dashboard.go's
// annual_revenue_progress_ratio (FR-CRM-091). Unlike PipelineStage/
// LeadSourceOption (row-per-option config), this is a key-value-style
// singleton: exactly one row ever exists, seeded on first run the same way
// seedInitialAdmin/seedPipelineConfig seed their tables in main.go.
//
// UpdatedAt is GORM's usual auto-managed-by-field-name column (no tag
// needed): surfaced in the API response so the Admin config UI can show
// "last updated" next to the quota/goal fields. Since neither figure resets
// itself automatically (the annual goal in particular has no per-year
// value; see FR-CRM-091's note on manual year rollover), a visible
// staleness hint is the cheapest guard against a stale number quietly
// surviving into a new year unnoticed.
type AppSettings struct {
	ID                   uint  `gorm:"primaryKey" json:"id"`
	QuarterlySalesTarget int64 `gorm:"not null;default:3000000" json:"quarterly_sales_target"`
	AnnualRevenueGoal    int64 `gorm:"not null;default:12000000" json:"annual_revenue_goal"`
	// LeadScoringMqlThreshold: FR-CRM-007: the MQL band's lower bound (see
	// the lead score model below). Lives here rather than a new
	// singleton table since it's one more Admin-tunable number, same shape as
	// the two fields above.
	LeadScoringMqlThreshold int `gorm:"not null;default:50" json:"lead_scoring_mql_threshold"`
	// Lead score model (internal/scoring). Weights (percent of the final
	// score) must sum to 100. FullPoints is how many raw criteria points
	// make a part 100/100. RecencyTiers map days since the last engagement
	// to a 0–100 Recency score. Decay: engagement points lose DecayPercent
	// every DecayPeriodDays of age. BandStyle picks Cold/Warm/MQL/SQL/Hot
	// ("stages", thresholds Warm/LeadScoringMqlThreshold/SQL/Hot) or A–D
	// ("grades", thresholds C/B/A). Written by PUT /admin/lead-scoring-model.
	LeadScoreFitWeight          int          `gorm:"not null;default:40" json:"lead_score_fit_weight"`
	LeadScoreBehaviorWeight     int          `gorm:"not null;default:35" json:"lead_score_behavior_weight"`
	LeadScoreIntentWeight       int          `gorm:"not null;default:15" json:"lead_score_intent_weight"`
	LeadScoreRecencyWeight      int          `gorm:"not null;default:10" json:"lead_score_recency_weight"`
	LeadScoreFitFullPoints      int          `gorm:"not null;default:75" json:"lead_score_fit_full_points"`
	LeadScoreBehaviorFullPoints int          `gorm:"not null;default:100" json:"lead_score_behavior_full_points"`
	LeadScoreIntentFullPoints   int          `gorm:"not null;default:60" json:"lead_score_intent_full_points"`
	LeadScoreRecencyTiers       RecencyTiers `gorm:"type:jsonb;not null;default:'[{\"within_days\":1,\"score\":100},{\"within_days\":7,\"score\":75},{\"within_days\":30,\"score\":50},{\"within_days\":60,\"score\":25}]'" json:"lead_score_recency_tiers"`
	LeadScoreDecayPercent       int          `gorm:"not null;default:10" json:"lead_score_decay_percent"`
	LeadScoreDecayPeriodDays    int          `gorm:"not null;default:30" json:"lead_score_decay_period_days"`
	LeadScoreBandStyle          string       `gorm:"type:varchar(16);not null;default:'stages'" json:"lead_score_band_style"`
	LeadScoreWarmThreshold      int          `gorm:"not null;default:30" json:"lead_score_warm_threshold"`
	LeadScoreSqlThreshold       int          `gorm:"not null;default:70" json:"lead_score_sql_threshold"`
	LeadScoreHotThreshold       int          `gorm:"not null;default:85" json:"lead_score_hot_threshold"`
	LeadScoreGradeCThreshold    int          `gorm:"not null;default:40" json:"lead_score_grade_c_threshold"`
	LeadScoreGradeBThreshold    int          `gorm:"not null;default:60" json:"lead_score_grade_b_threshold"`
	LeadScoreGradeAThreshold    int          `gorm:"not null;default:80" json:"lead_score_grade_a_threshold"`
	// RequireSignedContractBeforeWon: FR-CRM-045: "configurable, not
	// hard-enforced by default," so it defaults false. When true,
	// DealHandler blocks a Deal from moving into Won (via Create, Update, or
	// UpdateStage) unless it already has at least one Contract with
	// status Signed.
	RequireSignedContractBeforeWon bool `gorm:"not null;default:false" json:"require_signed_contract_before_won"`
	// WeeklyDigestEnabled: the Monday-morning Overview Pipeline summary to
	// Admins and Sales Managers (internal/notifier/weekly_digest.go). On by
	// default; it goes to the bell, and by email too when SMTP is configured.
	WeeklyDigestEnabled bool `gorm:"not null;default:true" json:"weekly_digest_enabled"`
	// CampaignMaxTargets: the most people one campaign run may create tasks
	// for (POST /campaigns/:id/tasks, 422 above it). Admin-set, 1 to
	// MaxCampaignTargetsLimit; 200 by default (2026-12-05; was fixed at 200).
	CampaignMaxTargets int `gorm:"not null;default:200" json:"campaign_max_targets"`
	// LastWeeklyDigestAt, when the digest last went out; server-set only,
	// so a restart mid-Monday can't send the same week twice.
	LastWeeklyDigestAt *time.Time `json:"last_weekly_digest_at"`
	// LastResultsReminderAt, when Marketing was last reminded of the posts
	// without results (once a week, internal/notifier/content_reminders.go).
	LastResultsReminderAt *time.Time `json:"-"`
	UpdatedAt             time.Time  `json:"updated_at"`
	// SMTPConfigured: read-only, derived from config.Config.SMTPHost at
	// request time (SettingsHandler.Get/Update set it), never persisted
	// (gorm:"-"). Task due-date email reminders (internal/notifier,
	// internal/utils/mailer.go) silently no-op with only a server-side log
	// line when SMTP_HOST is unset; this is the only place an Admin can see
	// that from the app itself, closing a "why aren't reminder emails
	// arriving" gap with zero visibility before this.
	SMTPConfigured bool `gorm:"-" json:"smtp_configured"`
	// CompanyProfile: our own company's letterhead details, printed on the
	// Quote PDF (FR-CRM-042). Embedded so its columns and JSON keys sit flat
	// on this row/response (company_name, company_tax_id, …).
	CompanyProfile `gorm:"embedded"`
}

// CompanyProfile is the seller block of a customer-facing document: who the
// quote is from. Every field is optional free text (blank by default) and
// simply left off the PDF while blank; an Admin fills them in under
// Settings. Strings only, so SettingsHandler.Update can tell whether
// anything changed with a plain !=.
type CompanyProfile struct {
	// CompanyName is the registered name as it should print (usually Thai,
	// e.g. "บริษัท ตัวอย่าง จำกัด"); CompanyNameEn an optional English line
	// under it.
	CompanyName   string `gorm:"not null;default:''" json:"company_name"`
	CompanyNameEn string `gorm:"not null;default:''" json:"company_name_en"`
	// CompanyAddress is the full registered address, postal code included.
	CompanyAddress string `gorm:"not null;default:''" json:"company_address"`
	// CompanyTaxID is stored normalized (utils.NormalizeTaxID);
	// CompanyBranchCode is five digits ("00000" = head office) or blank.
	CompanyTaxID      string `gorm:"not null;default:''" json:"company_tax_id"`
	CompanyBranchCode string `gorm:"type:varchar(5);not null;default:''" json:"company_branch_code"`
	CompanyPhone      string `gorm:"not null;default:''" json:"company_phone"`
	CompanyEmail      string `gorm:"not null;default:''" json:"company_email"`
	CompanyWebsite    string `gorm:"not null;default:''" json:"company_website"`
	// QuoteTerms are standard terms & conditions printed on every Quote PDF
	// below the quote's own Notes (which stay per-quote).
	QuoteTerms string `gorm:"not null;default:''" json:"quote_terms"`
}

func (AppSettings) TableName() string { return "app_settings" }

// MinCampaignTargetsLimit and MaxCampaignTargetsLimit bound
// AppSettings.CampaignMaxTargets: one run creates one task per target in a
// single transaction.
const (
	MinCampaignTargetsLimit = 1
	MaxCampaignTargetsLimit = 5000
)

// DefaultAppSettings is the seed row inserted on first run if app_settings is
// empty: mirrors DefaultPipelineStages/DefaultLeadSourceOptions.
var DefaultAppSettings = AppSettings{
	ID:                             1,
	QuarterlySalesTarget:           3000000,
	AnnualRevenueGoal:              12000000,
	LeadScoringMqlThreshold:        50,
	CampaignMaxTargets:             200,
	LeadScoreFitWeight:             40,
	LeadScoreBehaviorWeight:        35,
	LeadScoreIntentWeight:          15,
	LeadScoreRecencyWeight:         10,
	LeadScoreFitFullPoints:         75,
	LeadScoreBehaviorFullPoints:    100,
	LeadScoreIntentFullPoints:      60,
	LeadScoreRecencyTiers:          DefaultRecencyTiers,
	LeadScoreDecayPercent:          10,
	LeadScoreDecayPeriodDays:       30,
	LeadScoreBandStyle:             BandStyleStages,
	LeadScoreWarmThreshold:         30,
	LeadScoreSqlThreshold:          70,
	LeadScoreHotThreshold:          85,
	LeadScoreGradeCThreshold:       40,
	LeadScoreGradeBThreshold:       60,
	LeadScoreGradeAThreshold:       80,
	RequireSignedContractBeforeWon: false,
	WeeklyDigestEnabled:            true,
}
