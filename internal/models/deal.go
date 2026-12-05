package models

import (
	"time"

	"github.com/lib/pq"
)

type DealStage string

const (
	DealStageLead         DealStage = "Lead"
	DealStageQualified    DealStage = "Qualified"
	DealStageProposalSent DealStage = "Proposal Sent"
	DealStageNegotiation  DealStage = "Negotiation"
	DealStageWon          DealStage = "Won"
	DealStageLost         DealStage = "Lost"
)

type DealStatus string

const (
	DealStatusOpen DealStatus = "open"
	DealStatusWon  DealStatus = "won"
	DealStatusLost DealStatus = "lost"
)

type BusinessUnit string

const (
	BusinessUnitProject BusinessUnit = "Project"
	BusinessUnitProduct BusinessUnit = "Product"
)

// IsValidBusinessUnit reports whether bu is nil (BusinessUnit is optional) or
// one of the two fixed values above — this is a small, structural
// classification tied into business_unit_item's own behavior, not an
// open-ended categorization list, so it gets simple const-set validation
// like LostReason rather than an Admin-configurable option table.
func IsValidBusinessUnit(bu *BusinessUnit) bool {
	if bu == nil {
		return true
	}
	return *bu == BusinessUnitProject || *bu == BusinessUnitProduct
}

// LostReason is the required-when-Lost reason code for a Deal (Part of the
// probability/lost-reason forecast feature).
type LostReason string

const (
	LostReasonPrice      LostReason = "price"
	LostReasonTiming     LostReason = "timing"
	LostReasonCompetitor LostReason = "competitor"
	LostReasonNoBudget   LostReason = "no_budget"
	LostReasonOther      LostReason = "other"
)

// ValidLostReasons lists every accepted LostReason value, for handler-layer validation.
var ValidLostReasons = []LostReason{
	LostReasonPrice, LostReasonTiming, LostReasonCompetitor, LostReasonNoBudget, LostReasonOther,
}

func IsValidLostReason(r LostReason) bool {
	for _, v := range ValidLostReasons {
		if v == r {
			return true
		}
	}
	return false
}

// StageDefaultProbability returns the sensible default win-probability (0-100)
// for a given DealStage — used to prefill Deal.Probability when a caller
// doesn't supply one explicitly. Callers may always override it.
func StageDefaultProbability(stage DealStage) int {
	switch stage {
	case DealStageLead:
		return 10
	case DealStageQualified:
		return 30
	case DealStageProposalSent:
		return 50
	case DealStageNegotiation:
		return 75
	case DealStageWon:
		return 100
	case DealStageLost:
		return 0
	default:
		return 10
	}
}

// ForecastCategory buckets an open Deal into how confidently its value should
// be counted toward the sales forecast — Commit (near-certain), Best Case
// (likely but not certain), or Pipeline (early/speculative). Distinct from
// Probability (a 0-100 number): the category is the coarse, exec-facing
// grouping used to break the single blended weighted-forecast figure into
// three auditable numbers on the dashboard.
type ForecastCategory string

const (
	ForecastCategoryCommit   ForecastCategory = "Commit"
	ForecastCategoryBestCase ForecastCategory = "Best Case"
	ForecastCategoryPipeline ForecastCategory = "Pipeline"
)

// ValidForecastCategories lists every accepted ForecastCategory value, for handler-layer validation.
var ValidForecastCategories = []ForecastCategory{
	ForecastCategoryCommit, ForecastCategoryBestCase, ForecastCategoryPipeline,
}

func IsValidForecastCategory(fc ForecastCategory) bool {
	for _, v := range ValidForecastCategories {
		if v == fc {
			return true
		}
	}
	return false
}

// StageDefaultForecastCategory returns the sensible default ForecastCategory
// for a given DealStage — used to prefill Deal.ForecastCategory the same way
// StageDefaultProbability prefills Deal.Probability. Callers may always
// override it; Won/Lost deals don't need a category (forecast only covers
// open deals) so those fall through to Pipeline harmlessly rather than nil.
func StageDefaultForecastCategory(stage DealStage) ForecastCategory {
	switch stage {
	case DealStageNegotiation:
		return ForecastCategoryCommit
	case DealStageProposalSent:
		return ForecastCategoryBestCase
	default:
		return ForecastCategoryPipeline
	}
}

