package handlers

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// WebhookHandler manages outbound webhook subscriptions (Admin only, under
// /admin/webhooks). Delivery itself is internal/webhooks.
type WebhookHandler struct {
	DB *gorm.DB
	// AllowHTTP accepts plain-http URLs (development / WEBHOOK_ALLOW_PRIVATE_URLS).
	AllowHTTP bool
}

func NewWebhookHandler(db *gorm.DB, allowHTTP bool) *WebhookHandler {
	return &WebhookHandler{DB: db, AllowHTTP: allowHTTP}
}

// Events godoc
// @Summary List webhook event names (Admin only)
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Success 200 {array} string
// @Router /admin/webhooks/events [get]
func (h *WebhookHandler) Events(c *fiber.Ctx) error {
	return utils.OK(c, models.WebhookEvents)
}

// List godoc
// @Summary List webhook subscriptions (Admin only)
// @Description Secrets are never returned here, only at create/rotate.
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.WebhookSubscription
// @Router /admin/webhooks [get]
func (h *WebhookHandler) List(c *fiber.Ctx) error {
	var subs []models.WebhookSubscription
	if err := h.DB.Order("id ASC").Find(&subs).Error; err != nil {
		return utils.Internal(c, "Failed to list webhooks")
	}
	return utils.OK(c, subs)
}

type webhookForm struct {
	Name     string   `json:"name"`
	URL      string   `json:"url"`
	Events   []string `json:"events"`
	IsActive *bool    `json:"is_active"`
}

func (h *WebhookHandler) validate(c *fiber.Ctx, form *webhookForm, partial bool) bool {
	// partial (PATCH): an omitted field is left alone, so only fields that
	// were sent are checked.
	fields := map[string][]string{}
	form.Name = strings.TrimSpace(form.Name)
	form.URL = strings.TrimSpace(form.URL)
	if !partial && form.Name == "" {
		fields["name"] = []string{"required"}
	}
	if (!partial || form.URL != "") && webhooks.ValidateURL(form.URL, h.AllowHTTP) != nil {
		fields["url"] = []string{"invalid"}
	}
	if !partial || form.Events != nil {
		if len(form.Events) == 0 {
			fields["events"] = []string{"required"}
		}
		for _, e := range form.Events {
			if !models.IsValidWebhookEvent(e) {
				fields["events"] = []string{"invalid"}
				break
			}
		}
	}
	if len(fields) > 0 {
		_ = utils.ValidationError(c, "name, an https url and at least one known event (or \"*\") are required", fields)
		return false
	}
	return true
}

// Create godoc
// @Summary Create a webhook subscription (Admin only)
// @Description Registers url to receive events (names from GET /admin/webhooks/events, or "*" for all). url must be https outside development. Returns the signing secret in "secret" — shown only here and on rotate.
// @Tags admin
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body webhookForm true "name, url, events"
// @Success 201 {object} map[string]interface{} "webhook, secret"
// @Failure 422 {object} map[string]interface{} "Missing name, bad url, or unknown event"
// @Router /admin/webhooks [post]
func (h *WebhookHandler) Create(c *fiber.Ctx) error {
	var form webhookForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if !h.validate(c, &form, false) {
		return nil
	}
	secret, err := webhooks.GenerateSecret()
	if err != nil {
		return utils.Internal(c, "Failed to generate secret")
	}
	actor := middleware.CurrentUserID(c)
	sub := models.WebhookSubscription{
		Name: form.Name, URL: form.URL, Secret: secret,
		Events: pq.StringArray(models.SortedUnique(form.Events)), IsActive: true, CreatedBy: &actor,
	}
	if form.IsActive != nil {
		sub.IsActive = *form.IsActive
	}
	if err := h.DB.Create(&sub).Error; err != nil {
		return utils.Internal(c, "Failed to create webhook")
	}
	return utils.Created(c, fiber.Map{"webhook": sub, "secret": secret})
}

// Update godoc
// @Summary Change a webhook subscription (Admin only)
// @Description Partial: only name, url, events and is_active that are sent change.
// @Tags admin
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Webhook ID"
// @Param body body webhookForm true "Fields to change"
// @Success 200 {object} models.WebhookSubscription
// @Failure 404 {object} map[string]interface{} "Webhook not found"
// @Failure 422 {object} map[string]interface{} "Bad url or unknown event"
// @Router /admin/webhooks/{id} [patch]
func (h *WebhookHandler) Update(c *fiber.Ctx) error {
	var sub models.WebhookSubscription
	if err := utils.FindByID(c, h.DB, &sub, "Webhook not found"); err != nil {
		return nil
	}
	var form webhookForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if !h.validate(c, &form, true) {
		return nil
	}
	if form.Name != "" {
		sub.Name = form.Name
	}
	if form.URL != "" {
		sub.URL = form.URL
	}
	if form.Events != nil {
		sub.Events = pq.StringArray(models.SortedUnique(form.Events))
	}
	if form.IsActive != nil {
		sub.IsActive = *form.IsActive
	}
	if err := h.DB.Save(&sub).Error; err != nil {
		return utils.Internal(c, "Failed to update webhook")
	}
	return utils.OK(c, sub)
}

