package models

// PipelineStage is an Admin-configurable pipeline stage — replaces the
// previously hardcoded DealStage enum as the source of truth for what stages
// exist, while DealStage itself stays as a plain string type (no Go-level
// enum to keep in sync) for backward compatibility with existing Deal rows.
//
// IsWonStage/IsLostStage drive status transitions (DealHandler.UpdateStage)
// and Kanban/badge coloring for custom stages that aren't the hardcoded
// "Won"/"Lost" names — a stage doesn't have to be named exactly "Won" to
// behave like one.
type PipelineStage struct {
	AuditedModel
	Name        string `gorm:"not null;uniqueIndex" json:"name"`
	SortOrder   int    `gorm:"not null;default:0;index" json:"sort_order"`
	IsActive    bool   `gorm:"not null;default:true;index" json:"is_active"`
	IsWonStage  bool   `gorm:"not null;default:false" json:"is_won_stage"`
	IsLostStage bool   `gorm:"not null;default:false" json:"is_lost_stage"`
	// StaleDays is how long a Deal may sit in this stage before the Overview
	// Pipeline flags it stale (FR-CRM-123). Nil means the default
	// (DefaultStaleDays). Meaningless on a won/lost stage, which is never
	// stale.
	StaleDays *int `json:"stale_days"`
	// Description is the short subtitle under the stage's name on the
	// Kanban lanes (Admin-set; nil = the app's built-in text, if any).
	Description *string `json:"description"`
	// DefaultProbability is the win probability a Deal entering this stage
	// gets when none is given (utils.DefaultProbabilityFor) — derived from
	// the flags and the stage's place in the funnel, never stored. Filled on
	// every /admin/pipeline-stages response so the frontend prefills the
	// server's number rather than keeping a table of its own.
	DefaultProbability int `gorm:"-" json:"default_probability"`
}

// DefaultStaleDays is the stale threshold for any stage without its own
// StaleDays, and for Lead statuses (a fixed enum with no config row).
const DefaultStaleDays = 14

func (PipelineStage) TableName() string { return "pipeline_stages" }

// LeadSourceOption is an Admin-configurable lead/deal acquisition source —
// replaces the hardcoded LeadSource enum as the source of truth for what
// sources exist (LeadSource itself stays a plain string type for backward
// compatibility, shared by Lead.source and Deal.channel).
type LeadSourceOption struct {
	AuditedModel
	Name     string `gorm:"not null;uniqueIndex" json:"name"`
	IsActive bool   `gorm:"not null;default:true;index" json:"is_active"`
}

func (LeadSourceOption) TableName() string { return "lead_source_options" }

// LeadSourceOption accessor methods — implement handlers.namedOptionModel so
// OptionHandler[T, PT] (internal/handlers/option_crud.go) can generically
// Create/Update/Delete it without a per-type struct literal.
func (o *LeadSourceOption) GetName() string      { return o.Name }
func (o *LeadSourceOption) SetName(v string)     { o.Name = v }
func (o *LeadSourceOption) GetIsActive() bool    { return o.IsActive }
func (o *LeadSourceOption) SetIsActive(v bool)   { o.IsActive = v }
func (o *LeadSourceOption) SetCreatedBy(v *uint) { o.CreatedBy = v }
func (o *LeadSourceOption) SetUpdatedBy(v *uint) { o.UpdatedBy = v }
func (o *LeadSourceOption) SetDeletedBy(v *uint) { o.DeletedBy = v }

// ProspectSourceOption is an Admin-configurable Prospect acquisition source
// — Marketing's own funnel-source list (added 2026-09-01), deliberately
// separate from LeadSourceOption above: Marketing's actual channels (Social
// Media, LINE OA, Email Campaign, Content/SEO, Cold Outreach, Marketing
// Campaign) don't overlap well with Sales's lead-capture sources
// (Referral/Website/Event/Ads/Other), so this is its own table rather than
// forcing both teams to share one list.
type ProspectSourceOption struct {
	AuditedModel
	Name     string `gorm:"not null;uniqueIndex" json:"name"`
	IsActive bool   `gorm:"not null;default:true;index" json:"is_active"`
}