// Deal — api-system-spec.md §7.1. Embeds AuditedModel (not HardDeleteModel) so
// Delete/bulk-archive is recoverable via trash/restore instead of permanent.
type Deal struct {
	AuditedModel
	// AdAttribution: the ad campaign / UTM tags it came from (ad_campaign.go).
	AdAttribution
	CompanyID         uint           `gorm:"not null;index" json:"company_id"`
	ContactID         uint           `gorm:"not null;index" json:"contact_id"`
	Title             string         `gorm:"not null" json:"title"`
	Value             float64        `json:"value"`
	Stage             DealStage      `gorm:"type:varchar(64);default:'Lead';index" json:"stage"`
	Status            DealStatus     `gorm:"type:varchar(16);default:'open';index" json:"status"`
	ExpectedCloseDate *string        `json:"expected_close_date"`
	AssignedTo        *uint          `gorm:"index" json:"assigned_to"`
	Channel           LeadSource     `gorm:"type:varchar(64);index" json:"channel"`
	BusinessUnit      *BusinessUnit  `gorm:"type:varchar(16);index" json:"business_unit"`
	BusinessUnitItem  *string        `json:"business_unit_item"`
	Tags              pq.StringArray `gorm:"type:text[];index:idx_deals_tags,type:gin" json:"tags"`
	// LeadID traces this Deal back to the Lead it was converted from, if any.
	LeadID *uint `gorm:"index" json:"lead_id"`
	// Probability is the 0-100 win-probability, defaulted per-stage
	// (StageDefaultProbability) but always manually overridable.
	Probability *int `json:"probability"`
	// LostReason is required only when Stage/Status is set to Lost (validated
	// at the handler layer, see DealHandler.Update).
	LostReason *LostReason `gorm:"type:varchar(16)" json:"lost_reason"`
	// ForecastCategory is the Commit/Best Case/Pipeline forecast bucket,
	// defaulted per-stage (StageDefaultForecastCategory) but always manually
	// overridable, mirroring Probability's own default/override pattern.
	ForecastCategory *ForecastCategory `gorm:"type:varchar(16)" json:"forecast_category"`
	// Position orders this Deal's Kanban card within its own Stage lane only —
	// never compared across stages. Set to MAX(position)+1 in its lane on
	// Create (including Lead conversion) and on any lane change that carries
	// no position (the edit form, a dropdown-move), and to the client's
	// midpoint of its new neighbors on a drag-move (DealHandler.UpdateStage),
	// so siblings normally never need rewriting. When a drop lands within
	// 1e-6 of a neighbor the lane is renumbered 1..n instead
	// (handlers/card_position.go). See database.BackfillCardPositions for
	// pre-existing rows.
	Position float64 `gorm:"not null;default:0;index" json:"position"`
	// When this record entered its current lane; see stage_entered.go.
	StageEnteredAt *time.Time `gorm:"index" json:"stage_entered_at"`
	// The lane this record was in before its last move (see
	// MarkStageEntered); nil if it has never moved.
	PreviousStage *string `gorm:"type:varchar(64)" json:"previous_stage"`
	// WonAt is when the Deal became Won (status won), nil while it isn't —
	// what the dashboard and reports count "won this period" by, rather than
	// created_at. Kept in step with Status by the BeforeSave hook (won_at.go)
	// on every struct write; see database.BackfillDealWonAt for older rows.
	WonAt *time.Time `gorm:"index" json:"won_at"`
	// ValueQuoteID is the Accepted Quote whose pre-VAT taxable amount the
	// Deal's Value was last synced from (handlers.syncDealValueForQuote), nil when
	// Value is the rep's own figure. While set, PUT /deals/:id can't change
	// Value. FK to quotes(id), ON DELETE SET NULL (database.
	// ensureDealValueQuoteFK). Create-only for GORM writes ("<-:create"): a
	// full-row Save of a stale Deal must never overwrite it, so only the sync
	// code's own UPDATE statements change it.
	ValueQuoteID *uint `gorm:"index;<-:create" json:"value_quote_id"`
	// CustomFields holds Admin-defined custom field values (FR-CRM-081,
	// custom_field.go), keyed by CustomFieldDefinition.Key. PUT /deals/:id
	// keeps it when the body omits custom_fields (handlers.resolveCustomFields).
	CustomFields CustomFieldValues `gorm:"type:jsonb;not null;default:'{}'" json:"custom_fields"`
}

func (Deal) TableName() string { return "deals" }