// RotateSecret godoc
// @Summary Rotate a webhook's signing secret (Admin only)
// @Description Issues a new secret, used for every delivery from now on (including retries of earlier events). Returned once.
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Param id path int true "Webhook ID"
// @Success 200 {object} map[string]interface{} "webhook, secret"
// @Failure 404 {object} map[string]interface{} "Webhook not found"
// @Router /admin/webhooks/{id}/rotate-secret [post]
func (h *WebhookHandler) RotateSecret(c *fiber.Ctx) error {
	var sub models.WebhookSubscription
	if err := utils.FindByID(c, h.DB, &sub, "Webhook not found"); err != nil {
		return nil
	}
	secret, err := webhooks.GenerateSecret()
	if err != nil {
		return utils.Internal(c, "Failed to generate secret")
	}
	if err := h.DB.Model(&sub).Update("secret", secret).Error; err != nil {
		return utils.Internal(c, "Failed to rotate secret")
	}
	return utils.OK(c, fiber.Map{"webhook": sub, "secret": secret})
}

// Delete godoc
// @Summary Delete a webhook subscription (Admin only)
// @Description Removes the subscription and its delivery history.
// @Tags admin
// @Security BearerAuth
// @Param id path int true "Webhook ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Webhook not found"
// @Router /admin/webhooks/{id} [delete]
func (h *WebhookHandler) Delete(c *fiber.Ctx) error {
	var sub models.WebhookSubscription
	if err := utils.FindByID(c, h.DB, &sub, "Webhook not found"); err != nil {
		return nil
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("subscription_id = ?", sub.ID).Delete(&models.WebhookDelivery{}).Error; err != nil {
			return err
		}
		return tx.Delete(&sub).Error
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete webhook")
	}
	return utils.NoContent(c)
}

// Deliveries godoc
// @Summary List a webhook's deliveries (Admin only)
// @Description Newest first, filterable by status (pending, delivered, failed) and event.
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Param id path int true "Webhook ID"
// @Param status query string false "pending, delivered or failed"
// @Param event query string false "Event name"
// @Success 200 {object} map[string]interface{} "Paginated delivery list"
// @Failure 404 {object} map[string]interface{} "Webhook not found"
// @Router /admin/webhooks/{id}/deliveries [get]
func (h *WebhookHandler) Deliveries(c *fiber.Ctx) error {
	var sub models.WebhookSubscription
	if err := utils.FindByID(c, h.DB, &sub, "Webhook not found"); err != nil {
		return nil
	}
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.WebhookDelivery{}).Where("subscription_id = ?", sub.ID)
	if v := c.Query("status"); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := c.Query("event"); v != "" {
		query = query.Where("event = ?", v)
	}
	var total int64
	query.Count(&total)
	var rows []models.WebhookDelivery
	if err := query.Order("id DESC").Limit(perPage).Offset(offset).Find(&rows).Error; err != nil {
		return utils.Internal(c, "Failed to list deliveries")
	}
	return utils.List(c, rows, page, perPage, total)
}

// Test godoc
// @Summary Send a test event (Admin only)
// @Description Queues a webhook.ping delivery to this subscription, whatever its event list. Delivered within a few seconds; check GET /admin/webhooks/:id/deliveries.
// @Tags admin
// @Security BearerAuth
// @Param id path int true "Webhook ID"
// @Success 202 "Accepted"
// @Failure 404 {object} map[string]interface{} "Webhook not found"
// @Router /admin/webhooks/{id}/test [post]
func (h *WebhookHandler) Test(c *fiber.Ctx) error {
	var sub models.WebhookSubscription
	if err := utils.FindByID(c, h.DB, &sub, "Webhook not found"); err != nil {
		return nil
	}
	if err := webhooks.EmitTo(h.DB, sub.ID, models.EventWebhookPing, fiber.Map{"webhook_id": sub.ID}); err != nil {
		return utils.Internal(c, "Failed to queue test event")
	}
	return c.SendStatus(fiber.StatusAccepted)
}

// Redeliver godoc
// @Summary Retry a webhook delivery now (Admin only)
// @Description Puts a delivery (typically a failed one) back in the queue with a fresh set of attempts.
// @Tags admin
// @Security BearerAuth
// @Param id path int true "Webhook ID"
// @Param deliveryId path int true "Delivery ID"
// @Success 202 "Accepted"
// @Failure 404 {object} map[string]interface{} "Delivery not found"
// @Router /admin/webhooks/{id}/deliveries/{deliveryId}/redeliver [post]
func (h *WebhookHandler) Redeliver(c *fiber.Ctx) error {
	res := h.DB.Model(&models.WebhookDelivery{}).
		Where("id = ? AND subscription_id = ?", c.Params("deliveryId"), c.Params("id")).
		Updates(map[string]interface{}{
			"status": models.WebhookDeliveryPending, "attempts": 0,
			"next_attempt_at": time.Now(), "last_error": "",
		})
	if res.Error != nil {
		return utils.Internal(c, "Failed to requeue delivery")
	}
	if res.RowsAffected == 0 {
		return utils.NotFound(c, "Delivery not found")
	}
	return c.SendStatus(fiber.StatusAccepted)
}
