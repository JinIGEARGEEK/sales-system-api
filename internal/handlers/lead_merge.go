package handlers

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// lead_merge.go: POST /leads/:id/merge (api-system-spec.md §3), modelled on
// the Contact merge (merge.go): :id survives, every source Lead's
// references move to it, its empty fields are filled from the sources, and
// the sources are soft-deleted, in one transaction.
//
// Every reference to a Lead:
//   - activities   related_type 'lead'
//   - tasks        related_type 'lead'   (incl. Campaign target Tasks)
//   - attachments  related_type 'lead'
//   - lead_events.lead_id                (score signals; no updated_at)
//   - prospects.converted_lead_id        (the Potential Customer it came from)
//   - outcome_reviews / outcome_notes    entity_type 'lead'
//   - project_briefs.lead_id             (unique: merged, not moved; mergeLeadBriefs)
//
// A source's DuplicateDismissals are dropped (they described the source).
// deals.lead_id isn't moved: a source can't have been converted (422).

var leadMergeRefs = []mergeRef{
	{key: "activities", table: "activities", column: "related_id", typeColumn: "related_type", typeValue: string(models.RelatedTypeLead)},
	{key: "tasks", table: "tasks", column: "related_id", typeColumn: "related_type", typeValue: string(models.RelatedTypeLead)},
	{key: "attachments", table: "attachments", column: "related_id", typeColumn: "related_type", typeValue: string(models.AttachmentRelatedLead)},
	{key: "prospects", table: "prospects", column: "converted_lead_id"},
	{key: "outcome_reviews", table: "outcome_reviews", column: "entity_id", typeColumn: "entity_type", typeValue: models.OutcomeEntityLead},
	{key: "outcome_notes", table: "outcome_notes", column: "entity_id", typeColumn: "entity_type", typeValue: models.OutcomeEntityLead},
}

// errMergeConvertedSource: a source Lead already became a Deal.
var errMergeConvertedSource = errors.New("merge source already converted")

func repointLeadRefs(tx *gorm.DB, targetID uint, sourceIDs []uint) (map[string]int64, error) {
	moved := map[string]int64{"total": 0}
	if err := applyMergeRefs(tx, leadMergeRefs, targetID, sourceIDs, moved); err != nil {
		return nil, err
	}
	res := tx.Exec("UPDATE lead_events SET lead_id = ? WHERE lead_id IN ?", targetID, sourceIDs)
	if res.Error != nil {
		return nil, res.Error
	}
	moved["lead_events"] = res.RowsAffected
	moved["total"] += res.RowsAffected
	if err := tx.Exec(`DELETE FROM duplicate_dismissals
		WHERE (a_type = ? AND a_id IN ?) OR (b_type = ? AND b_id IN ?)`,
		models.DuplicateKindLead, sourceIDs, models.DuplicateKindLead, sourceIDs).Error; err != nil {
		return nil, err
	}
	return moved, nil
}

// fillUintPtr sets *dst to the first non-nil value when *dst is nil.
func fillUintPtr(dst **uint, name string, filled *[]string, values []*uint) {
	if *dst != nil {
		return
	}
	for _, v := range values {
		if v != nil {
			id := *v
			*dst = &id
			*filled = append(*filled, name)
			return
		}
	}
}

// fillBool turns *dst on when it's off and any source has it on.
func fillBool(dst *bool, name string, filled *[]string, values []bool) {
	if *dst {
		return
	}
	for _, v := range values {
		if v {
			*dst = true
			*filled = append(*filled, name)
			return
		}
	}
}

