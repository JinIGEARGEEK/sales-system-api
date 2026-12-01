package handlers

import (
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// LeadScoringCriteriaHandler — Admin CRUD for the configurable lead-scoring
// rule list (FR-CRM-006). Mirrors PipelineStageHandler/LeadSourceHandler:
// List/Create/Update/Delete, Delete being a soft "is_active: false" flip.
type LeadScoringCriteriaHandler struct {
	DB *gorm.DB
}

func NewLeadScoringCriteriaHandler(db *gorm.DB) *LeadScoringCriteriaHandler {
	return &LeadScoringCriteriaHandler{DB: db}
}

// List — GET /admin/lead-scoring-criteria. Always returns every row (active
// + inactive) — the admin config page needs to manage both.
func (h *LeadScoringCriteriaHandler) List(c *fiber.Ctx) error {
	var criteria []models.LeadScoringCriterion
	if err := h.DB.Order("id ASC").Find(&criteria).Error; err != nil {
		return utils.Internal(c, "Failed to list lead scoring criteria")
	}
	return utils.OK(c, criteria)
}

type leadScoringCriterionForm struct {
	Name       string                   `json:"name"`
	Field      string                   `json:"field"`
	MatchValue string                   `json:"match_value"`
	Weight     int                      `json:"weight"`
	Threshold  int                      `json:"threshold"`
	Category   models.LeadScoreCategory `json:"category"`
	Track      *models.LeadScoreTrack   `json:"track"`
	IsActive   *bool                    `json:"is_active"`
}

// Create — POST /admin/lead-scoring-criteria.
func (h *LeadScoringCriteriaHandler) Create(c *fiber.Ctx) error {
	var form leadScoringCriterionForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" {
		return utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
	}
	if !validateCriterionForm(c, &form) {
		return nil
	}

	actorID := middleware.CurrentUserID(c)
	criterion := models.LeadScoringCriterion{
		Name: form.Name, Field: form.Field, MatchValue: form.MatchValue, Weight: form.Weight,
		Threshold: form.Threshold, Category: form.Category, Track: *form.Track,
		IsActive: form.IsActive == nil || *form.IsActive,
	}
	criterion.CreatedBy = &actorID
	criterion.UpdatedBy = &actorID
	// CreateKeepingFalse: IsActive is NOT NULL DEFAULT true, which a plain
	// Create would apply over an explicit false.
	if err := utils.CreateKeepingFalse(h.DB, &criterion); err != nil {
		return utils.ValidationError(c, "Criterion name already in use", map[string][]string{"name": {"Name is already in use"}})
	}
	rescoreAllLeads(h.DB)
	return utils.Created(c, criterion)
}

// Update — PATCH /admin/lead-scoring-criteria/:id.
func (h *LeadScoringCriteriaHandler) Update(c *fiber.Ctx) error {
	var criterion models.LeadScoringCriterion
	if err := utils.FindByID(c, h.DB, &criterion, "Lead scoring criterion not found"); err != nil {
		return nil
	}

	var form leadScoringCriterionForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" {
		return utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
	}
	if !validateCriterionForm(c, &form) {
		return nil
	}

	criterion.Name, criterion.Field, criterion.MatchValue, criterion.Weight = form.Name, form.Field, form.MatchValue, form.Weight
	criterion.Threshold, criterion.Category, criterion.Track = form.Threshold, form.Category, *form.Track
	if form.IsActive != nil {
		criterion.IsActive = *form.IsActive
	}
	actorID := middleware.CurrentUserID(c)
	criterion.UpdatedBy = &actorID

	if err := h.DB.Save(&criterion).Error; err != nil {
		return utils.Internal(c, "Failed to update lead scoring criterion")
	}
	rescoreAllLeads(h.DB)
	return utils.OK(c, criterion)
}

// Delete — DELETE /admin/lead-scoring-criteria/:id. Soft-delete (is_active:
// false) rather than a hard row delete, same convention as PipelineStage.
func (h *LeadScoringCriteriaHandler) Delete(c *fiber.Ctx) error {
	var criterion models.LeadScoringCriterion
	if err := utils.FindByID(c, h.DB, &criterion, "Lead scoring criterion not found"); err != nil {
		return nil
	}
	criterion.IsActive = false
	actorID := middleware.CurrentUserID(c)
	criterion.DeletedBy = &actorID
	if err := h.DB.Save(&criterion).Error; err != nil {
		return utils.Internal(c, "Failed to deactivate lead scoring criterion")
	}
	rescoreAllLeads(h.DB)
	return utils.NoContent(c)
}

// validateCriterionForm checks the field is one of models.LeadScoringFields
// and fills/validates the rest against it: match_value (required where the
// field compares against one — an event type must be a known one — and
// cleared otherwise), threshold (0 where unused), category (defaults to the
// field's first allowed one) and track (defaults by field/event type when
// omitted; "" is an explicit "no track"). Writes the 422 itself and returns
// false on failure.
func validateCriterionForm(c *fiber.Ctx, form *leadScoringCriterionForm) bool {
	fail := func(field, code, msg string) bool {
		_ = utils.ValidationError(c, msg, map[string][]string{field: {code}})
		return false
	}
	if form.Field == "" {
		return fail("field", "required", "field is required")
	}
	spec, ok := models.LeadScoringFields[form.Field]
	if !ok {
		return fail("field", "invalid", "field is not a known scoring field")
	}
	form.MatchValue = strings.TrimSpace(form.MatchValue)
	if !spec.NeedsMatchValue {
		form.MatchValue = ""
	} else if form.MatchValue == "" {
		return fail("match_value", "required", "match_value is required for this field")
	} else if form.Field == "event" {
		if _, known := models.LeadEventTypes[models.LeadEventType(form.MatchValue)]; !known {
			return fail("match_value", "invalid", "match_value is not a known event type")
		}
	}
	if spec.Threshold == models.ThresholdNone {
		form.Threshold = 0
	} else if form.Threshold < spec.MinThreshold || form.Threshold > 3650 {
		return fail("threshold", "out_of_range", "threshold is out of range for this field")
	}
	if form.Category == "" {
		form.Category = spec.Categories[0]
	}
	allowed := false
	for _, cat := range spec.Categories {
		allowed = allowed || cat == form.Category
	}
	if !allowed {
		return fail("category", "invalid", "category is not allowed for this field")
	}
	if form.Track == nil {
		track := models.DefaultTrackFor(form.Field, form.MatchValue)
		form.Track = &track
	} else if !models.IsValidLeadScoreTrack(*form.Track) {
		return fail("track", "invalid", "track must be marketing, sales or empty")
	}
	return true
}

// rescoreAllLeads recomputes every open Lead after the scoring
// configuration changed. The config write already succeeded, so a failure
// is logged and left to the daily refresh rather than failing the request.
func rescoreAllLeads(db *gorm.DB) {
	if _, err := scoring.RefreshAll(db, time.Now()); err != nil {
		log.Printf("lead scoring: rescore all leads: %v", err)
	}
	InvalidateDashboardCache()
}
