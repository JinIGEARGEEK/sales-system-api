package handlers

import (
	"slices"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const entityCaseStudy = "case_study"

// CaseStudyHandler serves finished work that can be shown to a customer
// (api-system-spec.md §7.11).
type CaseStudyHandler struct {
	DB *gorm.DB
}

func NewCaseStudyHandler(db *gorm.DB) *CaseStudyHandler {
	return &CaseStudyHandler{DB: db}
}

// caseStudyForm documents the case study body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type caseStudyForm struct {
	Title      string   `json:"title"`
	ClientName string   `json:"client_name"`
	Industry   string   `json:"industry"`
	WorkTypes  []string `json:"work_types"`
	Summary    string   `json:"summary"`
	Result     string   `json:"result"`
	URL        string   `json:"url"`
	IsActive   bool     `json:"is_active"`
}

// List godoc
// @Summary List case studies (Sales roles)
// @Description Every case study, newest first, hidden ones (is_active false) included. api-system-spec.md §7.11.
// @Tags case-studies
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.CaseStudy
// @Router /case-studies [get]
func (h *CaseStudyHandler) List(c *fiber.Ctx) error {
	list := []models.CaseStudy{}
	if err := h.DB.Order("created_at DESC, id DESC").Find(&list).Error; err != nil {
		return utils.Internal(c, "Failed to list case studies")
	}
	return utils.OK(c, list)
}

// Create godoc
// @Summary Add a case study (Admin/Sales Manager/Marketing)
// @Description title is required; is_active defaults to true. Leave client_name empty for a client who doesn't want to be named.
// @Tags case-studies
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body caseStudyForm true "Case study"
// @Success 201 {object} models.CaseStudy
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /case-studies [post]
func (h *CaseStudyHandler) Create(c *fiber.Ctx) error {
	return h.save(c, &models.CaseStudy{IsActive: true}, true)
}

// Patch godoc
// @Summary Edit a case study (Admin/Sales Manager/Marketing)
// @Description Only the keys sent change.
// @Tags case-studies
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Case study ID"
// @Param body body caseStudyForm true "Fields to change"
// @Success 200 {object} models.CaseStudy
// @Failure 404 {object} map[string]interface{} "Case study not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /case-studies/{id} [patch]
func (h *CaseStudyHandler) Patch(c *fiber.Ctx) error {
	var item models.CaseStudy
	if err := utils.FindByID(c, h.DB, &item, "Case study not found"); err != nil {
		return nil
	}
	return h.save(c, &item, false)
}

func (h *CaseStudyHandler) save(c *fiber.Ctx, item *models.CaseStudy, create bool) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	action, before := "updated", snapshotOf(item)
	if create {
		action, before = "created", nil
		item.CreatedBy = &actorID
	} else {
		item.UpdatedBy = &actorID
	}
	r := newFieldReader(keys, create)
	r.text("title", models.CaseStudyMaxTitle, true, &item.Title)
	r.text("client_name", models.BriefMaxShort, false, &item.ClientName)
	r.text("industry", models.BriefMaxShort, false, &item.Industry)
	readEnumList(r, "work_types", models.ValidWorkTypes, &item.WorkTypes)
	r.text("summary", models.CaseStudyMaxSummary, false, &item.Summary)
	r.text("result", models.CaseStudyMaxResult, false, &item.Result)
	r.link("url", models.CaseStudyMaxURL, &item.URL)
	r.flag("is_active", &item.IsActive)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityCaseStudy, item.ID, action, before, snapshotOf(item), actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save the case study")
	}
	if create {
		return utils.Created(c, item)
	}
	return utils.OK(c, item)
}

// Delete godoc
// @Summary Delete a case study (Admin/Sales Manager/Marketing)
// @Description Soft delete.
// @Tags case-studies
// @Security BearerAuth
// @Param id path int true "Case study ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Case study not found"
// @Router /case-studies/{id} [delete]
func (h *CaseStudyHandler) Delete(c *fiber.Ctx) error {
	var item models.CaseStudy
	if err := utils.FindByID(c, h.DB, &item, "Case study not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&item).Update("deleted_by", actorID).Error; err != nil {
			return err
		}
		if err := tx.Delete(&item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityCaseStudy, item.ID, "deleted", snapshotOf(item), nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete the case study")
	}
	return utils.NoContent(c)
}

// caseStudyMatch is a case study and why it fits the Deal.
type caseStudyMatch struct {
	models.CaseStudy
	MatchesIndustry  bool     `json:"matches_industry"`
	MatchedWorkTypes []string `json:"matched_work_types"`
}

// matchCaseStudies ranks the case studies that fit: the same industry counts
// as two shared kinds of work. One that shares nothing is left out; equal
// scores keep their order (newest first).
func matchCaseStudies(all []models.CaseStudy, industry string, workTypes []string) []caseStudyMatch {
	matches := []caseStudyMatch{}
	for _, cs := range all {
		m := caseStudyMatch{CaseStudy: cs, MatchedWorkTypes: []string{}}
		want := strings.TrimSpace(industry)
		m.MatchesIndustry = want != "" && strings.EqualFold(want, strings.TrimSpace(cs.Industry))
		for _, w := range cs.WorkTypes {
			if slices.Contains(workTypes, w) {
				m.MatchedWorkTypes = append(m.MatchedWorkTypes, w)
			}
		}
		if m.score() > 0 {
			matches = append(matches, m)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score() > matches[j].score() })
	if len(matches) > models.CaseStudyMaxSuggestions {
		matches = matches[:models.CaseStudyMaxSuggestions]
	}
	return matches
}

func (m caseStudyMatch) score() int {
	score := len(m.MatchedWorkTypes)
	if m.MatchesIndustry {
		score += 2
	}
	return score
}

// ForDeal godoc
// @Summary Case studies that fit a Deal (Sales roles)
// @Description Up to 5 active case studies sharing the Company's industry or a kind of work in the Deal's brief, best fit first, each with matches_industry and matched_work_types. Empty when nothing fits.
// @Tags case-studies
// @Security BearerAuth
// @Produce json
// @Param id path int true "Deal ID"
// @Success 200 {array} caseStudyMatch
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Router /deals/{id}/case-studies [get]
func (h *CaseStudyHandler) ForDeal(c *fiber.Ctx) error {
	var deal models.Deal
	if err := utils.FindByID(c, h.DB, &deal, "Deal not found"); err != nil {
		return nil
	}
	brief, err := briefOwner{leadID: deal.LeadID, dealID: &deal.ID}.find(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to find case studies")
	}
	var workTypes []string
	if brief != nil {
		workTypes = brief.WorkTypes
	}
	var companies []models.Company
	if err := h.DB.Unscoped().Where("id = ?", deal.CompanyID).Limit(1).Find(&companies).Error; err != nil {
		return utils.Internal(c, "Failed to find case studies")
	}
	industry := ""
	if len(companies) > 0 {
		industry = companies[0].Industry
	}
	var all []models.CaseStudy
	if err := h.DB.Where("is_active").Order("created_at DESC, id DESC").Find(&all).Error; err != nil {
		return utils.Internal(c, "Failed to find case studies")
	}
	return utils.OK(c, matchCaseStudies(all, industry, workTypes))
}
