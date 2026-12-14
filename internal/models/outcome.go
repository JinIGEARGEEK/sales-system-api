package models

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
)

// Deal Outcome Factors (Deal Closure Review / Win-Loss Analysis): why a Deal
// was Won/Lost and why a Lead was Qualified/Disqualified (OutcomeReview),
// plus notes added after the record closed (OutcomeNote). Every code list
// below is fixed (like LostReason), in display order, and published in the
// rules contract (internal/rulescontract "outcomes") for the frontend.

// Outcome entity types: the record a review/note belongs to.
const (
	OutcomeEntityDeal = "deal"
	OutcomeEntityLead = "lead"
)

// Outcome results. A Deal review is won/lost, a Lead review is
// qualified/disqualified.
const (
	OutcomeResultWon          = "won"
	OutcomeResultLost         = "lost"
	OutcomeResultQualified    = "qualified"
	OutcomeResultDisqualified = "disqualified"
)

// Text limits on a review/note (characters, not bytes).
const (
	MaxOutcomeOtherReasons = 5
	MaxOutcomeText         = 2000
	MaxOutcomeName         = 200
)

// OutcomeWonReasons are the primary/other reasons of a won Deal review.
var OutcomeWonReasons = []string{
	"competitive_pricing", "strong_proposal", "better_service_scope", "longer_maintenance",
	"technical_expertise", "strong_relationship", "fast_response", "existing_customer",
	"brand_trust", "fast_delivery", "product_fit", "other",
}

// OutcomeLostReasons are the primary/other reasons of a lost Deal review.
var OutcomeLostReasons = []string{
	"price_too_high", "competitor_pricing", "competitor_relationship", "service_scope_gap",
	"technical_limitation", "maintenance_term_issue", "slow_response", "delivery_timeline",
	"budget_constraints", "project_cancelled", "internal_decision", "product_mismatch", "other",
}

// OutcomeQualifiedReasons are the primary/other reasons of a qualified Lead review.
var OutcomeQualifiedReasons = []string{
	"budget_confirmed", "clear_need", "decision_maker_engaged", "timeline_confirmed",
	"good_fit", "strong_interest", "existing_customer", "referral", "other",
}

// OutcomeDisqualifiedReasons are ValidLeadDisqualifyReasons (the same codes
// a Lead's disqualified_reason takes), so a review's primary reason can be
// copied onto the Lead.
func OutcomeDisqualifiedReasons() []string {
	out := make([]string, len(ValidLeadDisqualifyReasons))
	for i, r := range ValidLeadDisqualifyReasons {
		out[i] = string(r)
	}
	return out
}

// OutcomeReasonsFor returns the reason list of a result (nil for an unknown one).
func OutcomeReasonsFor(result string) []string {
	switch result {
	case OutcomeResultWon:
		return OutcomeWonReasons
	case OutcomeResultLost:
		return OutcomeLostReasons
	case OutcomeResultQualified:
		return OutcomeQualifiedReasons
	case OutcomeResultDisqualified:
		return OutcomeDisqualifiedReasons()
	}
	return nil
}

// OutcomeResultsFor returns the results an entity type's reviews may carry.
func OutcomeResultsFor(entityType string) []string {
	switch entityType {
	case OutcomeEntityDeal:
		return []string{OutcomeResultWon, OutcomeResultLost}
	case OutcomeEntityLead:
		return []string{OutcomeResultQualified, OutcomeResultDisqualified}
	}
	return nil
}

// OutcomeLostReasonMap maps every lost review reason to the Deal's coarse
// lost_reason (LostReason). Reasons not listed map to "other"
// (LostReasonForOutcome).
var OutcomeLostReasonMap = map[string]LostReason{
	"price_too_high":          LostReasonPrice,
	"competitor_pricing":      LostReasonCompetitor,
	"competitor_relationship": LostReasonCompetitor,
	"delivery_timeline":       LostReasonTiming,
	"project_cancelled":       LostReasonTiming,
	"budget_constraints":      LostReasonNoBudget,
}

// LostReasonForOutcome is the Deal lost_reason a lost review's primary
// reason stands for.
func LostReasonForOutcome(reason string) LostReason {
	if r, ok := OutcomeLostReasonMap[reason]; ok {
		return r
	}
	return LostReasonOther
}

// OutcomeCompetitorReasons are the lost reasons that require competitor_name.
var OutcomeCompetitorReasons = []string{"competitor_pricing", "competitor_relationship"}

// Pricing reasons, per result, for the pricing figures of GET /reports/outcomes.
var (
	OutcomeWonPricingReasons  = []string{"competitive_pricing"}
	OutcomeLostPricingReasons = []string{"price_too_high", "competitor_pricing"}
)

// OutcomeFactorKeys are the decision factors a Deal review may rate.
var OutcomeFactorKeys = []string{
	"pricing", "proposal_quality", "service_offering", "maintenance_period",
	"technical_capability", "relationship", "brand_reputation", "response_time",
	"delivery_timeline", "product_fit",
}

// OutcomeRatings are the values a decision factor takes.
var OutcomeRatings = []string{"excellent", "good", "neutral", "poor", "not_applicable"}

// OutcomeDecisionCriteria are the customer's decision criteria codes.
var OutcomeDecisionCriteria = []string{
	"price", "features", "technical_capability", "experience", "support_quality",
	"maintenance_terms", "delivery_timeline", "relationship", "brand_reputation",
	"compliance", "other",
}

// OutcomeNoteTypes are the tags a post-closure OutcomeNote may carry.
var OutcomeNoteTypes = []string{
	"customer_feedback", "competitor_insight", "follow_up", "upsell", "cross_sell",
	"market_intelligence", "pricing_insight", "service_feedback", "reopen_opportunity", "other",
}