// fillLeadFields folds sources into target like fillContactFields: email
// and phone identify the person, so a differing source value is a
// conflict, not copied. name, status, source, owner and the score stay
// the target's; the referrer and the business unit are taken as pairs.
func fillLeadFields(target *models.Lead, sources []*models.Lead) (filled []string, conflicts []mergeConflict) {
	filled = []string{}
	conflicts = []mergeConflict{}
	pick := func(get func(*models.Lead) string) []string { return sourceValues(sources, get) }
	pickPtr := func(get func(*models.Lead) *string) []*string { return sourceValues(sources, get) }
	pickID := func(get func(*models.Lead) *uint) []*uint { return sourceValues(sources, get) }

	fillString(&target.Email, "email", &filled, pick(func(l *models.Lead) string { return l.Email }))
	fillString(&target.Phone, "phone", &filled, pick(func(l *models.Lead) string { return l.Phone }))
	fillPtr(&target.LineID, "line_id", &filled, pickPtr(func(l *models.Lead) *string { return l.LineID }))
	fillUintPtr(&target.CompanyID, "company_id", &filled, pickID(func(l *models.Lead) *uint { return l.CompanyID }))
	fillUintPtr(&target.ContactID, "contact_id", &filled, pickID(func(l *models.Lead) *uint { return l.ContactID }))
	fillUintPtr(&target.ProspectID, "prospect_id", &filled, pickID(func(l *models.Lead) *uint { return l.ProspectID }))
	fillString(&target.Notes, "notes", &filled, pick(func(l *models.Lead) string { return l.Notes }))
	fillString(&target.JobTitle, "job_title", &filled, pick(func(l *models.Lead) string { return l.JobTitle }))
	fillString(&target.Location, "location", &filled, pick(func(l *models.Lead) string { return l.Location }))
	fillBool(&target.IsDecisionMaker, "is_decision_maker", &filled, sourceValues(sources, func(l *models.Lead) bool { return l.IsDecisionMaker }))
	fillBool(&target.BudgetIdentified, "budget_identified", &filled, sourceValues(sources, func(l *models.Lead) bool { return l.BudgetIdentified }))

	if target.BusinessUnit == nil {
		for _, s := range sources {
			if s.BusinessUnit != nil {
				bu := *s.BusinessUnit
				target.BusinessUnit = &bu
				filled = append(filled, "business_unit")
				if !blankPtr(s.BusinessUnitItem) && blankPtr(target.BusinessUnitItem) {
					item := *s.BusinessUnitItem
					target.BusinessUnitItem = &item
					filled = append(filled, "business_unit_item")
				}
				break
			}
		}
	}
	if target.ReferredByType == nil && target.ReferredByID == nil {
		for _, s := range sources {
			if s.ReferredByType != nil && s.ReferredByID != nil {
				rt, rid := *s.ReferredByType, *s.ReferredByID
				target.ReferredByType, target.ReferredByID = &rt, &rid
				filled = append(filled, "referred_by")
				break
			}
		}
	}

	for _, s := range sources {
		if !blank(s.Email) && utils.NormalizeEmail(s.Email) != utils.NormalizeEmail(target.Email) {
			conflicts = append(conflicts, mergeConflict{Field: "email", SourceID: s.ID, Value: s.Email})
		}
		if !blank(s.Phone) && utils.NormalizePhone(s.Phone) != utils.NormalizePhone(target.Phone) {
			conflicts = append(conflicts, mergeConflict{Field: "phone", SourceID: s.ID, Value: s.Phone})
		}
	}

	mergeSourceTags(&target.Tags, sources, func(l *models.Lead) pq.StringArray { return l.Tags }, &filled)
	return filled, conflicts
}

// Merge godoc
// @Summary Merge duplicate leads into this one (Admin/Sales Manager only)
// @Description Moves everything that references each source Lead (lead activities, tasks incl. campaign targets, attachments, lead events/score signals, the Potential Customer it was converted from) to the target :id, fills the target's empty fields from the sources (in source_ids order: email, phone, line_id, company_id, contact_id, prospect_id, notes, job_title, location, is_decision_maker, budget_identified, business_unit(+item), referred_by), unions tags, re-scores the target, then soft-deletes the sources. A source email/phone that differs from the target's is not copied and is listed in conflicts. A source that was converted into a Deal can't be merged (422 fields.source_ids ["converted"]); the target may be converted. Writes a lead/merged audit row on the target and lead/merged_into on each source. One transaction.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Target Lead ID (survives)"
// @Param body body mergeForm true "1-20 source Lead ids"
// @Success 200 {object} mergeResponse
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 403 {object} map[string]interface{} "Not Admin/Sales Manager"
// @Failure 404 {object} map[string]interface{} "Target or a source doesn't exist or is deleted (message lists the ids)"
// @Failure 422 {object} map[string]interface{} "source_ids empty, over 20, contains the target, has duplicates, or names a converted Lead"
// @Router /leads/{id}/merge [post]
func (h *LeadHandler) Merge(c *fiber.Ctx) error {
	targetID, sourceIDs, ok := parseMergeRequest(c, "Lead not found")
	if !ok {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	var res mergeResponse
	var target *models.Lead
	companyIDs := []*uint{}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var sources []*models.Lead
		var err error
		target, sources, err = lockMergeRows(tx, targetID, sourceIDs, func(m *models.Lead) uint { return m.ID })
		if err != nil {
			return err
		}
		for _, s := range sources {
			if s.ConvertedDealID != nil {
				return errMergeConvertedSource
			}
			companyIDs = append(companyIDs, s.CompanyID)
		}
		before := snapshotOf(target)
		sourceSnaps := snapshotsOf(sources)

		moved, err := repointLeadRefs(tx, targetID, sourceIDs)
		if err != nil {
			return err
		}
		if err := mergeLeadBriefs(tx, target, sourceIDs); err != nil {
			return err
		}
		filled, conflicts := fillLeadFields(target, sources)

		if err := softDeleteMergeSources(tx, &models.Lead{}, sourceIDs, actorID, nil); err != nil {
			return err
		}
		// The moved events and filled fields feed the score.
		if _, err := scoring.Score(tx, target, time.Now()); err != nil {
			return err
		}
		target.UpdatedBy = &actorID
		if err := tx.Save(target).Error; err != nil {
			return err
		}
		res = mergeResponse{Moved: moved, Filled: filled, Conflicts: conflicts}
		return writeMergeAudit(tx, "lead", targetID, before, sourceIDs, sourceSnaps, &res, actorID)
	})
	if err != nil {
		if errors.Is(err, errMergeConvertedSource) {
			return utils.ValidationError(c, "A source Lead was already converted into a Deal",
				map[string][]string{"source_ids": {"converted"}})
		}
		return writeMergeError(c, err, "Lead", "Failed to merge leads")
	}
	// The sources no longer count toward their Companies' Leads.
	h.rescoreCompanies(targetID, append(companyIDs, target.CompanyID)...)
	res.Target = target
	return utils.OK(c, res)
}
