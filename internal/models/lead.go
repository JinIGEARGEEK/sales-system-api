package models

import (
	"time"

	"github.com/lib/pq"
)

// LeadStatus is a Lead's status: the name of an active LeadStage (Admin-
// configurable, see LeadStage). The constants below are the seeded defaults
// and the fallbacks used when no stage carries the matching flag.
type LeadStatus string

const (
	LeadStatusNew       LeadStatus = "New"
	LeadStatusContacted LeadStatus = "Contacted"
	LeadStatusQualified LeadStatus = "Qualified"
	// LeadStatusNurturing — no project now, but worth keeping warm for a
	// later one (added 2026-12-03). Seeded as the parked status
	// (LeadStage.IsParkedStage).
	LeadStatusNurturing    LeadStatus = "Nurturing"
	LeadStatusDisqualified LeadStatus = "Disqualified"
)

// LeadDisqualifyReason is why a Lead was disqualified: optional, kept only
// while the Lead sits in the disqualified stage (LeadHandler.Update/
// UpdateStatus clear it once it leaves). A fixed list like LostReason
// (deal.go) rather than an Admin-configurable option table.
type LeadDisqualifyReason string

const (
	LeadDisqualifyNoBudget    LeadDisqualifyReason = "no_budget"
	LeadDisqualifyNoNeed      LeadDisqualifyReason = "no_need"
	LeadDisqualifyNoAuthority LeadDisqualifyReason = "no_authority"
	LeadDisqualifyBadTiming   LeadDisqualifyReason = "bad_timing"
	LeadDisqualifyCompetitor  LeadDisqualifyReason = "competitor"
	LeadDisqualifyUnreachable LeadDisqualifyReason = "unreachable"
	LeadDisqualifyNotAFit     LeadDisqualifyReason = "not_a_fit"
	LeadDisqualifyDuplicate   LeadDisqualifyReason = "duplicate"
	LeadDisqualifyOther       LeadDisqualifyReason = "other"
)

// ValidLeadDisqualifyReasons lists every accepted LeadDisqualifyReason, in
// display order, for handler-layer validation and the rules contract.
var ValidLeadDisqualifyReasons = []LeadDisqualifyReason{
	LeadDisqualifyNoBudget, LeadDisqualifyNoNeed, LeadDisqualifyNoAuthority,
	LeadDisqualifyBadTiming, LeadDisqualifyCompetitor, LeadDisqualifyUnreachable,
	LeadDisqualifyNotAFit, LeadDisqualifyDuplicate, LeadDisqualifyOther,
}

func IsValidLeadDisqualifyReason(r LeadDisqualifyReason) bool {
	for _, v := range ValidLeadDisqualifyReasons {
		if v == r {
			return true
		}
	}
	return false
}

// LeadSource is shared by Lead.source and Deal.channel (api-system-spec.md §3/§7.1).
type LeadSource string

const (
	LeadSourceReferral LeadSource = "Referral"
	LeadSourceWebsite  LeadSource = "Website"
	LeadSourceEvent    LeadSource = "Event"
	LeadSourceAds      LeadSource = "Ads"
	LeadSourceOther    LeadSource = "Other"
)

