package utils

import (
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// DefaultPipelineStage is where a new Deal starts when no stage is given:
// the first active, non-won/lost stage by sort order. Falls back to the
// seeded "Lead" name only if no such stage exists, so an Admin renaming the
// first stage (e.g. "Lead" → "Discovery") doesn't break Deal creation.
func DefaultPipelineStage(db *gorm.DB) models.DealStage {
	var stage models.PipelineStage
	err := db.Where("is_active = ? AND is_won_stage = ? AND is_lost_stage = ?", true, false, false).
		Order("sort_order, id").First(&stage).Error
	if err != nil {
		return models.DealStageLead
	}
	return models.DealStage(stage.Name)
}

// DefaultProspectStage is DefaultPipelineStage's Prospect counterpart: the
// first active, non-disqualified stage by sort order, else the seeded "New".
func DefaultProspectStage(db *gorm.DB) models.ProspectStatus {
	var stage models.ProspectStage
	err := db.Where("is_active = ? AND is_disqualified_stage = ?", true, false).
		Order("sort_order, id").First(&stage).Error
	if err != nil {
		return models.ProspectStatusNew
	}
	return models.ProspectStatus(stage.Name)
}

// DisqualifiedProspectStage is the name of the stage flagged
// is_disqualified_stage, else the seeded "Disqualified", so a renamed
// Disqualified stage still counts as closed.
func DisqualifiedProspectStage(db *gorm.DB) models.ProspectStatus {
	var stage models.ProspectStage
	if err := db.Where("is_disqualified_stage = ?", true).Order("id").First(&stage).Error; err != nil {
		return models.ProspectStatusDisqualified
	}
	return models.ProspectStatus(stage.Name)
}

// DefaultLeadStage is a new Lead's status: the first active status with no
// meaning (not qualified/disqualified/parked) by sort order, else the first
// active status, else the seeded "New": the same rule as the frontend's
// useLeadStagesStore().defaultStatus.
func DefaultLeadStage(db *gorm.DB) models.LeadStatus {
	var stage models.LeadStage
	active := db.Where("is_active = ?", true).Order("sort_order, id")
	if err := active.Session(&gorm.Session{}).
		Where("NOT is_qualified_stage AND NOT is_disqualified_stage AND NOT is_parked_stage").
		First(&stage).Error; err == nil {
		return models.LeadStatus(stage.Name)
	}
	if err := active.Session(&gorm.Session{}).First(&stage).Error; err == nil {
		return models.LeadStatus(stage.Name)
	}
	return models.LeadStatusNew
}

// NextLeadStage is the active status right after name by sort order, or "" if
// there is none or it carries a meaning (qualified, disqualified or parked).
func NextLeadStage(db *gorm.DB, name models.LeadStatus) models.LeadStatus {
	var stages []models.LeadStage
	if err := db.Where("is_active = ?", true).Order("sort_order, id").Find(&stages).Error; err != nil {
		return ""
	}
	for i := 0; i < len(stages)-1; i++ {
		if stages[i].Name != string(name) {
			continue
		}
		next := stages[i+1]
		if next.IsQualifiedStage || next.IsDisqualifiedStage || next.IsParkedStage {
			return ""
		}
		return models.LeadStatus(next.Name)
	}
	return ""
}

// QualifiedLeadStage is the stage flagged is_qualified_stage (where Convert
// moves a Lead), else the seeded "Qualified".
func QualifiedLeadStage(db *gorm.DB) models.LeadStatus {
	var stage models.LeadStage
	if err := db.Where("is_qualified_stage = ?", true).Order("id").First(&stage).Error; err != nil {
		return models.LeadStatusQualified
	}
	return models.LeadStatus(stage.Name)
}

// DisqualifiedLeadStage is the stage flagged is_disqualified_stage, else the
// seeded "Disqualified", so a renamed Disqualified stage still counts as closed.
func DisqualifiedLeadStage(db *gorm.DB) models.LeadStatus {
	var stage models.LeadStage
	if err := db.Where("is_disqualified_stage = ?", true).Order("id").First(&stage).Error; err != nil {
		return models.LeadStatusDisqualified
	}
	return models.LeadStatus(stage.Name)
}

// InactiveWorkLeadStages are the statuses that aren't a rep's active work:
// the qualified and disqualified ones (done) plus every parked one (kept
// warm for later, like Nurturing).
func InactiveWorkLeadStages(db *gorm.DB) []models.LeadStatus {
	out := []models.LeadStatus{QualifiedLeadStage(db), DisqualifiedLeadStage(db)}
	var parked []models.LeadStatus
	db.Model(&models.LeadStage{}).Where("is_parked_stage = ?", true).Pluck("name", &parked)
	return append(out, parked...)
}

// IsActiveLeadStage reports whether name matches an active LeadStage row.
// Empty is allowed through (each caller decides what it means).
func IsActiveLeadStage(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.LeadStage{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActivePipelineStage reports whether name matches an active PipelineStage
// row. Empty name is allowed through (unset stage falls back to its model
// default).
func IsActivePipelineStage(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.PipelineStage{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActiveLeadSource reports whether name matches an active LeadSourceOption
// row. Empty name is allowed through (channel/source is optional on
// Deal/Lead).
func IsActiveLeadSource(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.LeadSourceOption{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActiveProspectStage reports whether name matches an active ProspectStage
// row. Empty name is allowed through, same as the other
// option checks here, and "Converted" is always allowed through too since
// it's a system-set terminal status (see ProspectStage's own doc) that never
// gets a row in this table.
func IsActiveProspectStage(db *gorm.DB, name string) bool {
	if name == "" || name == string(models.ProspectStatusConverted) {
		return true
	}
	var count int64
	db.Model(&models.ProspectStage{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// EnsureActiveIndustry finds-or-creates an active IndustryOption matching
// name, reactivating it if it was previously soft-deactivated by an Admin.
// Runs on Company Create/Update now that the frontend Industry field is a
// free-typed combobox: any value a user types becomes a real, reusable
// industry option rather than being bounced with a validation error. Empty
// name is a no-op: Industry has no NOT NULL constraint at the DB level.
func EnsureActiveIndustry(db *gorm.DB, name string) error {
	if name == "" {
		return nil
	}
	opt, err := findIndustryOption(db, name)
	if err != nil {
		return err
	}
	if opt != nil {
		if !opt.IsActive {
			opt.IsActive = true
			return db.Save(opt).Error
		}
		return nil
	}
	// name.uniqueIndex means two concurrent Creates of a brand-new industry
	// can both miss the lookup above and race here: the loser's Create
	// fails on the unique constraint, not because anything is actually
	// wrong. Re-resolve by name rather than surfacing that as a 500: the
	// winner's row is exactly the one this call wanted to ensure exists.
	if err := db.Create(&models.IndustryOption{Name: name, IsActive: true}).Error; err != nil {
		if reOpt, reErr := findIndustryOption(db, name); reErr == nil && reOpt != nil {
			return nil
		}
		return err
	}
	return nil
}

// findIndustryOption matches case/whitespace-insensitively (LOWER(TRIM(...)))
// so "Tech", "tech", and " Tech " all resolve to the same option rather than
// each silently registering its own near-duplicate row: the same
// normalization already used by the Lead.CompanyID backfill in database.go.
//
// This is deliberately NOT the same rule IsActiveCompanySize/
// IsActiveRevenueSize/IsActiveJobTitle below use (plain case-sensitive
// `name = ?`): industry is free text that self-registers whatever's typed
// (EnsureActiveIndustry), so case-insensitivity here just stops that from
// silently forking near-duplicate options. Size/revenue_size/role_title are
// closed, admin-curated enums instead: a value either matches one of the
// options exactly or it's rejected, so there's no equivalent "typed it
// slightly differently" case for those to guard against.
func findIndustryOption(db *gorm.DB, name string) (*models.IndustryOption, error) {
	var opt models.IndustryOption
	err := db.Where("LOWER(TRIM(name)) = LOWER(TRIM(?))", name).First(&opt).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &opt, nil
}

// IsActiveCompanySize reports whether name matches an active
// CompanySizeOption row. Empty name is allowed through: Size is optional.
// Case-sensitive exact match, unlike findIndustryOption above; see its doc
// for why the two option-lookup styles intentionally differ.
func IsActiveCompanySize(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.CompanySizeOption{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActiveRevenueSize reports whether name matches an active
// RevenueSizeOption row. Empty name is allowed through: RevenueSize is optional.
func IsActiveRevenueSize(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.RevenueSizeOption{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActiveJobTitle reports whether name matches an active JobTitleOption
// row. Empty name is allowed through: Contact.RoleTitle is optional.
func IsActiveJobTitle(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.JobTitleOption{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// IsActiveProductCategory reports whether name matches an active
// ProductCategoryOption row. Empty name is allowed through: Category is
// optional.
func IsActiveProductCategory(db *gorm.DB, name string) bool {
	if name == "" {
		return true
	}
	var count int64
	db.Model(&models.ProductCategoryOption{}).Where("name = ? AND is_active = ?", name, true).Count(&count)
	return count > 0
}

// StageFlags is what a Deal stage name resolves to.
type StageFlags struct {
	Won, Lost bool
	// Active is true when an active PipelineStage row has this name.
	Active bool
}

// Terminal reports whether the stage is a Won or Lost one.
func (f StageFlags) Terminal() bool { return f.Won || f.Lost }

// LookupStageFlags resolves stage with one query. The configured
// PipelineStage row's flags win, so a renamed or custom stage can act as
// Won/Lost; with no row (e.g. before the seed runs) only the seeded
// "Won"/"Lost" names are terminal. An empty stage resolves to no flags.
func LookupStageFlags(db *gorm.DB, stage models.DealStage) StageFlags {
	if stage == "" {
		return StageFlags{}
	}
	var row models.PipelineStage
	if err := db.Where("name = ?", stage).First(&row).Error; err != nil {
		return StageFlags{Won: stage == models.DealStageWon, Lost: stage == models.DealStageLost}
	}
	return StageFlags{Won: row.IsWonStage, Lost: row.IsLostStage, Active: row.IsActive}
}

// StageDefaultProbability resolves the win-probability default (0-100) for a
// stage the same way LookupStageFlags resolves its flags: prefer the
// configured PipelineStage row over the hardcoded stage name, so a custom
// Admin-added stage, or a hardcoded stage the Admin renamed away from
// "Won"/"Lost" while keeping its flag, still gets a sensible value instead
// of models.StageDefaultProbability's flat 10 for anything it doesn't
// recognize. No row for this name at all (e.g. pre-seed) falls back to that
// hardcoded switch, same fallback LookupStageFlags uses; a row resolves
// through DefaultProbabilityFor.
func StageDefaultProbability(db *gorm.DB, stage models.DealStage) int {
	var row models.PipelineStage
	if err := db.Where("name = ?", stage).First(&row).Error; err != nil {
		return models.StageDefaultProbability(stage)
	}
	return DefaultProbabilityFor(row, openFunnel(db))
}

// openFunnel is the active non-Won/non-Lost stages in board order: the
// positions DefaultProbabilityFor interpolates across.
func openFunnel(db *gorm.DB) []models.PipelineStage {
	var funnel []models.PipelineStage
	db.Where("is_active = ? AND is_won_stage = ? AND is_lost_stage = ?", true, false, false).
		Order("sort_order ASC, id ASC").Find(&funnel)
	return funnel
}

// DefaultProbabilityFor is the one rule for a PipelineStage row's default
// win probability, given funnel (openFunnel's ordered open stages):
//  1. Flagged Won/Lost: 100/0, regardless of the row's name.
//  2. Otherwise interpolate 10-90 across the row's position in funnel,
//     earliest stage getting 10 and the latest 90; a single-stage funnel
//     lands at 10.
//  3. A row missing from funnel (inactive) falls back to the hardcoded
//     models.StageDefaultProbability(name) rather than guessing a position.
//
// The API exposes the result as PipelineStage.DefaultProbability
// (FillDefaultProbabilities), so the frontend prefills the same number
// the server would default to instead of keeping its own table.
func DefaultProbabilityFor(row models.PipelineStage, funnel []models.PipelineStage) int {
	switch {
	case row.IsWonStage:
		return 100
	case row.IsLostStage:
		return 0
	}
	position := -1
	for i, s := range funnel {
		if s.ID == row.ID {
			position = i
			break
		}
	}
	if position < 0 {
		return models.StageDefaultProbability(models.DealStage(row.Name))
	}
	if len(funnel) <= 1 {
		return 10
	}
	const minProb, maxProb = 10, 90
	return minProb + (position*(maxProb-minProb))/(len(funnel)-1)
}

// FillDefaultProbabilities sets DefaultProbability on each of stages, with
// one funnel query for the lot.
func FillDefaultProbabilities(db *gorm.DB, stages []models.PipelineStage) {
	funnel := openFunnel(db)
	for i := range stages {
		stages[i].DefaultProbability = DefaultProbabilityFor(stages[i], funnel)
	}
}
