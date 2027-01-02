package handlers

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// ProjectBriefHandler serves the project brief on a Lead and on a Deal
// (api-system-spec.md §7.11). Both sides reach the same row.
type ProjectBriefHandler struct {
	DB *gorm.DB
}

func NewProjectBriefHandler(db *gorm.DB) *ProjectBriefHandler {
	return &ProjectBriefHandler{DB: db}
}

// projectBriefForm documents the brief body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type projectBriefForm struct {
	Problem       string   `json:"problem"`
	Features      string   `json:"features"`
	Users         string   `json:"users"`
	WorkTypes     []string `json:"work_types"`
	Platforms     []string `json:"platforms"`
	Integrations  string   `json:"integrations"`
	Budget        string   `json:"budget"`
	Deadline      *string  `json:"deadline"`
	DecisionMaker string   `json:"decision_maker"`
}

// briefOwner is the pair a brief may hang on: a Lead, a Deal, or a Lead and
// the Deal it became.
type briefOwner struct {
	leadID *uint
	dealID *uint
}

// find loads the owner's brief, nil when there is none. A brief that belongs
// to another Deal made from the same Lead isn't this Deal's.
func (o briefOwner) find(db *gorm.DB) (*models.ProjectBrief, error) {
	q := db.Model(&models.ProjectBrief{})
	switch {
	case o.leadID != nil && o.dealID != nil:
		q = q.Where("deal_id = ? OR (lead_id = ? AND deal_id IS NULL)", *o.dealID, *o.leadID)
	case o.dealID != nil:
		q = q.Where("deal_id = ?", *o.dealID)
	default:
		q = q.Where("lead_id = ?", *o.leadID)
	}
	var rows []models.ProjectBrief
	if err := q.Order("deal_id IS NULL, id").Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// lock serializes brief writes of one Lead/Deal pair.
func (o briefOwner) lock(tx *gorm.DB) error {
	key := "project_brief:"
	if o.leadID != nil {
		key += fmt.Sprintf("lead:%d", *o.leadID)
	} else {
		key += fmt.Sprintf("deal:%d", *o.dealID)
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", key).Error
}

// attach links brief to the owner. The Lead link is left out when another
// Deal's brief already holds it.
func (o briefOwner) attach(tx *gorm.DB, brief *models.ProjectBrief) error {
	if o.dealID != nil {
		brief.DealID = o.dealID
	}
	if o.leadID == nil || brief.LeadID != nil {
		return nil
	}
	var n int64
	if err := tx.Model(&models.ProjectBrief{}).Where("lead_id = ? AND id <> ?", *o.leadID, brief.ID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		brief.LeadID = o.leadID
	}
	return nil
}

func (h *ProjectBriefHandler) leadOwner(c *fiber.Ctx) (briefOwner, *uint, bool) {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return briefOwner{}, nil, false
	}
	return briefOwner{leadID: &lead.ID, dealID: lead.ConvertedDealID}, lead.AssignedTo, true
}

func (h *ProjectBriefHandler) dealOwner(c *fiber.Ctx) (briefOwner, *uint, bool) {
	var deal models.Deal
	if err := utils.FindByID(c, h.DB, &deal, "Deal not found"); err != nil {
		return briefOwner{}, nil, false
	}
	return briefOwner{leadID: deal.LeadID, dealID: &deal.ID}, deal.AssignedTo, true
}

// GetForLead godoc
// @Summary A Lead's project brief (Sales roles)
// @Description The brief, or null when nobody has written one. A converted Lead and its Deal share the same brief. api-system-spec.md §7.11.
// @Tags project-briefs
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} models.ProjectBrief
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/brief [get]
func (h *ProjectBriefHandler) GetForLead(c *fiber.Ctx) error {
	owner, _, ok := h.leadOwner(c)
	if !ok {
		return nil
	}
	return h.get(c, owner)
}

// GetForDeal godoc
// @Summary A Deal's project brief (Sales roles)
// @Description The brief, or null when nobody has written one. Includes the one written on the Lead this Deal came from. api-system-spec.md §7.11.
// @Tags project-briefs
// @Security BearerAuth
// @Produce json
// @Param id path int true "Deal ID"
// @Success 200 {object} models.ProjectBrief
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Router /deals/{id}/brief [get]
func (h *ProjectBriefHandler) GetForDeal(c *fiber.Ctx) error {
	owner, _, ok := h.dealOwner(c)
	if !ok {
		return nil
	}
	return h.get(c, owner)
}

func (h *ProjectBriefHandler) get(c *fiber.Ctx, owner briefOwner) error {
	brief, err := owner.find(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load the project brief")
	}
	return utils.OK(c, brief)
}