func (ProspectSourceOption) TableName() string { return "prospect_source_options" }

// ProspectSourceOption accessor methods — implement handlers.namedOptionModel so
// OptionHandler[T, PT] (internal/handlers/option_crud.go) can generically
// Create/Update/Delete it without a per-type struct literal.
func (o *ProspectSourceOption) GetName() string      { return o.Name }
func (o *ProspectSourceOption) SetName(v string)     { o.Name = v }
func (o *ProspectSourceOption) GetIsActive() bool    { return o.IsActive }
func (o *ProspectSourceOption) SetIsActive(v bool)   { o.IsActive = v }
func (o *ProspectSourceOption) SetCreatedBy(v *uint) { o.CreatedBy = v }
func (o *ProspectSourceOption) SetUpdatedBy(v *uint) { o.UpdatedBy = v }
func (o *ProspectSourceOption) SetDeletedBy(v *uint) { o.DeletedBy = v }

// ProspectStage is an Admin-configurable Prospect funnel stage — replaces
// the previously hardcoded ProspectStatus enum as the source of truth for
// the *working* stages (New/Engaging/Nurturing/Disqualified by default, plus
// whatever an Admin adds/renames/reorders). "Converted" is deliberately NOT
// a row here: it's a system-set terminal status (see ProspectStatus's own
// doc and ProspectHandler.Convert), never chosen by a user, so it stays a
// hardcoded literal outside this table — same reason it isn't a Kanban drop
// target on the frontend today.
//
// IsDisqualifiedStage mirrors PipelineStage's IsWonStage/IsLostStage —
// frontend code (the "Convert to Lead" button/action's visibility, the
// status badge color) needs to know which configured stage means
// "disqualified" without hardcoding the literal name "Disqualified", since
// an Admin can rename it just like any other stage.
type ProspectStage struct {
	AuditedModel
	Name                string `gorm:"not null;uniqueIndex" json:"name"`
	SortOrder           int    `gorm:"not null;default:0;index" json:"sort_order"`
	IsActive            bool   `gorm:"not null;default:true;index" json:"is_active"`
	IsDisqualifiedStage bool   `gorm:"not null;default:false" json:"is_disqualified_stage"`
	// StaleDays — same as PipelineStage.StaleDays, for Prospects.
	StaleDays *int `json:"stale_days"`
	// Description — same as PipelineStage.Description, for Prospects.
	Description *string `json:"description"`
}

func (ProspectStage) TableName() string { return "prospect_stages" }

// LeadStage is an Admin-configurable Lead status — replaces the hardcoded
// LeadStatus enum as the source of truth (New/Contacted/Qualified/Nurturing/
// Disqualified by default, plus whatever an Admin adds, renames, reorders or
// deactivates). Leads store the status by name (leads.status, varchar(16)),
// so a rename carries over to them (LeadStageHandler.Update).
//
// The three flags carry the meaning code used to read off literal names, so
// a rename keeps the rules working. At most one of them per stage:
//   - IsQualifiedStage: where Convert moves a Lead, and what reports count as
//     qualified (at most one stage).
//   - IsDisqualifiedStage: closed / lost (at most one stage).
//   - IsParkedStage: not active work — e.g. Nurturing — so it doesn't count
//     toward a rep's open-Lead load (any number of stages).
//
// "Converted" is reserved: the Overview Pipeline's derived lane for Leads
// that became Deals, never a status a Lead is set to.
type LeadStage struct {
	AuditedModel
	Name                string  `gorm:"not null;uniqueIndex" json:"name"`
	SortOrder           int     `gorm:"not null;default:0;index" json:"sort_order"`
	IsActive            bool    `gorm:"not null;default:true;index" json:"is_active"`
	IsQualifiedStage    bool    `gorm:"not null;default:false" json:"is_qualified_stage"`
	IsDisqualifiedStage bool    `gorm:"not null;default:false" json:"is_disqualified_stage"`
	IsParkedStage       bool    `gorm:"not null;default:false" json:"is_parked_stage"`
	StaleDays           *int    `json:"stale_days"`
	Description         *string `json:"description"`
}

