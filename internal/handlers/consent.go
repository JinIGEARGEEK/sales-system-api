package handlers

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// ConsentHandler records marketing consent (models.ConsentFields) on
// Contacts, Prospects (potential customers) and Leads.
//
// Unlike the records' own Update, this doesn't apply the CanWrite ownership
// rule: an unsubscribe has to be recordable whoever the record is assigned
// to, and the marketing tool that receives it usually acts as a Marketing
// user. The key still needs the resource's write scope.
type ConsentHandler struct {
	DB *gorm.DB
}

func NewConsentHandler(db *gorm.DB) *ConsentHandler {
	return &ConsentHandler{DB: db}
}

type consentForm struct {
	// MarketingConsent is required: true = opted in, false = opted out.
	MarketingConsent *bool `json:"marketing_consent"`
	// Source says where it was recorded, e.g. "newsletter_form",
	// "unsubscribe_link" (max 100 chars).
	Source string `json:"source"`
}

// update is shared by the Open API routes and the staff routes (PUT
// /{contacts,prospects,leads}/:id/consent, the detail pages' consent
// control). entityType names the audit-log entry each change writes, so
// there's a who/when/what trail for PDPA.
func (h *ConsentHandler) update(c *fiber.Ctx, model interface{}, entityType, notFound string) error {
	if err := utils.FindByID(c, h.DB, model, notFound); err != nil {
		return nil
	}
	var before struct {
		ID               uint
		MarketingConsent *bool
	}
	if err := h.DB.Model(model).Select("id, marketing_consent").Scan(&before).Error; err != nil {
		return utils.Internal(c, "Failed to read consent")
	}
	var form consentForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.MarketingConsent == nil {
		return utils.ValidationError(c, "marketing_consent (true or false) is required", map[string][]string{"marketing_consent": {"required"}})
	}
	form.Source = strings.TrimSpace(form.Source)
	if len(form.Source) > 100 {
		return utils.ValidationError(c, "source is at most 100 characters", map[string][]string{"source": {"too_long"}})
	}

	now := time.Now()
	actorID := middleware.CurrentUserID(c)
	updates := map[string]interface{}{
		"marketing_consent":  *form.MarketingConsent,
		"consent_updated_at": now,
		"consent_source":     nil,
		"updated_by":         actorID,
	}
	if form.Source != "" {
		updates["consent_source"] = form.Source
	}
	if *form.MarketingConsent {
		updates["unsubscribed_at"] = nil
	} else {
		updates["unsubscribed_at"] = now
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(model).Updates(updates).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityType, before.ID, "consent_updated",
			models.JSONMap{"marketing_consent": before.MarketingConsent},
			models.JSONMap{"marketing_consent": *form.MarketingConsent, "consent_source": updates["consent_source"]},
			actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to update consent")
	}
	if err := h.DB.First(model, c.Params("id")).Error; err != nil {
		return utils.Internal(c, "Failed to reload record")
	}
	return utils.OK(c, model)
}

// Contact godoc
// @Summary Record a Contact's marketing consent (Open API)
// @Description Sets marketing_consent (true/false), consent_updated_at (now), consent_source and unsubscribed_at (now when false, cleared when true). Not subject to Lead/potential customer ownership. Needs contacts:write.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Contact ID"
// @Param body body consentForm true "Consent"
// @Success 200 {object} models.Contact
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Failure 422 {object} map[string]interface{} "marketing_consent missing, or source too long"
// @Router /open/contacts/{id}/consent [put]
func (h *ConsentHandler) Contact(c *fiber.Ctx) error {
	return h.update(c, &models.Contact{}, "contact", "Contact not found")
}

// Prospect godoc
// @Summary Record a potential customer's marketing consent (Open API)
// @Description Same as the Contact consent endpoint. Carried over to the Lead when the potential customer is converted. Needs prospects:write.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Potential Customer ID"
// @Param body body consentForm true "Consent"
// @Success 200 {object} models.Prospect
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Failure 422 {object} map[string]interface{} "marketing_consent missing, or source too long"
// @Router /open/prospects/{id}/consent [put]
func (h *ConsentHandler) Prospect(c *fiber.Ctx) error {
	return h.update(c, &models.Prospect{}, "prospect", "Potential Customer not found")
}

// Lead godoc
// @Summary Record a Lead's marketing consent (Open API)
// @Description Same as the Contact consent endpoint. Needs leads:write.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body consentForm true "Consent"
// @Success 200 {object} models.Lead
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "marketing_consent missing, or source too long"
// @Router /open/leads/{id}/consent [put]
func (h *ConsentHandler) Lead(c *fiber.Ctx) error {
	return h.update(c, &models.Lead{}, "lead", "Lead not found")
}