// InOutcomeList reports whether v is one of list.
func InOutcomeList(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// OutcomeFactors maps a decision factor key to its rating, stored as jsonb.
// Never nil in JSON: an empty one is {}.
type OutcomeFactors map[string]string

func (f OutcomeFactors) Value() (driver.Value, error) {
	if f == nil {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]string(f))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (f *OutcomeFactors) Scan(value interface{}) error {
	*f = OutcomeFactors{}
	if value == nil {
		return nil
	}
	return scanJSON(value, f, "OutcomeFactors")
}

// OutcomeReview is one closure review of a Deal (won/lost) or a Lead
// (qualified/disqualified). A record may have several (closed, reopened,
// closed again); the newest whose result matches the record's state is the
// one the UI and reports use. Deal-only fields (DealValue, Factors,
// Competitor*) stay empty on a Lead review.
type OutcomeReview struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	EntityType string `gorm:"type:varchar(8);not null;index:idx_outcome_reviews_entity,priority:1" json:"entity_type"`
	EntityID   uint   `gorm:"not null;index:idx_outcome_reviews_entity,priority:2" json:"entity_id"`
	Result     string `gorm:"type:varchar(16);not null;index" json:"result"`
	// PrimaryReason is one of OutcomeReasonsFor(Result).
	PrimaryReason string `gorm:"type:varchar(32);not null;index" json:"primary_reason"`
	// OtherReasons: up to MaxOutcomeOtherReasons more, unique, never the primary.
	OtherReasons pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"other_reasons"`
	// DecisionDate is a date-only 'YYYY-MM-DD' string end to end.
	DecisionDate string `gorm:"type:varchar(10);not null" json:"decision_date"`
	Summary      string `gorm:"type:text;not null" json:"summary"`
	// DealValue is the Deal's value when the review was created (server-set);
	// nil on a Lead review.
	DealValue               *float64       `json:"deal_value"`
	Factors                 OutcomeFactors `gorm:"type:jsonb;not null;default:'{}'" json:"factors"`
	CompetitorName          string         `gorm:"type:varchar(200);not null;default:''" json:"competitor_name"`
	CompetitorSelected      *bool          `json:"competitor_selected"`
	CompetitorAdvantage     string         `gorm:"type:text;not null;default:''" json:"competitor_advantage"`
	CompetitorPriceFeedback string         `gorm:"type:text;not null;default:''" json:"competitor_price_feedback"`
	DecisionMaker           string         `gorm:"type:varchar(200);not null;default:''" json:"decision_maker"`
	DecisionCriteria        pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"decision_criteria"`
	CustomerFeedback        string         `gorm:"type:text;not null;default:''" json:"customer_feedback"`
	CustomerConcerns        string         `gorm:"type:text;not null;default:''" json:"customer_concerns"`
	WentWell                string         `gorm:"type:text;not null;default:''" json:"went_well"`
	Improvements            string         `gorm:"type:text;not null;default:''" json:"improvements"`
	Recommendation          string         `gorm:"type:text;not null;default:''" json:"recommendation"`
	ReviewedBy              uint           `gorm:"not null" json:"reviewed_by"`
	UpdatedBy               uint           `gorm:"not null" json:"updated_by"`
	CreatedAt               time.Time      `gorm:"index" json:"created_at"`
	UpdatedAt               time.Time      `json:"updated_at"`
}

func (OutcomeReview) TableName() string { return "outcome_reviews" }

// Normalize makes the list/map fields empty rather than nil, so they
// marshal as [] / {} (never null).
func (r *OutcomeReview) Normalize() {
	if r.OtherReasons == nil {
		r.OtherReasons = pq.StringArray{}
	}
	if r.DecisionCriteria == nil {
		r.DecisionCriteria = pq.StringArray{}
	}
	if r.Factors == nil {
		r.Factors = OutcomeFactors{}
	}
}

// BeforeSave / AfterFind keep the lists non-nil on every write and read.
func (r *OutcomeReview) BeforeSave(*gorm.DB) error {
	r.Normalize()
	return nil
}

func (r *OutcomeReview) AfterFind(*gorm.DB) error {
	r.Normalize()
	return nil
}

// OutcomeNote is a note added to a Deal or Lead after it closed (customer
// feedback, an upsell idea, competitor news...). Hard-deleted.
type OutcomeNote struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	EntityType string `gorm:"type:varchar(8);not null;index:idx_outcome_notes_entity,priority:1" json:"entity_type"`
	EntityID   uint   `gorm:"not null;index:idx_outcome_notes_entity,priority:2" json:"entity_id"`
	// NoteDate is a date-only 'YYYY-MM-DD' string end to end.
	NoteDate string `gorm:"type:varchar(10);not null" json:"note_date"`
	// NoteTypes: zero or more tags from OutcomeNoteTypes, unique. Optional,
	// so a note can be saved before its kind is known and tagged later.
	NoteTypes pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"note_types"`
	Content   string         `gorm:"type:text;not null" json:"content"`
	CreatedBy uint           `gorm:"not null" json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func (OutcomeNote) TableName() string { return "outcome_notes" }

// BeforeSave / AfterFind keep NoteTypes non-nil, so it marshals as [].
func (n *OutcomeNote) BeforeSave(*gorm.DB) error {
	if n.NoteTypes == nil {
		n.NoteTypes = pq.StringArray{}
	}
	return nil
}

func (n *OutcomeNote) AfterFind(*gorm.DB) error {
	if n.NoteTypes == nil {
		n.NoteTypes = pq.StringArray{}
	}
	return nil
}
