package handlers

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// ExternalRefHandler serves /open/external-refs: the mapping between CRM
// record ids and the ids other systems use for the same record.
type ExternalRefHandler struct {
	DB *gorm.DB
}

func NewExternalRefHandler(db *gorm.DB) *ExternalRefHandler {
	return &ExternalRefHandler{DB: db}
}

var externalSystemPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// List godoc
// @Summary Look up external id mappings (Open API)
// @Description Filters: system, resource_type, resource_id, external_id (all exact). Only mappings for resource types the key may read (its <resource>:read scope) are returned. Typical use: ?system=expense&resource_type=deal&external_id=EXP-123 to find the CRM Deal, or ?system=expense&resource_type=deal&resource_id=19 for the other way round.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Param system query string false "Your system's name, e.g. expense"
// @Param resource_type query string false "company, contact, project, product, prospect, lead, deal, quote, contract, payment, task, campaign"
// @Param resource_id query int false "CRM record id"
// @Param external_id query string false "Your system's id"
// @Success 200 {object} map[string]interface{} "Paginated mapping list"
// @Failure 403 {object} map[string]interface{} "Key lacks external_refs:read"
// @Router /open/external-refs [get]
func (h *ExternalRefHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	readable := make([]string, 0, len(models.ExternalRefResources))
	for name, r := range models.ExternalRefResources {
		if middleware.HasScope(c, r.ReadScope) {
			readable = append(readable, name)
		}
	}
	query := h.DB.Model(&models.ExternalRef{}).Where("resource_type IN ?", readable)
	if v := c.Query("system"); v != "" {
		query = query.Where("system = ?", strings.ToLower(v))
	}
	if v := c.Query("resource_type"); v != "" {
		query = query.Where("resource_type = ?", v)
	}
	if v := c.Query("resource_id"); v != "" {
		query = query.Where("resource_id = ?", v)
	}
	if v := c.Query("external_id"); v != "" {
		query = query.Where("external_id = ?", v)
	}
	var total int64
	query.Count(&total)
	var refs []models.ExternalRef
	if err := query.Order("id ASC").Limit(perPage).Offset(offset).Find(&refs).Error; err != nil {
		return utils.Internal(c, "Failed to list external refs")
	}
	return utils.List(c, refs, page, perPage, total)
}

type externalRefForm struct {
	System       string `json:"system"`
	ResourceType string `json:"resource_type"`
	ResourceID   uint   `json:"resource_id"`
	ExternalID   string `json:"external_id"`
}

// Upsert godoc
// @Summary Create or change an external id mapping (Open API)
// @Description Sets the id that system uses for one CRM record. Keyed on (system, resource_type, resource_id): sending a new external_id for the same record replaces the old one. 409 if that external_id is already mapped to a different record of the same type in the same system. The record must exist and the key needs its <resource>:read scope.
// @Tags open
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param body body externalRefForm true "Mapping"
// @Success 200 {object} models.ExternalRef
// @Failure 403 {object} map[string]interface{} "Key lacks external_refs:write or the resource's read scope"
// @Failure 404 {object} map[string]interface{} "The CRM record doesn't exist"
// @Failure 409 {object} map[string]interface{} "external_id already maps to another record"
// @Failure 422 {object} map[string]interface{} "Missing/invalid system, resource_type, resource_id or external_id"
// @Router /open/external-refs [put]
func (h *ExternalRefHandler) Upsert(c *fiber.Ctx) error {
	var form externalRefForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	form.System = strings.ToLower(strings.TrimSpace(form.System))
	form.ExternalID = strings.TrimSpace(form.ExternalID)
	fields := map[string][]string{}
	if !externalSystemPattern.MatchString(form.System) {
		fields["system"] = []string{"invalid"}
	}
	res, known := models.ExternalRefResources[form.ResourceType]
	if !known {
		fields["resource_type"] = []string{"invalid"}
	}
	if form.ResourceID == 0 {
		fields["resource_id"] = []string{"required"}
	}
	if form.ExternalID == "" || len(form.ExternalID) > 255 {
		fields["external_id"] = []string{"invalid"}
	}
	if len(fields) > 0 {
		return utils.ValidationError(c, "system (lowercase letters, digits, - or _), resource_type, resource_id and external_id are required", fields)
	}
	if !middleware.HasScope(c, res.ReadScope) {
		return utils.Forbidden(c, "This API key lacks the "+res.ReadScope+" scope")
	}

	var exists int64
	existsQuery := h.DB.Table(res.Table).Where("id = ?", form.ResourceID)
	if res.SoftDelete {
		existsQuery = existsQuery.Where("deleted_at IS NULL")
	}
	if err := existsQuery.Count(&exists).Error; err != nil {
		return utils.Internal(c, "Failed to check the record")
	}
	if exists == 0 {
		return utils.NotFound(c, "No "+form.ResourceType+" with that id")
	}

	var clash models.ExternalRef
	err := h.DB.Where("system = ? AND resource_type = ? AND external_id = ? AND resource_id <> ?",
		form.System, form.ResourceType, form.ExternalID, form.ResourceID).Take(&clash).Error
	if err == nil {
		return utils.ErrorResponse(c, fiber.StatusConflict, "CONFLICT",
			"This external_id is already mapped to "+form.ResourceType+" "+strconv.FormatUint(uint64(clash.ResourceID), 10))
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return utils.Internal(c, "Failed to check external refs")
	}

	keyID, _ := middleware.CurrentAPIKeyID(c)
	ref := models.ExternalRef{
		System: form.System, ResourceType: form.ResourceType, ResourceID: form.ResourceID,
		ExternalID: form.ExternalID, APIKeyID: &keyID,
	}
	if err := h.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "system"}, {Name: "resource_type"}, {Name: "resource_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"external_id", "api_key_id", "updated_at"}),
	}).Create(&ref).Error; err != nil {
		// A concurrent writer took the external_id between the check and here.
		return utils.ErrorResponse(c, fiber.StatusConflict, "CONFLICT", "This external_id is already mapped to another record")
	}
	var saved models.ExternalRef
	if err := h.DB.Where("system = ? AND resource_type = ? AND resource_id = ?",
		form.System, form.ResourceType, form.ResourceID).Take(&saved).Error; err != nil {
		return utils.Internal(c, "Failed to load external ref")
	}
	return utils.OK(c, saved)
}

// Delete godoc
// @Summary Remove an external id mapping (Open API)
// @Description Removes only the mapping row, never the CRM record.
// @Tags open
// @Security ApiKeyAuth
// @Param id path int true "Mapping id"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Mapping not found (or of a type the key can't read)"
// @Router /open/external-refs/{id} [delete]
func (h *ExternalRefHandler) Delete(c *fiber.Ctx) error {
	var ref models.ExternalRef
	if err := utils.FindByID(c, h.DB, &ref, "External ref not found"); err != nil {
		return nil
	}
	if res, ok := models.ExternalRefResources[ref.ResourceType]; !ok || !middleware.HasScope(c, res.ReadScope) {
		return utils.NotFound(c, "External ref not found")
	}
	if err := h.DB.Delete(&ref).Error; err != nil {
		return utils.Internal(c, "Failed to delete external ref")
	}
	return utils.NoContent(c)
}
