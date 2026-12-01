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

// LeadEventHandler records marketing/buying signals against a Lead
// (models.LeadEvent) — the input for event-based scoring criteria. Logged by
// hand from the Lead page, or sent by a website/marketing tool through the
// Open API.
type LeadEventHandler struct {
	DB *gorm.DB
}

func NewLeadEventHandler(db *gorm.DB) *LeadEventHandler {
	return &LeadEventHandler{DB: db}
}

// List godoc
// @Summary List a Lead's events (Sales pipeline roles)
// @Description Newest first (by occurred_at).
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {array} models.LeadEvent
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/events [get]
func (h *LeadEventHandler) List(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	events := []models.LeadEvent{}
	if err := h.DB.Where("lead_id = ?", lead.ID).Order("occurred_at DESC, id DESC").Limit(500).Find(&events).Error; err != nil {
		return utils.Internal(c, "Failed to list lead events")
	}
	return utils.OK(c, events)
}

type leadEventForm struct {
	Type       models.LeadEventType `json:"type"`
	Note       string               `json:"note"`
	OccurredAt *time.Time           `json:"occurred_at"`
}

// Create godoc
// @Summary Record a Lead event (Sales pipeline roles; also Open API)
// @Description Records a signal (email_open, email_click, website_visit, case_study_download, whitepaper_download, webinar_attended, pricing_page_visit, demo_request, contact_sales, trial_signup, enterprise_plan_view, competitor_comparison_view, integration_docs_view, product_category_search, unsubscribe, email_bounced) and rescores the Lead. occurred_at defaults to now and can't be in the future.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body leadEventForm true "Event"
// @Success 201 {object} models.LeadEvent
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "Unknown type, or occurred_at in the future"
// @Router /leads/{id}/events [post]
func (h *LeadEventHandler) Create(c *fiber.Ctx) error {
	return h.create(c, "manual")
}

// CreateFromAPI is Create for the Open API (source "api").
func (h *LeadEventHandler) CreateFromAPI(c *fiber.Ctx) error {
	return h.create(c, "api")
}

func (h *LeadEventHandler) create(c *fiber.Ctx, source string) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	var form leadEventForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if _, ok := models.LeadEventTypes[form.Type]; !ok {
		return utils.ValidationError(c, "type is not a known lead event type", map[string][]string{"type": {"invalid"}})
	}
	now := time.Now()
	occurred := now
	if form.OccurredAt != nil {
		if form.OccurredAt.After(now.Add(time.Minute)) {
			return utils.ValidationError(c, "occurred_at cannot be in the future", map[string][]string{"occurred_at": {"invalid"}})
		}
		occurred = *form.OccurredAt
	}
	actorID := middleware.CurrentUserID(c)
	event := models.LeadEvent{
		LeadID: lead.ID, Type: form.Type, Note: strings.TrimSpace(form.Note),
		OccurredAt: occurred, Source: source, CreatedByID: &actorID,
	}
	if err := h.DB.Create(&event).Error; err != nil {
		return utils.Internal(c, "Failed to record lead event")
	}
	h.rescore(lead.ID)
	return utils.Created(c, event)
}

// Delete godoc
// @Summary Delete a Lead event (Sales pipeline roles)
// @Description Hard delete; the recorder or a manager-level role only. Rescores the Lead.
// @Tags leads
// @Security BearerAuth
// @Param id path int true "Lead ID"
// @Param eventId path int true "Event ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not the recorder"
// @Failure 404 {object} map[string]interface{} "Event not found"
// @Router /leads/{id}/events/{eventId} [delete]
func (h *LeadEventHandler) Delete(c *fiber.Ctx) error {
	var event models.LeadEvent
	if err := h.DB.Where("id = ? AND lead_id = ?", c.Params("eventId"), c.Params("id")).First(&event).Error; err != nil {
		return utils.NotFound(c, "Lead event not found")
	}
	if !CanWrite(c, event.CreatedByID) {
		return utils.Forbidden(c, "Not authorized to delete this event")
	}
	if err := h.DB.Delete(&event).Error; err != nil {
		return utils.Internal(c, "Failed to delete lead event")
	}
	h.rescore(event.LeadID)
	return utils.NoContent(c)
}

// rescore recomputes the Lead after its events changed. The event write
// already succeeded, so a scoring failure is logged; the daily refresh
// catches it up.
func (h *LeadEventHandler) rescore(leadID uint) {
	if err := scoring.RefreshIDs(h.DB, []uint{leadID}, time.Now()); err != nil {
		log.Printf("lead events: rescore lead %d: %v", leadID, err)
	}
}