// Lead — api-system-spec.md §3. Embeds AuditedModel (not HardDeleteModel) so
// Delete/bulk-archive is recoverable via trash/restore instead of permanent.
type Lead struct {
	AuditedModel
	ConsentFields
	// AdAttribution: the ad campaign / UTM tags it came from (ad_campaign.go).
	AdAttribution
	Name string `gorm:"not null" json:"name"`
	// CompanyID is a real FK to Company, as on Deal/Contact, but nullable:
	// a Lead can exist before a company is picked. See
	// database.backfillLeadCompanyIDs for rows migrated from free text.
	CompanyID *uint  `gorm:"index" json:"company_id,omitempty"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID — the contact's LINE ID (optional; carried over from the
	// Potential Customer on conversion).
	LineID *string    `json:"line_id"`
	Source LeadSource `gorm:"type:varchar(64);index" json:"source"`
	Status LeadStatus `gorm:"type:varchar(25);default:'New';index" json:"status"`
	// DisqualifiedReason is one of ValidLeadDisqualifyReasons, set only
	// while Status is the disqualified stage (nil otherwise; optional even
	// then, since the Kanban drag and bulk tools don't send it).
	DisqualifiedReason *string        `gorm:"type:varchar(32)" json:"disqualified_reason"`
	Notes              string         `json:"notes"`
	AssignedTo         *uint          `gorm:"index" json:"assigned_to"`
	Tags               pq.StringArray `gorm:"type:text[];index:idx_leads_tags,type:gin" json:"tags"`
	// ConvertedDealID is set once this Lead has been converted into a Deal
	// (nil = not yet converted). Prevents double-conversion.
	ConvertedDealID *uint `gorm:"index" json:"converted_deal_id"`
	// ProspectID is set when this Lead originated from a Marketing Prospect
	// via ProspectHandler.Convert (nil for a Lead created directly) — mirrors
	// Deal.LeadID's back-reference to its own originating record.
	ProspectID *uint `gorm:"index" json:"prospect_id,omitempty"`
	// ContactID is the Contact this person became (or already was) at the
	// Lead's Company: set by ProspectHandler.Convert to the Contact it
	// resolved or created, repointed by a Contact merge, and reused by
	// LeadHandler.Convert when the request names no contact_id. Server-
	// written only: never read from a POST/PUT/PATCH body. nil = none known.
	// Startup backfill: database.BackfillLeadContactIDs.
	ContactID *uint `gorm:"index" json:"contact_id"`
	// Score/Classification — FR-CRM-006/007. Score (0–100) = Σ part score ×
	// its weight (internal/scoring), recomputed whenever an input changes
	// and daily (Recency, decay). The four part scores are each 0–100.
	// ScoreBand is the band Score falls in (cold, warm, mql, sql, hot — or
	// a–d with the "grades" band style). MarketingScore and SalesScore
	// (0–100) split engagement points by track. LastEngagedAt is what
	// Recency counts from. Classification is the older 3-way bucket, kept
	// for its consumers: "sql" for a rep's manual Sales Ready mark or an
	// sql/hot (a/b) band, "mql" for the mql (c) band, else "none".
	Score          int        `gorm:"not null;default:0;index" json:"score"`
	ScoreFit       int        `gorm:"not null;default:0" json:"score_fit"`
	ScoreBehavior  int        `gorm:"not null;default:0" json:"score_behavior"`
	ScoreIntent    int        `gorm:"not null;default:0" json:"score_intent"`
	ScoreRecency   int        `gorm:"not null;default:0" json:"score_recency"`
	ScoreBand      string     `gorm:"type:varchar(16);not null;default:'';index" json:"score_band"`
	MarketingScore int        `gorm:"not null;default:0" json:"marketing_score"`
	SalesScore     int        `gorm:"not null;default:0" json:"sales_score"`
	LastEngagedAt  *time.Time `gorm:"index" json:"last_engaged_at"`
	// SalesReady is a rep's manual "Mark Sales Ready" — classification stays
	// "sql" through every rescore while it's set.
	SalesReady bool `gorm:"not null;default:false" json:"sales_ready"`
	// Fit inputs — scoring facts about the person. Optional on PUT: an
	// omitted field keeps the stored value.
	JobTitle         string `json:"job_title"`
	IsDecisionMaker  bool   `gorm:"not null;default:false" json:"is_decision_maker"`
	Location         string `json:"location"`
	BudgetIdentified bool   `gorm:"not null;default:false" json:"budget_identified"`
	Classification   string `gorm:"type:varchar(16);not null;default:'none';index" json:"classification"`
	// BusinessUnit/BusinessUnitItem mirror Deal's own fields (deal.go) — a
	// lightweight tag of which Project or Product this Lead is interested
	// in, not a real FK into the Project/CustomerProduct tables (api-system-
	// spec.md §7.1/§7.4 note this exact distinction for Deal; same applies
	// here). Carried over automatically to the Deal on conversion.
	BusinessUnit     *BusinessUnit `gorm:"type:varchar(16);index" json:"business_unit"`
	BusinessUnitItem *string       `json:"business_unit_item"`
	// ReferredByType/ReferredByID capture which existing Company or Contact
	// referred this Lead in (relevant when Source is "Referral", but not
	// enforced to only that source — a rep can still record it if the source
	// changes later). Both-or-neither: validated together in the handler
	// (models.IsValidReferrerType, activity.go), not via a DB constraint.
	// Typed as ActivityRelatedType itself (not a bare string) so it stays
	// compile-time-consistent with every other enum field on this struct
	// (Source/Status/BusinessUnit below) — restricted to just company/contact
	// of that broader enum's values, since Deal/Prospect aren't valid referrers.
	ReferredByType *ActivityRelatedType `gorm:"type:varchar(16)" json:"referred_by_type,omitempty"`
	ReferredByID   *uint                `gorm:"index" json:"referred_by_id,omitempty"`
	// Position orders this Lead's Kanban card within its own Status lane only —
	// see Deal.Position's doc comment (deal.go) for the full scheme; mirrored
	// here identically, driven by LeadHandler.UpdateStatus.
	Position float64 `gorm:"not null;default:0;index" json:"position"`
	// When this record entered its current lane; see stage_entered.go.
	StageEnteredAt *time.Time `gorm:"index" json:"stage_entered_at"`
	// The lane this record was in before its last move (see
	// MarkStageEntered); nil if it has never moved.
	PreviousStage *string `gorm:"type:varchar(64)" json:"previous_stage"`
}

const (
	LeadClassificationNone LeadClassification = "none"
	LeadClassificationMQL  LeadClassification = "mql"
	LeadClassificationSQL  LeadClassification = "sql"
)

type LeadClassification string

func (Lead) TableName() string { return "leads" }
