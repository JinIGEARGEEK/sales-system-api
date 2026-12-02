package handlers

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// APIKeyHandler manages models.APIKey — the credentials external integrations
// use against the /open/* group (see middleware.RequireAPIKey). Admin-only,
// same access level as every other /admin/* config resource.
type APIKeyHandler struct {
	DB *gorm.DB
}

func NewAPIKeyHandler(db *gorm.DB) *APIKeyHandler {
	return &APIKeyHandler{DB: db}
}

// List godoc
// @Summary List API keys (Admin only)
// @Description Returns every API key's metadata — never the raw secret, which is only ever shown once at Create.
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Paginated API key list (data, page, per_page, total)"
// @Router /admin/api-keys [get]
func (h *APIKeyHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.APIKey{})

	var total int64
	query.Count(&total)

	var keys []models.APIKey
	if err := query.Order("created_at DESC").Limit(perPage).Offset(offset).Find(&keys).Error; err != nil {
		return utils.Internal(c, "Failed to list API keys")
	}
	return utils.List(c, keys, page, perPage, total)
}

type apiKeyForm struct {
	Name        string `json:"name"`
	OwnerUserID uint   `json:"owner_user_id"`
	// Preset expands to models.APIKeyScopePresets[preset]; Scopes are added
	// to it. Neither given: the key gets models.LegacyAPIKeyScopes.
	Preset string   `json:"preset"`
	Scopes []string `json:"scopes"`
}

// resolveScopes turns a preset name plus explicit scopes into the stored
// list, 422-ing an unknown preset or scope. Neither given: Legacy.
func resolveScopes(c *fiber.Ctx, preset string, scopes []string) ([]string, error) {
	var out []string
	if preset != "" {
		p, ok := models.APIKeyScopePresets[preset]
		if !ok {
			_ = utils.ValidationError(c, "preset must be one of expense, marketing, operations, legacy", map[string][]string{"preset": {"invalid"}})
			return nil, utils.ErrHandled
		}
		out = append(out, p...)
	}
	for _, s := range scopes {
		if !models.IsValidAPIKeyScope(s) {
			_ = utils.ValidationError(c, "unknown scope "+s, map[string][]string{"scopes": {"invalid"}})
			return nil, utils.ErrHandled
		}
		out = append(out, s)
	}
	if preset == "" && len(scopes) == 0 {
		out = models.LegacyAPIKeyScopes
	}
	return models.NormalizeScopes(out), nil
}

// Create godoc
// @Summary Create an API key (Admin only)
// @Description Creates a new open-API key acting as owner_user_id (must be an active existing User — the key inherits that user's role and attributes created_by/updated_by to them on every /open/* write). preset (expense, marketing, operations, legacy) and/or scopes choose what the key may call; with neither, it gets the legacy scope set. Returns the raw key in the "key" field — shown exactly once; only its hash is ever persisted.
// @Tags admin
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body apiKeyForm true "API key fields"
// @Success 201 {object} map[string]interface{} "Created key metadata plus the one-time raw key"
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 422 {object} map[string]interface{} "Missing fields, unknown/inactive owner_user_id, or an unknown preset/scope"
// @Router /admin/api-keys [post]
func (h *APIKeyHandler) Create(c *fiber.Ctx) error {
	var form apiKeyForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" || form.OwnerUserID == 0 {
		return utils.ValidationError(c, "name and owner_user_id are required", map[string][]string{
			"name":          {"required"},
			"owner_user_id": {"required"},
		})
	}

	var owner models.User
	if err := h.DB.First(&owner, form.OwnerUserID).Error; err != nil {
		return utils.ValidationError(c, "owner_user_id does not match an existing User", map[string][]string{"owner_user_id": {"invalid"}})
	}
	if !owner.IsActive {
		return utils.ValidationError(c, "owner_user_id must be an active User", map[string][]string{"owner_user_id": {"invalid"}})
	}

	scopes, err := resolveScopes(c, form.Preset, form.Scopes)
	if err != nil {
		return nil
	}

	raw, hash, err := utils.GenerateAPIKey()
	if err != nil {
		return utils.Internal(c, "Failed to generate API key")
	}

	actorID := middleware.CurrentUserID(c)
	key := models.APIKey{
		Name:        form.Name,
		KeyHash:     hash,
		KeyPrefix:   raw[:utils.APIKeyPrefixLen],
		OwnerUserID: form.OwnerUserID,
		IsActive:    true,
		CreatedBy:   &actorID,
		Scopes:      scopes,
	}
	if err := h.DB.Create(&key).Error; err != nil {
		return utils.Internal(c, "Failed to create API key")
	}

	return utils.Created(c, fiber.Map{
		"api_key": key,
		// key is the only time the raw secret is ever returned — not
		// recoverable afterward, same as a generated password.
		"key": raw,
	})
}