// SaveForLead godoc
// @Summary Save a Lead's project brief (Sales roles)
// @Description Creates the brief or changes only the keys sent. work_types and platforms are fixed lists (GET /meta/rules, scoping). Only the Lead's owner, or anyone when it has none, or a manager.
// @Tags project-briefs
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body projectBriefForm true "Brief"
// @Success 200 {object} models.ProjectBrief
// @Failure 403 {object} map[string]interface{} "Not your Lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /leads/{id}/brief [put]
func (h *ProjectBriefHandler) SaveForLead(c *fiber.Ctx) error {
	owner, assignedTo, ok := h.leadOwner(c)
	if !ok {
		return nil
	}
	return h.save(c, owner, assignedTo)
}

// SaveForDeal godoc
// @Summary Save a Deal's project brief (Sales roles)
// @Description Creates the brief or changes only the keys sent. Only the Deal's owner, or anyone when it has none, or a manager.
// @Tags project-briefs
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Deal ID"
// @Param body body projectBriefForm true "Brief"
// @Success 200 {object} models.ProjectBrief
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /deals/{id}/brief [put]
func (h *ProjectBriefHandler) SaveForDeal(c *fiber.Ctx) error {
	owner, assignedTo, ok := h.dealOwner(c)
	if !ok {
		return nil
	}
	return h.save(c, owner, assignedTo)
}

func (h *ProjectBriefHandler) save(c *fiber.Ctx, owner briefOwner, assignedTo *uint) error {
	if !CanWrite(c, assignedTo) {
		return utils.Forbidden(c, "Not authorized to modify this record's brief")
	}
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	var brief *models.ProjectBrief
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := owner.lock(tx); err != nil {
			return err
		}
		var err error
		if brief, err = owner.find(tx); err != nil {
			return err
		}
		action, before := "updated", models.JSONMap(nil)
		if brief == nil {
			action, brief = "created", &models.ProjectBrief{}
		} else {
			before = snapshotOf(brief)
		}
		r := newFieldReader(keys, false)
		r.text("problem", models.BriefMaxText, false, &brief.Problem)
		r.text("features", models.BriefMaxText, false, &brief.Features)
		r.text("users", models.BriefMaxText, false, &brief.Users)
		readEnumList(r, "work_types", models.ValidWorkTypes, &brief.WorkTypes)
		readEnumList(r, "platforms", models.ValidBriefPlatforms, &brief.Platforms)
		r.text("integrations", models.BriefMaxText, false, &brief.Integrations)
		r.text("budget", models.BriefMaxShort, false, &brief.Budget)
		r.date("deadline", &brief.Deadline)
		r.text("decision_maker", models.BriefMaxShort, false, &brief.DecisionMaker)
		if fields := r.failed(); fields != nil {
			_ = utils.ValidationError(c, "Validation failed", fields)
			return utils.ErrHandled
		}
		if err := owner.attach(tx, brief); err != nil {
			return err
		}
		brief.UpdatedBy = &actorID
		if err := tx.Save(brief).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "project_brief", brief.ID, action, before, snapshotOf(brief), actorID)
	})
	if err != nil {
		return handledOr(c, err, "Failed to save the project brief")
	}
	return utils.OK(c, brief)
}

// mergeLeadBriefs keeps what the merged Leads knew: the target Lead's brief
// takes the sources' answers where it has none, in source order; without a
// brief of its own it takes over the first source's.
func mergeLeadBriefs(tx *gorm.DB, target *models.Lead, sourceIDs []uint) error {
	owner := briefOwner{leadID: &target.ID, dealID: target.ConvertedDealID}
	if err := owner.lock(tx); err != nil {
		return err
	}
	brief, err := owner.find(tx)
	if err != nil {
		return err
	}
	for _, id := range sourceIDs {
		source, err := briefOwner{leadID: &id}.find(tx)
		if err != nil {
			return err
		}
		if source == nil {
			continue
		}
		if brief == nil {
			brief = source
			brief.LeadID = nil
			if err := owner.attach(tx, brief); err != nil {
				return err
			}
			continue
		}
		fillBrief(brief, source)
	}
	if brief == nil {
		return nil
	}
	return tx.Save(brief).Error
}

// fillBrief copies from's answers into brief's empty ones.
func fillBrief(brief, from *models.ProjectBrief) {
	for _, f := range []struct{ dst, src *string }{
		{&brief.Problem, &from.Problem}, {&brief.Features, &from.Features}, {&brief.Users, &from.Users},
		{&brief.Integrations, &from.Integrations}, {&brief.Budget, &from.Budget}, {&brief.DecisionMaker, &from.DecisionMaker},
	} {
		if strings.TrimSpace(*f.dst) == "" {
			*f.dst = *f.src
		}
	}
	for _, f := range []struct{ dst, src *pq.StringArray }{{&brief.WorkTypes, &from.WorkTypes}, {&brief.Platforms, &from.Platforms}} {
		if len(*f.dst) == 0 {
			*f.dst = *f.src
		}
	}
	if brief.Deadline == nil {
		brief.Deadline = from.Deadline
	}
}
