package handlers

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// CustomFieldHandler — Admin CRUD for custom field definitions on Deals,
// Companies and Contacts (FR-CRM-081). Same shape as the other Admin config
// lists: List is open to every authenticated role (forms and detail pages
// render the definitions), writes are Admin only, and Delete deactivates.
// The values themselves live on each record (custom_field_values.go).
type CustomFieldHandler struct {
	DB *gorm.DB
}

func NewCustomFieldHandler(db *gorm.DB) *CustomFieldHandler {
	return &CustomFieldHandler{DB: db}
}

const (
	maxCustomFieldLabelLen  = 100
	maxCustomFieldOptions   = 100
	maxCustomFieldOptionLen = 100
)

var customFieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,49}$`)

// List godoc
// @Summary List custom field definitions
// @Description Every custom field definition (active and inactive), ordered by entity, sort_order, id. ?entity=deal|company|contact narrows to one record type; ?active=true to active ones. Open to every authenticated role.
// @Tags admin/custom-fields
// @Security BearerAuth
// @Produce json
// @Param entity query string false "deal, company or contact"
// @Param active query bool false "true: only active definitions"
// @Success 200 {array} models.CustomFieldDefinition
// @Failure 422 {object} map[string]interface{} "Unknown entity"
// @Router /admin/custom-fields [get]
func (h *CustomFieldHandler) List(c *fiber.Ctx) error {
	query := h.DB.Model(&models.CustomFieldDefinition{})
	if entity := c.Query("entity"); entity != "" {
		if !models.IsValidCustomFieldEntity(models.CustomFieldEntity(entity)) {
			return utils.ValidationError(c, "entity is invalid", map[string][]string{"entity": {"invalid"}})
		}
		query = query.Where("entity = ?", entity)
	}
	if c.Query("active") == "true" {
		query = query.Where("is_active = ?", true)
	}
	defs := []models.CustomFieldDefinition{}
	if err := query.Order("entity ASC, sort_order ASC, id ASC").Find(&defs).Error; err != nil {
		return utils.Internal(c, "Failed to list custom fields")
	}
	return utils.OK(c, defs)
}

// customFieldForm is the Create/Update body. entity, key and type are
// Create-only: stored values are keyed by key and were validated against
// type, so an Update that sends a different one is a 422 (fields.<name>
// ["immutable"]); sending the current value, or omitting it, is fine.
type customFieldForm struct {
	Entity    models.CustomFieldEntity `json:"entity"`
	Key       string                   `json:"key"`
	Label     string                   `json:"label"`
	Type      models.CustomFieldType   `json:"type"`
	Options   []string                 `json:"options"`
	Required  bool                     `json:"required"`
	SortOrder int                      `json:"sort_order"`
	IsActive  *bool                    `json:"is_active"`
}

// normalizeOptions trims options and drops blanks; reports duplicates
// (case-insensitive) and over-long ones as invalid.
func normalizeOptions(in []string) ([]string, bool) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, o := range in {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		k := strings.ToLower(o)
		if seen[k] || utf8.RuneCountInString(o) > maxCustomFieldOptionLen {
			return nil, false
		}
		seen[k] = true
		out = append(out, o)
	}
	return out, len(out) <= maxCustomFieldOptions
}

// validate checks the fields shared by Create and Update (label, options,
// required), trimming in place. typ is the definition's type.
func (f *customFieldForm) validate(typ models.CustomFieldType) map[string][]string {
	fields := map[string][]string{}
	f.Label = strings.TrimSpace(f.Label)
	if f.Label == "" {
		fields["label"] = []string{"required"}
	} else if utf8.RuneCountInString(f.Label) > maxCustomFieldLabelLen {
		fields["label"] = []string{"too_long"}
	}
	opts, ok := normalizeOptions(f.Options)
	switch {
	case !ok:
		fields["options"] = []string{"invalid"}
	case typ == models.CustomFieldTypeSelect && len(opts) == 0:
		fields["options"] = []string{"required"}
	}
	if typ != models.CustomFieldTypeSelect {
		opts = nil
	}
	f.Options = opts
	// A required checkbox would mean "must be ticked", which isn't what
	// required means on any other field — not offered.
	if typ == models.CustomFieldTypeCheckbox && f.Required {
		fields["required"] = []string{"invalid"}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// Create godoc
// @Summary Create a custom field definition
// @Description Admin-only. entity (deal/company/contact), key (^[a-z][a-z0-9_]{0,49}$, unique per entity), label (max 100), type (text, long_text, number, date, select, checkbox) are required; a select needs at least one option (unique, max 100 chars each); a checkbox can't be required.
// @Tags admin/custom-fields
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body customFieldForm true "Definition"
// @Success 201 {object} models.CustomFieldDefinition
// @Failure 422 {object} map[string]interface{} "Validation error, or key already used on this entity (fields.key [\"duplicate\"])"
// @Router /admin/custom-fields [post]
func (h *CustomFieldHandler) Create(c *fiber.Ctx) error {
	var form customFieldForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	form.Key = strings.TrimSpace(form.Key)
	fields := form.validate(form.Type)
	if fields == nil {
		fields = map[string][]string{}
	}
	if !models.IsValidCustomFieldEntity(form.Entity) {
		fields["entity"] = []string{"invalid"}
	}
	if form.Key == "" {
		fields["key"] = []string{"required"}
	} else if !customFieldKeyPattern.MatchString(form.Key) {
		fields["key"] = []string{"invalid"}
	}
	if !models.IsValidCustomFieldType(form.Type) {
		fields["type"] = []string{"invalid"}
	}
	if len(fields) > 0 {
		return utils.ValidationError(c, "Custom field is invalid", fields)
	}
	var taken int64
	if err := h.DB.Unscoped().Model(&models.CustomFieldDefinition{}).
		Where("entity = ? AND key = ?", form.Entity, form.Key).Count(&taken).Error; err != nil {
		return utils.Internal(c, "Failed to check custom field key")
	}
	if taken > 0 {
		return utils.ValidationError(c, "Key already in use", map[string][]string{"key": {"duplicate"}})
	}

	actorID := middleware.CurrentUserID(c)
	def := models.CustomFieldDefinition{
		Entity: form.Entity, Key: form.Key, Label: form.Label, Type: form.Type,
		Options: pq.StringArray(form.Options), Required: form.Required, SortOrder: form.SortOrder,
		IsActive: form.IsActive == nil || *form.IsActive,
	}
	def.CreatedBy, def.UpdatedBy = &actorID, &actorID
	// CreateKeepingFalse: IsActive is NOT NULL DEFAULT true, which a plain
	// Create would apply over an explicit false.
	if err := utils.CreateKeepingFalse(h.DB, &def); err != nil {
		return utils.ValidationError(c, "Key already in use", map[string][]string{"key": {"duplicate"}})
	}
	return utils.Created(c, def)
}

// Update godoc
// @Summary Update a custom field definition
// @Description Admin-only. Full update of label, options, required, sort_order and (when sent) is_active. entity/key/type can't change (422 fields.<name> ["immutable"] when sent with a different value). Removing a select option or making a field required doesn't touch stored values; they're checked the next time a record's custom_fields are sent with a changed value (an unchanged stored value is accepted as is).
// @Tags admin/custom-fields
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Definition ID"
// @Param body body customFieldForm true "Definition"
// @Success 200 {object} models.CustomFieldDefinition
// @Failure 404 {object} map[string]interface{} "Custom field not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /admin/custom-fields/{id} [patch]
func (h *CustomFieldHandler) Update(c *fiber.Ctx) error {
	var def models.CustomFieldDefinition
	if err := utils.FindByID(c, h.DB, &def, "Custom field not found"); err != nil {
		return nil
	}
	var form customFieldForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	fields := form.validate(def.Type)
	if fields == nil {
		fields = map[string][]string{}
	}
	if form.Entity != "" && form.Entity != def.Entity {
		fields["entity"] = []string{"immutable"}
	}
	if k := strings.TrimSpace(form.Key); k != "" && k != def.Key {
		fields["key"] = []string{"immutable"}
	}
	if form.Type != "" && form.Type != def.Type {
		fields["type"] = []string{"immutable"}
	}
	if len(fields) > 0 {
		return utils.ValidationError(c, "Custom field is invalid", fields)
	}

	def.Label, def.Options, def.Required, def.SortOrder = form.Label, pq.StringArray(form.Options), form.Required, form.SortOrder
	if form.IsActive != nil {
		def.IsActive = *form.IsActive
	}
	actorID := middleware.CurrentUserID(c)
	def.UpdatedBy = &actorID
	if err := h.DB.Save(&def).Error; err != nil {
		return utils.Internal(c, "Failed to update custom field")
	}
	return utils.OK(c, def)
}

// Delete godoc
// @Summary Deactivate a custom field definition
// @Description Admin-only. Sets is_active false: records keep their stored values (still returned in custom_fields), but forms stop offering the field and writes reject a changed value for it. Re-activate with PATCH is_active true.
// @Tags admin/custom-fields
// @Security BearerAuth
// @Param id path int true "Definition ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Custom field not found"
// @Router /admin/custom-fields/{id} [delete]
func (h *CustomFieldHandler) Delete(c *fiber.Ctx) error {
	var def models.CustomFieldDefinition
	if err := utils.FindByID(c, h.DB, &def, "Custom field not found"); err != nil {
		return nil
	}
	def.IsActive = false
	actorID := middleware.CurrentUserID(c)
	def.UpdatedBy = &actorID
	if err := h.DB.Save(&def).Error; err != nil {
		return utils.Internal(c, "Failed to deactivate custom field")
	}
	return utils.NoContent(c)
}