// Revoke godoc
// @Summary Revoke an API key (Admin only)
// @Description Deactivates a key immediately (RequireAPIKey rejects it within apiKeyCacheTTL at the latest) without deleting its row, so its audit trail (who created it, who revoked it, when) is preserved.
// @Tags admin
// @Security BearerAuth
// @Param id path int true "API key ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "API key not found"
// @Router /admin/api-keys/{id}/revoke [post]
func (h *APIKeyHandler) Revoke(c *fiber.Ctx) error {
	var key models.APIKey
	if err := utils.FindByID(c, h.DB, &key, "API key not found"); err != nil {
		return nil
	}

	actorID := middleware.CurrentUserID(c)
	now := time.Now()
	key.IsActive = false
	key.RevokedAt = &now
	key.RevokedBy = &actorID
	if err := h.DB.Save(&key).Error; err != nil {
		return utils.Internal(c, "Failed to revoke API key")
	}
	middleware.InvalidateAPIKeyCache(key.KeyHash)
	return utils.NoContent(c)
}

type apiKeyScopesForm struct {
	Preset string   `json:"preset"`
	Scopes []string `json:"scopes"`
}

// UpdateScopes godoc
// @Summary Replace an API key's scopes (Admin only)
// @Description Replaces the key's scope list with preset (if given) plus scopes. Takes effect on this instance at once and on others within the 30s key cache.
// @Tags admin
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "API key ID"
// @Param body body apiKeyScopesForm true "preset and/or scopes"
// @Success 200 {object} models.APIKey
// @Failure 404 {object} map[string]interface{} "API key not found"
// @Failure 422 {object} map[string]interface{} "Unknown preset or scope"
// @Router /admin/api-keys/{id}/scopes [put]
func (h *APIKeyHandler) UpdateScopes(c *fiber.Ctx) error {
	var key models.APIKey
	if err := utils.FindByID(c, h.DB, &key, "API key not found"); err != nil {
		return nil
	}
	var form apiKeyScopesForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	scopes, err := resolveScopes(c, form.Preset, form.Scopes)
	if err != nil {
		return nil
	}
	if err := h.DB.Model(&key).Update("scopes", pq.StringArray(scopes)).Error; err != nil {
		return utils.Internal(c, "Failed to update API key scopes")
	}
	key.Scopes = scopes
	middleware.InvalidateAPIKeyCache(key.KeyHash)
	return utils.OK(c, key)
}

// Scopes godoc
// @Summary List grantable API key scopes and presets (Admin only)
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "scopes, presets"
// @Router /admin/api-keys/scopes [get]
func (h *APIKeyHandler) Scopes(c *fiber.Ctx) error {
	return utils.OK(c, fiber.Map{"scopes": models.ValidAPIKeyScopes, "presets": models.APIKeyScopePresets})
}

// Logs godoc
// @Summary List a key's Open API write history (Admin only)
// @Description Returns this key's POST/PUT calls against /open/companies and /open/contacts (see models.OpenAPIRequestLog) — distinct from /audit-log, whose actor is the key's owner USER (several keys can share one owner), so this is the only place "which specific integration made this change" is answerable.
// @Tags admin
// @Security BearerAuth
// @Produce json
// @Param id path int true "API key ID"
// @Success 200 {object} map[string]interface{} "Paginated request-log list (data, page, per_page, total)"
// @Failure 404 {object} map[string]interface{} "API key not found"
// @Router /admin/api-keys/{id}/logs [get]
func (h *APIKeyHandler) Logs(c *fiber.Ctx) error {
	var key models.APIKey
	if err := utils.FindByID(c, h.DB, &key, "API key not found"); err != nil {
		return nil
	}

	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.OpenAPIRequestLog{}).Where("api_key_id = ?", key.ID)

	var total int64
	query.Count(&total)

	var logs []models.OpenAPIRequestLog
	if err := query.Order("created_at DESC").Limit(perPage).Offset(offset).Find(&logs).Error; err != nil {
		return utils.Internal(c, "Failed to list API key logs")
	}
	return utils.List(c, logs, page, perPage, total)
}
