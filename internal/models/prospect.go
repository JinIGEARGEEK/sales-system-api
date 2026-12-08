package models

import (
	"time"

	"github.com/lib/pq"
)

// ProspectStatus is a fixed enum, not admin-configurable (mirrors LeadStatus,
// not PipelineStage) — Marketing's funnel stage is a simple closed set.
type ProspectStatus string

const (
	ProspectStatusNew          ProspectStatus = "New"
	ProspectStatusEngaging     ProspectStatus = "Engaging"
	ProspectStatusNurturing    ProspectStatus = "Nurturing"
	ProspectStatusDisqualified ProspectStatus = "Disqualified"
	// ProspectStatusConverted is set automatically by Convert, never chosen
	// directly by a user (same spirit as Lead.ConvertedDealID gating re-conversion).
	ProspectStatusConverted ProspectStatus = "Converted"
)

// ProspectSource validates against the same Admin-configurable list as
// Lead.Source/Deal.Channel (LeadSourceOption, see pipeline_config.go). From
// 2026-09-01 to 2026-12-08 Prospects had their own ProspectSourceOption list;
// it was merged back so a source means the same thing across the funnel.
// Prospects saved before that may still hold an old value ("LINE OA", ...);
// it stays as-is until someone changes it.
type ProspectSource string

// Prospect — the pre-Lead marketing funnel entity. Marketing works a Prospect
// (with an optional linked Company, same nullable-FK shape as Lead.CompanyID)
// before it's ready to hand off to Sales via Convert, which mirrors
// LeadHandler.Convert's resolve-or-create-Company/Contact-then-create-target
// pattern exactly, just one funnel stage earlier.
type Prospect struct {
	AuditedModel
	ConsentFields
	// AdAttribution: the ad campaign / UTM tags it came from (ad_campaign.go).
	AdAttribution
	Name      string `gorm:"not null" json:"name"`
	CompanyID *uint  `gorm:"index" json:"company_id,omitempty"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID — the contact's LINE ID (optional, free text).
	LineID     *string        `json:"line_id"`
	Source     ProspectSource `gorm:"type:varchar(64);index" json:"source"`
	Status     ProspectStatus `gorm:"type:varchar(25);default:'New';index" json:"status"`
	Notes      string         `json:"notes"`
	AssignedTo *uint          `gorm:"index" json:"assigned_to"`
	Tags       pq.StringArray `gorm:"type:text[];index:idx_prospects_tags,type:gin" json:"tags"`
	// ConvertedLeadID is set once this Prospect has been converted into a Lead
	// (nil = not yet converted). Prevents double-conversion, same guard as
	// Lead.ConvertedDealID.
	ConvertedLeadID *uint `gorm:"index" json:"converted_lead_id"`
	// BusinessUnit/BusinessUnitItem mirror Deal's own fields (deal.go) — a
	// lightweight tag of which Project or Product this Prospect is interested
	// in, not a real FK. Carried over automatically to the Lead on conversion.
	BusinessUnit     *BusinessUnit `gorm:"type:varchar(16);index" json:"business_unit"`
	BusinessUnitItem *string       `json:"business_unit_item"`
	// Position orders this Prospect's Kanban card within its own Status lane
	// only — see Deal.Position's doc comment (deal.go) for the full scheme;
	// mirrored here identically, driven by ProspectHandler.UpdateStatus.
	Position float64 `gorm:"not null;default:0;index" json:"position"`
	// When this record entered its current lane; see stage_entered.go.
	StageEnteredAt *time.Time `gorm:"index" json:"stage_entered_at"`
	// The lane this record was in before its last move (see
	// MarkStageEntered); nil if it has never moved.
	PreviousStage *string `gorm:"type:varchar(64)" json:"previous_stage"`
}

func (Prospect) TableName() string { return "prospects" }
