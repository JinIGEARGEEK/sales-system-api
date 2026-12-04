package handlers

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// LeadStageHandler — Admin CRUD for the configurable Lead status list (see
// LeadStage's own doc). Same shape as ProspectStageHandler: List is open to
// every role (forms and boards need it), writes are Admin-only, and Delete
// is a soft "is_active: false" flip since Leads store the status by name.
type LeadStageHandler struct {
	DB *gorm.DB
}

func NewLeadStageHandler(db *gorm.DB) *LeadStageHandler {
	return &LeadStageHandler{DB: db}
}

// leads.status is varchar(16).
const maxLeadStageNameLen = 16

// List godoc
// @Summary List Lead statuses
// @Description Returns every configured Lead status (active + inactive), ordered by sort_order.
// @Tags admin/lead-stages
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.LeadStage
// @Router /admin/lead-stages [get]
func (h *LeadStageHandler) List(c *fiber.Ctx) error {
	var stages []models.LeadStage
	if err := h.DB.Order("sort_order ASC, id ASC").Find(&stages).Error; err != nil {
		return utils.Internal(c, "Failed to list lead statuses")
	}
	return utils.OK(c, stages)
}

type leadStageForm struct {
	Name                string `json:"name"`
	SortOrder           int    `json:"sort_order"`
	IsActive            *bool  `json:"is_active"`
	IsQualifiedStage    bool   `json:"is_qualified_stage"`
	IsDisqualifiedStage bool   `json:"is_disqualified_stage"`
	IsParkedStage       bool   `json:"is_parked_stage"`
}

// validate trims the name and applies the shared stage-name rules, plus:
// "Converted" is reserved (the Overview Pipeline's derived lane), and a
// stage has at most one meaning.
func (f *leadStageForm) validate() (map[string][]string, string) {
	f.Name = strings.TrimSpace(f.Name)
	if fields, msg := stageNameFields(f.Name, maxLeadStageNameLen); fields != nil {
		return fields, msg
	}
	if strings.EqualFold(f.Name, "Converted") {
		return map[string][]string{"name": {"\"Converted\" is reserved"}}, "Converted is a reserved status"
	}
	flags := 0
	for _, on := range []bool{f.IsQualifiedStage, f.IsDisqualifiedStage, f.IsParkedStage} {
		if on {
			flags++
		}
	}
	if flags > 1 {
		return map[string][]string{"is_qualified_stage": {"conflict"}},
			"A status can be qualified, disqualified or parked — only one"
	}
	return nil, ""
}

// claimUniqueFlags clears is_qualified_stage / is_disqualified_stage from
// every other row when this save sets it — "the" qualified and disqualified
// stages are each resolved with a single lookup (utils.QualifiedLeadStage,
// DisqualifiedLeadStage). excludeID is 0 on Create.
func claimUniqueLeadStageFlags(tx *gorm.DB, stage *models.LeadStage, excludeID uint) error {
	if stage.IsQualifiedStage {
		if err := tx.Model(&models.LeadStage{}).Where("is_qualified_stage = ? AND id <> ?", true, excludeID).
			Update("is_qualified_stage", false).Error; err != nil {
			return err
		}
	}
	if stage.IsDisqualifiedStage {
		if err := tx.Model(&models.LeadStage{}).Where("is_disqualified_stage = ? AND id <> ?", true, excludeID).
			Update("is_disqualified_stage", false).Error; err != nil {
			return err
		}
	}
	return nil
}

// Create godoc
// @Summary Create a Lead status
// @Description Admin-only. Name ≤ 16 characters, unique; "Converted" is reserved. At most one of is_qualified_stage / is_disqualified_stage / is_parked_stage; setting is_qualified_stage or is_disqualified_stage clears it from every other status.
// @Tags admin/lead-stages
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body leadStageForm true "Status fields"
// @Success 201 {object} models.LeadStage
// @Failure 422 {object} map[string]interface{}
// @Router /admin/lead-stages [post]
func (h *LeadStageHandler) Create(c *fiber.Ctx) error {
	var form leadStageForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields, msg := form.validate(); fields != nil {
		return utils.ValidationError(c, msg, fields)
	}
	if taken, err := stageNameTaken(h.DB, &models.LeadStage{}, form.Name, 0); err != nil {
		return utils.Internal(c, "Failed to check status name")
	} else if taken {
		return utils.ValidationError(c, "Status name already in use", map[string][]string{"name": {"Name is already in use"}})
	}
	staleDays, _, staleFields := staleDaysFromBody(c)
	if staleFields != nil {
		return utils.ValidationError(c, "stale_days is invalid", staleFields)
	}
	description, _, descriptionFields := stageDescriptionFromBody(c)
	if descriptionFields != nil {
		return utils.ValidationError(c, "description is invalid", descriptionFields)
	}

	actorID := middleware.CurrentUserID(c)
	stage := models.LeadStage{
		Name: form.Name, SortOrder: form.SortOrder,
		IsActive:         form.IsActive == nil || *form.IsActive,
		IsQualifiedStage: form.IsQualifiedStage, IsDisqualifiedStage: form.IsDisqualifiedStage, IsParkedStage: form.IsParkedStage,
		StaleDays: staleDays, Description: description,
	}
	stage.CreatedBy = &actorID
	stage.UpdatedBy = &actorID

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := claimUniqueLeadStageFlags(tx, &stage, 0); err != nil {
			return err
		}
		// CreateKeepingFalse: IsActive is NOT NULL DEFAULT true, which a
		// plain Create would apply over an explicit false.
		return utils.CreateKeepingFalse(tx, &stage)
	})
	if err != nil {
		return utils.ValidationError(c, "Status name already in use", map[string][]string{"name": {"Name is already in use"}})
	}
	InvalidateDashboardCache() // the Lead summary counts by these flags
	return utils.Created(c, stage)
}

