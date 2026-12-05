package handlers

import (
	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

type ContactHandler struct {
	DB *gorm.DB
}

func NewContactHandler(db *gorm.DB) *ContactHandler {
	return &ContactHandler{DB: db}
}

// List godoc
// @Summary List contacts
// @Description Paginated, filterable Contact list. Filters: company_id, status, tag, search (name/email).
// @Tags contacts
// @Security BearerAuth
// @Produce json
// @Param company_id query int false "Filter by Company ID"
// @Param status query string false "active or archived"
// @Param tag query string false "Filter by Contact tag"
// @Param search query string false "Search by name or email"
// @Param sort query string false "Sort field, prefix - for descending (created_at, name, email, company_name)"
// @Param page query int false "Page number"
// @Param per_page query int false "Items per page"
// @Success 200 {object} map[string]interface{} "Paginated contact list (data, page, per_page, total)"
// @Router /contacts [get]
func (h *ContactHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := applyContactFilters(h.DB.Model(&models.Contact{}), c)
	var ok bool
	if query, ok = applyUpdatedSince(c, query, "contacts"); !ok {
		return nil
	}

	var total int64
	query.Count(&total)

	var contacts []models.Contact
	if joined, ok := utils.ApplyCompanyNameSort(query, "contacts", c.Query("sort")); ok {
		query = joined
	} else {
		query = utils.ApplySort(query, c.Query("sort"), map[string]bool{"created_at": true, "updated_at": true, "name": true, "email": true}, "-created_at")
	}
	if err := query.Limit(perPage).Offset(offset).Find(&contacts).Error; err != nil {
		return utils.Internal(c, "Failed to list contacts")
	}
	return utils.List(c, contacts, page, perPage, total)
}

type contactForm struct {
	CompanyID uint   `json:"company_id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID: trimmed, blank = null, ≤ maxLineIDLen; kept on update when
	// the key is omitted.
	LineID    *string  `json:"line_id"`
	RoleTitle string   `json:"role_title"`
	Tags      []string `json:"tags"`
	Status    string   `json:"status"`
	IsPrimary bool     `json:"is_primary"`
}

// clearOtherPrimaryContacts unsets IsPrimary on every other Contact in
// companyID so at most one Contact per Company is ever Primary (FR-CRM-012).
// exceptID is the Contact currently being saved as Primary (0 on Create,
// where the row doesn't exist yet).
func clearOtherPrimaryContacts(tx *gorm.DB, companyID uint, exceptID uint) error {
	return tx.Model(&models.Contact{}).
		Where("company_id = ? AND id <> ? AND is_primary = ?", companyID, exceptID, true).
		Update("is_primary", false).Error
}

// validateContactCompany writes a 422 on company_id and returns
// utils.ErrHandled when companyID names no live Company. Nothing in the
// schema stops a Contact pointing at a missing Company, so this is the guard.
func validateContactCompany(c *fiber.Ctx, db *gorm.DB, companyID uint) error {
	var n int64
	if err := db.Model(&models.Company{}).Where("id = ?", companyID).Count(&n).Error; err != nil {
		_ = utils.Internal(c, "Failed to check company_id")
		return utils.ErrHandled
	}
	if n == 0 {
		_ = utils.ValidationError(c, "company_id not found", map[string][]string{"company_id": {"not_found"}})
		return utils.ErrHandled
	}
	return nil
}

// validateContactForm runs every check ContactHandler.Create and Update
// share — required name (and, on Create, company_id — Update allows
// company_id=0 to mean "keep the current Company", so requireCompanyID is
// false there), email/phone format, active role_title, and status
// normalization.
//
// Returns utils.ErrHandled (see its doc) if invalid — the caller should
// `return nil`, not `return err`, exactly like every other validateX helper
// in this codebase (see validateDealRequiredFields, deals.go).
// storedRoleTitle is the Contact's saved job title on Update (nil on
// Create): an unchanged one isn't re-checked, so a since-deactivated title
// doesn't block editing the rest of the Contact.
func validateContactForm(c *fiber.Ctx, db *gorm.DB, form contactForm, requireCompanyID bool, storedRoleTitle *string) (models.ActiveArchivedStatus, error) {
	if requireCompanyID {
		if form.Name == "" || form.CompanyID == 0 {
			_ = utils.ValidationError(c, "company_id and name are required", map[string][]string{
				"company_id": {"required"},
				"name":       {"required"},
			})
			return "", utils.ErrHandled
		}
	} else if form.Name == "" {
		_ = utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
		return "", utils.ErrHandled
	}
	if !utils.IsValidEmail(form.Email) {
		_ = utils.ValidationError(c, "email is not a valid email address", map[string][]string{"email": {"invalid"}})
		return "", utils.ErrHandled
	}
	if !utils.IsValidPhone(form.Phone) {
		_ = utils.ValidationError(c, "phone is not a valid phone number", map[string][]string{"phone": {"invalid"}})
		return "", utils.ErrHandled
	}
	if (storedRoleTitle == nil || form.RoleTitle != *storedRoleTitle) && !utils.IsActiveJobTitle(db, form.RoleTitle) {
		_ = utils.ValidationError(c, "role_title is not a valid active job title", map[string][]string{"role_title": {"invalid"}})
		return "", utils.ErrHandled
	}
	status, ok := normalizeActiveArchivedStatus(form.Status)
	if !ok {
		_ = utils.ValidationError(c, "status must be active or archived", map[string][]string{"status": {"invalid"}})
		return "", utils.ErrHandled
	}
	return status, nil
}

// Create godoc
// @Summary Create a contact
// @Description Creates a Contact. company_id (an existing Company, else 422) and name are required; role_title must match an active configured job title (see /admin/job-titles). A contact whose email (case-insensitive) or phone (digits only, +66 read as 0) matches an existing contact, in any company, is a 409 unless allow_duplicate=true.
// @Tags contacts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body contactForm true "Contact fields"
// @Param allow_duplicate query bool false "true creates the contact even if another has the same email or phone"
// @Success 201 {object} models.Contact
// @Failure 400 {object} map[string]interface{} "Invalid body (e.g. a field sent as the wrong JSON type)"
// @Failure 403 {object} map[string]interface{} "Production role"
// @Failure 409 {object} map[string]interface{} "Another contact has the same email or phone (error.fields, error.duplicate_of)"
// @Failure 422 {object} map[string]interface{} "Missing company_id/name, a company_id naming no Company, invalid email/phone, inactive role_title, or invalid status"
// @Router /contacts [post]
func (h *ContactHandler) Create(c *fiber.Ctx) error {
	var form contactForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	status, err := validateContactForm(c, h.DB, form, true, nil)
	if err != nil {
		return nil
	}
	if err := validateContactCompany(c, h.DB, form.CompanyID); err != nil {
		return nil
	}
	customFields, err := resolveCustomFields(c, h.DB, models.CustomFieldEntityContact, nil, true)
	if err != nil {
		return nil
	}
	if err := rejectDuplicate(c, h.DB, &models.Contact{}, "contact", form.Email, form.Phone); err != nil {
		return nil
	}

	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}

	actorID := middleware.CurrentUserID(c)
	contact := models.Contact{
		CompanyID: form.CompanyID, Name: form.Name, Email: form.Email, Phone: form.Phone, LineID: lineID,
		RoleTitle: form.RoleTitle, Tags: pq.StringArray(normalizeTags(form.Tags)),
		Status: status, IsPrimary: form.IsPrimary, CustomFields: customFields,
	}
	if contact.Status == "" {
		contact.Status = models.StatusActive
	}
	contact.CreatedBy = &actorID
	contact.UpdatedBy = &actorID
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&contact).Error; err != nil {
			return err
		}
		if contact.IsPrimary {
			return clearOtherPrimaryContacts(tx, contact.CompanyID, contact.ID)
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to create contact")
	}
	webhooks.Emit(h.DB, models.EventContactCreated, contact)
	return utils.Created(c, contact)
}

// Get godoc
// @Summary Get a contact
// @Description Returns a single Contact.
// @Tags contacts
// @Security BearerAuth
// @Produce json
// @Param id path int true "Contact ID"
// @Success 200 {object} models.Contact
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Router /contacts/{id} [get]
func (h *ContactHandler) Get(c *fiber.Ctx) error {
	var contact models.Contact
	if err := utils.FindByID(c, h.DB, &contact, "Contact not found"); err != nil {
		return nil
	}
	return utils.OK(c, contact)
}

// Update godoc
// @Summary Update a contact
// @Description Updates a Contact (full replace). company_id 0 or omitted keeps the current Company. role_title must match an active configured job title. No duplicate check (that runs on Create only). is_primary true clears it on the Company's other Contacts.
// @Tags contacts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Contact ID"
// @Param body body contactForm true "Contact fields"
// @Success 200 {object} models.Contact
// @Failure 400 {object} map[string]interface{} "Invalid body (e.g. a field sent as the wrong JSON type)"
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Failure 422 {object} map[string]interface{} "Missing name, a changed company_id naming no Company, invalid email/phone, inactive role_title, or invalid status"
// @Router /contacts/{id} [put]
func (h *ContactHandler) Update(c *fiber.Ctx) error {
	var contact models.Contact
	if err := utils.FindByID(c, h.DB, &contact, "Contact not found"); err != nil {
		return nil
	}

	var form contactForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	status, err := validateContactForm(c, h.DB, form, false, &contact.RoleTitle)
	if err != nil {
		return nil
	}
	// Only a changed company_id is checked, so a Contact whose Company was
	// since deleted can still be edited.
	if form.CompanyID != 0 && form.CompanyID != contact.CompanyID {
		if err := validateContactCompany(c, h.DB, form.CompanyID); err != nil {
			return nil
		}
	}

	// Omitted custom_fields keeps the stored values (custom_field_values.go).
	customFields, err := resolveCustomFields(c, h.DB, models.CustomFieldEntityContact, contact.CustomFields, false)
	if err != nil {
		return nil
	}
	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}

	if form.CompanyID != 0 {
		contact.CompanyID = form.CompanyID
	}
	contact.CustomFields = customFields
	contact.Name, contact.Email, contact.Phone, contact.RoleTitle = form.Name, form.Email, form.Phone, form.RoleTitle
	if bodyHas(c, "line_id") {
		contact.LineID = lineID
	}
	contact.Tags = pq.StringArray(normalizeTags(form.Tags))
	if status != "" {
		contact.Status = status
	}
	contact.IsPrimary = form.IsPrimary
	actorID := middleware.CurrentUserID(c)
	contact.UpdatedBy = &actorID

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&contact).Error; err != nil {
			return err
		}
		if contact.IsPrimary {
			return clearOtherPrimaryContacts(tx, contact.CompanyID, contact.ID)
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to update contact")
	}
	webhooks.Emit(h.DB, models.EventContactUpdated, contact)
	return utils.OK(c, contact)
}

// Delete godoc
// @Summary Delete a contact
// @Description Soft-delete (AuditedModel) — recoverable via Restore/Trash below. Never a hard delete, since Deal/Activity/Task records reference contact_id. Admin/Sales Manager only. Writes a contact/deleted audit entry.
// @Tags contacts
// @Security BearerAuth
// @Param id path int true "Contact ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not Admin/Sales Manager"
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Router /contacts/{id} [delete]
func (h *ContactHandler) Delete(c *fiber.Ctx) error {
	var contact models.Contact
	if err := utils.FindByID(c, h.DB, &contact, "Contact not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, &contact, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "contact", contact.ID, "deleted",
			models.JSONMap{"name": contact.Name, "company_id": contact.CompanyID}, nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete contact")
	}
	return utils.NoContent(c)
}

// Trash godoc
// @Summary List deleted contacts (Admin/Sales Manager only)
// @Description Returns soft-deleted Contacts.
// @Tags contacts
// @Security BearerAuth
// @Produce json
// @Param search query string false "Search by name"
// @Success 200 {object} map[string]interface{} "Paginated contact list (data, page, per_page, total)"
// @Failure 403 {object} map[string]interface{} "Not Admin/Sales Manager"
// @Router /contacts/trash [get]
func (h *ContactHandler) Trash(c *fiber.Ctx) error {
	return utils.GenericTrash[models.Contact](c, h.DB, "Failed to list deleted contacts", "name")
}

// Restore godoc
// @Summary Restore a deleted contact (Admin/Sales Manager only)
// @Description Un-deletes a soft-deleted Contact. Writes a contact/restored audit entry.
// @Tags contacts
// @Security BearerAuth
// @Produce json
// @Param id path int true "Contact ID"
// @Success 200 {object} models.Contact
// @Failure 403 {object} map[string]interface{} "Not Admin/Sales Manager"
// @Failure 404 {object} map[string]interface{} "Deleted contact not found"
// @Router /contacts/{id}/restore [post]
func (h *ContactHandler) Restore(c *fiber.Ctx) error {
	return utils.GenericRestoreWithAudit(c, h.DB, "contact", func(m *models.Contact) uint { return m.ID },
		middleware.CurrentUserID(c), "Deleted contact not found", "Failed to restore contact")
}