func (LeadStage) TableName() string { return "lead_stages" }

// DefaultLeadStages is the retired LeadStatus enum, seeded verbatim on first
// run so existing Leads validate unchanged.
var DefaultLeadStages = []LeadStage{
	{Name: string(LeadStatusNew), SortOrder: 0, IsActive: true},
	{Name: string(LeadStatusContacted), SortOrder: 1, IsActive: true},
	{Name: string(LeadStatusQualified), SortOrder: 2, IsActive: true, IsQualifiedStage: true},
	{Name: string(LeadStatusNurturing), SortOrder: 3, IsActive: true, IsParkedStage: true},
	{Name: string(LeadStatusDisqualified), SortOrder: 4, IsActive: true, IsDisqualifiedStage: true},
}

// DefaultPipelineStages is the hardcoded stage list being retired — seeded
// verbatim (same order, same names) on first run so existing Deals validate
// unchanged. Kept here (not in database package) so handlers/seed code share
// one definition.
var DefaultPipelineStages = []PipelineStage{
	{Name: string(DealStageLead), SortOrder: 0, IsActive: true},
	{Name: string(DealStageQualified), SortOrder: 1, IsActive: true},
	{Name: string(DealStageProposalSent), SortOrder: 2, IsActive: true},
	{Name: string(DealStageNegotiation), SortOrder: 3, IsActive: true},
	{Name: string(DealStageWon), SortOrder: 4, IsActive: true, IsWonStage: true},
	{Name: string(DealStageLost), SortOrder: 5, IsActive: true, IsLostStage: true},
}

// DefaultLeadSourceOptions is the hardcoded LeadSource list being retired —
// seeded verbatim on first run so existing Leads/Deals validate unchanged.
var DefaultLeadSourceOptions = []LeadSourceOption{
	{Name: string(LeadSourceReferral), IsActive: true},
	{Name: string(LeadSourceWebsite), IsActive: true},
	{Name: string(LeadSourceEvent), IsActive: true},
	{Name: string(LeadSourceAds), IsActive: true},
	{Name: string(LeadSourceOther), IsActive: true},
}

// DefaultProspectSourceOptions is Marketing's own starter source list, seeded
// on first run same as DefaultLeadSourceOptions above (see
// cmd/api/main.go's seedPipelineConfig) — picked to cover the channels an
// inbound-marketing funnel actually uses that Sales's Lead/Deal source list
// doesn't (no "Referral"/"Event"/generic "Ads" duplication; LINE OA called
// out explicitly given this is a Thai company).
var DefaultProspectSourceOptions = []ProspectSourceOption{
	{Name: "Social Media", IsActive: true},
	{Name: "LINE OA", IsActive: true},
	{Name: "Email Campaign", IsActive: true},
	{Name: "Content/SEO", IsActive: true},
	{Name: "Cold Outreach", IsActive: true},
	{Name: "Marketing Campaign", IsActive: true},
}

// DefaultProspectStages is the hardcoded ProspectStatus working-stage list
// being retired — seeded verbatim (same order, same names) on first run so
// existing Prospect rows validate unchanged. "Converted" is excluded on
// purpose (see ProspectStage's own doc).
var DefaultProspectStages = []ProspectStage{
	{Name: string(ProspectStatusNew), SortOrder: 0, IsActive: true},
	{Name: string(ProspectStatusEngaging), SortOrder: 1, IsActive: true},
	{Name: string(ProspectStatusNurturing), SortOrder: 2, IsActive: true},
	{Name: string(ProspectStatusDisqualified), SortOrder: 3, IsActive: true, IsDisqualifiedStage: true},
}