// Update godoc
// @Summary Update a Lead status
// @Description Admin-only. Same rules as Create. A rename carries over to every Lead with that status and to lead-scoring criteria that match it.
// @Tags admin/lead-stages
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead status ID"
// @Param body body leadStageForm true "Status fields"
// @Success 200 {object} models.LeadStage
// @Failure 404 {object} map[string]interface{}
// @Failure 422 {object} map[string]interface{}
// @Router /admin/lead-stages/{id} [patch]
func (h *LeadStageHandler) Update(c *fiber.Ctx) error {
	var stage models.LeadStage
	if err := utils.FindByID(c, h.DB, &stage, "Lead status not found"); err != nil {
		return nil
	}

	var form leadStageForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields, msg := form.validate(); fields != nil {
		return utils.ValidationError(c, msg, fields)
	}
	if taken, err := stageNameTaken(h.DB, &models.LeadStage{}, form.Name, stage.ID); err != nil {
		return utils.Internal(c, "Failed to check status name")
	} else if taken {
		return utils.ValidationError(c, "Status name already in use", map[string][]string{"name": {"Name is already in use"}})
	}
	staleDays, staleDaysSent, staleFields := staleDaysFromBody(c)
	if staleFields != nil {
		return utils.ValidationError(c, "stale_days is invalid", staleFields)
	}
	description, descriptionSent, descriptionFields := stageDescriptionFromBody(c)
	if descriptionFields != nil {
		return utils.ValidationError(c, "description is invalid", descriptionFields)
	}

	oldName := stage.Name
	stage.Name, stage.SortOrder = form.Name, form.SortOrder
	stage.IsQualifiedStage, stage.IsDisqualifiedStage, stage.IsParkedStage = form.IsQualifiedStage, form.IsDisqualifiedStage, form.IsParkedStage
	if form.IsActive != nil {
		stage.IsActive = *form.IsActive
	}
	if staleDaysSent {
		stage.StaleDays = staleDays
	}
	if descriptionSent {
		stage.Description = description
	}
	actorID := middleware.CurrentUserID(c)
	stage.UpdatedBy = &actorID

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := claimUniqueLeadStageFlags(tx, &stage, stage.ID); err != nil {
			return err
		}
		if err := tx.Save(&stage).Error; err != nil {
			return err
		}
		if oldName == stage.Name {
			return nil
		}
		// Leads store their status by name — carry them along, and the
		// scoring rules that match on it, so scores don't silently change.
		if err := renameStageReferences(tx, &models.Lead{}, "status", oldName, stage.Name); err != nil {
			return err
		}
		return tx.Model(&models.LeadScoringCriterion{}).Unscoped().
			Where("field = ? AND match_value = ?", "status", oldName).
			UpdateColumn("match_value", stage.Name).Error
	})
	if err != nil {
		return utils.Internal(c, "Failed to update lead status")
	}
	InvalidateDashboardCache()
	return utils.OK(c, stage)
}

// Delete godoc
// @Summary Deactivate a Lead status
// @Description Admin-only. Soft-delete (is_active: false) — existing Leads keep the name; new saves can't pick it.
// @Tags admin/lead-stages
// @Security BearerAuth
// @Param id path int true "Lead status ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{}
// @Router /admin/lead-stages/{id} [delete]
func (h *LeadStageHandler) Delete(c *fiber.Ctx) error {
	var stage models.LeadStage
	if err := utils.FindByID(c, h.DB, &stage, "Lead status not found"); err != nil {
		return nil
	}
	stage.IsActive = false
	actorID := middleware.CurrentUserID(c)
	stage.DeletedBy = &actorID
	if err := h.DB.Save(&stage).Error; err != nil {
		return utils.Internal(c, "Failed to deactivate lead status")
	}
	InvalidateDashboardCache()
	return utils.NoContent(c)
}
