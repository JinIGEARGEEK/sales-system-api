package handlers

import (
	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"
	"time"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

type ProspectHandler struct {
	DB *gorm.DB
}

func NewProspectHandler(db *gorm.DB) *ProspectHandler {
	return &ProspectHandler{DB: db}
}

// List godoc
// @Summary List potential customers (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Returns a paginated list of Potential Customers. Filters: status, source, assigned_to ("unassigned" for unassigned), company_id (exact match), search (name/email/company name), exclude_converted ("true" to hide already-converted Potential Customers). Mirrors LeadHandler.List.
// @Tags prospects
// @Security BearerAuth
// @Produce json
// @Param status query string false "Filter by status"
// @Param source query string false "Filter by source"
// @Param assigned_to query string false "Filter by assigned user ID, or \"unassigned\""
// @Param company_id query int false "Filter by Company ID"
// @Param search query string false "Search by name/email/company name"
// @Param exclude_converted query string false "Set to \"true\" to exclude already-converted prospects"
// @Param sort query string false "Sort field, prefix with - for descending (created_at, name)"
// @Success 200 {object} map[string]interface{} "Paginated prospect list (data, page, per_page, total)"
// @Router /prospects [get]
func (h *ProspectHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.Prospect{})

	query, needsCompanyJoin, sortField := applyLeadLikeFilters(query, c, "prospects", "converted_lead_id")
	var ok bool
	if query, ok = applyUpdatedSince(c, query, "prospects"); !ok {
		return nil
	}

	var total int64
	query.Count(&total)

	var prospects []models.Prospect
	query = applyLeadLikeSort(query, c, "prospects", needsCompanyJoin, sortField)
	if err := query.Limit(perPage).Offset(offset).Find(&prospects).Error; err != nil {
		return utils.Internal(c, "Failed to list potential customers")
	}
	return utils.List(c, prospects, page, perPage, total)
}

// rejectManualConvertedStatus enforces models.ProspectStatusConverted's own
// doc comment: that status is set automatically by Convert (which also
// creates the Lead and stamps ConvertedLeadID) and must never be settable
// directly through Create/Update: otherwise a client could flip a Prospect
// to "Converted" with no Lead ever created behind it. current is the
// pre-request status ("" for Create, which has none yet); a client
// harmlessly re-submitting an already-Converted record's unchanged status
// is allowed through, only an attempted transition into Converted from
// anything else is rejected.
func rejectManualConvertedStatus(c *fiber.Ctx, newStatus, current models.ProspectStatus) error {
	if newStatus != models.ProspectStatusConverted || current == models.ProspectStatusConverted {
		return nil
	}
	msg := `status "Converted" can only be set via POST /prospects/:id/convert`
	_ = utils.ValidationError(c, msg, map[string][]string{"status": {msg}})
	return utils.ErrHandled
}

// maxLineIDLen bounds line_id on Prospect, Lead and Contact (LINE IDs are at most 20
// characters; the slack allows a pasted "@id" or a short note).
const maxLineIDLen = 64

type prospectForm struct {
	Name      string `json:"name"`
	CompanyID *uint  `json:"company_id"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID: trimmed, blank = null, ≤ maxLineIDLen runes; kept on update
	// when omitted.
	LineID     *string               `json:"line_id"`
	Source     models.ProspectSource `json:"source"`
	Status     models.ProspectStatus `json:"status"`
	Notes      string                `json:"notes"`
	AssignedTo *uint                 `json:"assigned_to"`
	// Tags is settable directly here (unlike Lead's own leadForm, which only
	// exposes tags via bulk-tag): mirrors Contact's simpler pattern instead,
	// since Marketing editing a single Prospect's tags one at a time from its
	// detail page is a real, expected workflow.
	Tags             []string             `json:"tags"`
	BusinessUnit     *models.BusinessUnit `json:"business_unit"`
	BusinessUnitItem *string              `json:"business_unit_item"`
	// Ad attribution (optional; omitted keeps it on update).
	attributionForm
}

// Create godoc
// @Summary Create a potential customer (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Creates a new Potential Customer. status defaults to "New" if omitted; status "Converted" cannot be set directly (only via POST /prospects/:id/convert). source must be an active Potential Customer source and status an active Potential Customer stage. A Sales Rep may only assign to themselves; assigned_to must be an active user in a sales role. A potential customer whose email (case-insensitive) or phone (digits only, +66 read as 0) matches an existing potential customer is a 409 unless allow_duplicate=true.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body prospectForm true "Prospect fields"
// @Param allow_duplicate query bool false "true creates the prospect even if another has the same email or phone"
// @Success 201 {object} models.Prospect
// @Failure 400 {object} map[string]interface{} "Validation error (name required, invalid source/status/business_unit/email)"
// @Failure 403 {object} map[string]interface{} "Cannot assign a potential customer to another team member"
// @Failure 409 {object} map[string]interface{} "Another potential customer has the same email or phone (error.fields, error.duplicate_of)"
// @Failure 422 {object} map[string]interface{} "assigned_to is not an active sales user"
// @Router /prospects [post]
func (h *ProspectHandler) Create(c *fiber.Ctx) error {
	var form prospectForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" {
		return utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
	}
	if !utils.IsActiveLeadSource(h.DB, string(form.Source)) {
		return utils.ValidationError(c, "source is not a valid active potential customer source", map[string][]string{"source": {"invalid"}})
	}
	if err := validateExternalEmail(c, form.Email); err != nil {
		return nil
	}
	if err := rejectManualConvertedStatus(c, form.Status, ""); err != nil {
		return nil
	}
	if !utils.IsActiveProspectStage(h.DB, string(form.Status)) {
		return utils.ValidationError(c, "status is not a valid active potential customer stage", map[string][]string{"status": {"invalid"}})
	}
	if !models.IsValidBusinessUnit(form.BusinessUnit) {
		return utils.ValidationError(c, "business_unit must be Project or Product", map[string][]string{"business_unit": {"invalid"}})
	}
	if err := validateAssignee(h.DB, form.AssignedTo); err != nil {
		return respondAssigneeErr(c, err)
	}
	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}
	notes, ok := cleanRichField(c, "notes", form.Notes, "")
	if !ok {
		return nil
	}
	attribution, err := resolveAttribution(c, h.DB, form.attributionForm, nil, true, models.AdAttribution{})
	if err != nil {
		return nil
	}
	if err := rejectDuplicate(c, h.DB, &models.Prospect{}, "prospect", form.Email, form.Phone); err != nil {
		return nil
	}

	prospect := models.Prospect{
		Name: form.Name, CompanyID: form.CompanyID, Email: form.Email, Phone: form.Phone, LineID: lineID,
		Source: form.Source, Status: form.Status, Notes: notes, AssignedTo: form.AssignedTo,
		Tags:         pq.StringArray(form.Tags),
		BusinessUnit: form.BusinessUnit, BusinessUnitItem: form.BusinessUnitItem,
		AdAttribution: attribution,
	}
	if prospect.Status == "" {
		prospect.Status = utils.DefaultProspectStage(h.DB)
	}
	prospect.Position = prospectLanes.next(h.DB, prospect.Status)
	if err := h.DB.Create(&prospect).Error; err != nil {
		return utils.Internal(c, "Failed to create potential customer")
	}
	auditOwnerOnCreate(h.DB, "prospect", prospect.ID, prospect.AssignedTo, middleware.CurrentUserID(c))
	webhooks.Emit(h.DB, models.EventProspectCreated, prospect)
	return utils.Created(c, prospect)
}

// Get godoc
// @Summary Get a potential customer by ID (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Returns a single Potential Customer by ID.
// @Tags prospects
// @Security BearerAuth
// @Produce json
// @Param id path int true "Prospect ID"
// @Success 200 {object} models.Prospect
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Router /prospects/{id} [get]
func (h *ProspectHandler) Get(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Potential Customer not found"); err != nil {
		return nil
	}
	return utils.OK(c, prospect)
}

// Update godoc
// @Summary Update a potential customer (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Updates a Potential Customer, including status transitions. status "Converted" cannot be set directly (only via POST /prospects/:id/convert), except re-submitting an already-Converted record's unchanged status. source must be an active Potential Customer source and status an active Potential Customer stage; omitting status keeps the stored one. A Sales Rep may only act on/assign to their own potential customers.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Prospect ID"
// @Param body body prospectForm true "Prospect fields"
// @Success 200 {object} models.Prospect
// @Failure 400 {object} map[string]interface{} "Validation error (invalid source/status/business_unit/email)"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this potential customer"
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Failure 422 {object} map[string]interface{} "A changed assigned_to is not an active sales user"
// @Router /prospects/{id} [put]
func (h *ProspectHandler) Update(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Potential Customer not found"); err != nil {
		return nil
	}
	if !CanWrite(c, prospect.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to update this potential customer")
	}

	var form prospectForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Status == "" {
		form.Status = prospect.Status // omitted keeps the stored status, not ""
	}
	// An unchanged source/status isn't re-validated: one an Admin
	// deactivated since doesn't block editing the rest of the record.
	if form.Source != prospect.Source && !utils.IsActiveLeadSource(h.DB, string(form.Source)) {
		return utils.ValidationError(c, "source is not a valid active potential customer source", map[string][]string{"source": {"invalid"}})
	}
	if err := validateExternalEmail(c, form.Email); err != nil {
		return nil
	}
	if err := rejectManualConvertedStatus(c, form.Status, prospect.Status); err != nil {
		return nil
	}
	if form.Status != prospect.Status && !utils.IsActiveProspectStage(h.DB, string(form.Status)) {
		return utils.ValidationError(c, "status is not a valid active potential customer stage", map[string][]string{"status": {"invalid"}})
	}
	if !models.IsValidBusinessUnit(form.BusinessUnit) {
		return utils.ValidationError(c, "business_unit must be Project or Product", map[string][]string{"business_unit": {"invalid"}})
	}
	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}
	notes, ok := cleanRichField(c, "notes", form.Notes, prospect.Notes)
	if !ok {
		return nil
	}
	// Omitted attribution keys keep the stored values.
	keys, _ := bodyKeys(c)
	attribution, err := resolveAttribution(c, h.DB, form.attributionForm, keys, false, prospect.AdAttribution)
	if err != nil {
		return nil
	}
	// Only a changed owner is checked; see LeadHandler.Update.
	if !utils.UintPtrEqual(form.AssignedTo, prospect.AssignedTo) {
		if err := validateAssignee(h.DB, form.AssignedTo); err != nil {
			return respondAssigneeErr(c, err)
		}
	}

	// oldStatus captured ahead of the mutation below, mirroring Deal's
	// oldStage pattern (deals.go Update): the only reliable way to tell the
	// rep actually changed status on this save, since the form resubmits the
	// Prospect's full state every time.
	oldStatus := prospect.Status
	oldAssignee := prospect.AssignedTo
	oldCompanyID := prospect.CompanyID

	prospect.Name, prospect.CompanyID, prospect.Email, prospect.Phone = form.Name, form.CompanyID, form.Email, form.Phone
	prospect.Source, prospect.Status, prospect.Notes, prospect.AssignedTo = form.Source, form.Status, notes, form.AssignedTo
	prospect.Tags = pq.StringArray(form.Tags)
	prospect.BusinessUnit, prospect.BusinessUnitItem = form.BusinessUnit, form.BusinessUnitItem
	// Newer than existing clients, so an omitted key keeps it (like
	// stale_days); explicit null or "" clears.
	if bodyHas(c, "line_id") {
		prospect.LineID = lineID
	}
	prospect.AdAttribution = attribution
	if oldStatus != prospect.Status {
		prospect.MarkStageEntered(string(oldStatus))
		// No drag geometry on the edit form: append to the new lane's end.
		prospect.Position = prospectLanes.next(h.DB, prospect.Status)
	}

	// Logs a company-scoped Activity when the stage actually changed, so
	// Company.last_activity_at reflects that the customer was contacted:
	// a stage move (including into Disqualified) is treated as real contact.
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&prospect).Error; err != nil {
			return err
		}
		if err := auditOwnerChange(tx, "prospect", prospect.ID, oldAssignee, prospect.AssignedTo, middleware.CurrentUserID(c)); err != nil {
			return err
		}
		return utils.LogStatusChangeActivity(tx, "Potential Customer", oldStatus, prospect.Status, prospect.CompanyID, oldCompanyID, middleware.CurrentUserID(c))
	})
	if err != nil {
		return utils.Internal(c, "Failed to update potential customer")
	}
	webhooks.Emit(h.DB, models.EventProspectUpdated, prospect)
	alerts.ResolveFor(h.DB, models.RelatedTypeProspect, prospect.ID)
	if oldStatus != prospect.Status {
		alerts.ResolveFor(h.DB, models.RelatedTypeCompany, idsOf(prospect.CompanyID, oldCompanyID)...)
	}
	return utils.OK(c, prospect)
}

type prospectStatusForm struct {
	Status models.ProspectStatus `json:"status"`
	// Position is the Kanban drag-drop's computed insertion point within the
	// destination Status lane (a pointer so an omitted field, e.g. the mobile
	// dropdown-move, is distinguishable from an explicit 0); see
	// Prospect.Position's doc comment (models/prospect.go).
	Position *float64 `json:"position"`
}

// UpdateStatus godoc
// @Summary Move a potential customer to a new status (Kanban drag-and-drop) (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Dedicated narrow-PATCH endpoint for the Kanban drag-and-drop quick-move: unlike the full-record `PUT /prospects/:id`, this only ever touches status/position, so a drag-move never risks blanking out the rest of the record. status "Converted" still cannot be set directly (only via POST /prospects/:id/convert). Mirrors DealHandler.UpdateStage/LeadHandler.UpdateStatus.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Prospect ID"
// @Param body body prospectStatusForm true "New status/position"
// @Success 200 {object} models.Prospect
// @Header 200 {string} X-Lane-Rebalanced "\"true\" when the destination lane was renumbered to 1..n: refetch the lane, its other cards' positions changed"
// @Failure 400 {object} map[string]interface{} "status is required, or an attempted manual transition into Converted"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this potential customer"
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Failure 422 {object} map[string]interface{} "position out of range (±1e9)"
// @Router /prospects/{id}/status [patch]
func (h *ProspectHandler) UpdateStatus(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Potential Customer not found"); err != nil {
		return nil
	}
	if !CanWrite(c, prospect.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to update this potential customer")
	}

	var form prospectStatusForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Status == "" {
		return utils.ValidationError(c, "status is required", map[string][]string{"status": {"required"}})
	}
	if err := rejectManualConvertedStatus(c, form.Status, prospect.Status); err != nil {
		return nil
	}
	if !utils.IsActiveProspectStage(h.DB, string(form.Status)) {
		return utils.ValidationError(c, "status is not a valid active potential customer stage", map[string][]string{"status": {"invalid"}})
	}
	if err := validateCardPosition(c, form.Position); err != nil {
		return nil
	}

	oldStatus := prospect.Status
	prospect.Status = form.Status
	prospect.Position = prospectLanes.placeOnMove(h.DB, form.Position, oldStatus != prospect.Status, prospect.Status, prospect.Position)
	if oldStatus != prospect.Status {
		prospect.MarkStageEntered(string(oldStatus))
	}

	rebalanced := false
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&prospect).Error; err != nil {
			return err
		}
		var err error
		if rebalanced, err = prospectLanes.rebalanceIfCrowded(tx, prospect.Status, prospect.ID, &prospect.Position); err != nil {
			return err
		}
		return utils.LogStatusChangeActivity(tx, "Potential Customer", oldStatus, prospect.Status, prospect.CompanyID, prospect.CompanyID, middleware.CurrentUserID(c))
	})
	if err != nil {
		return utils.Internal(c, "Failed to update potential customer status")
	}
	if rebalanced {
		c.Set(LaneRebalancedHeader, "true")
	}
	webhooks.Emit(h.DB, models.EventProspectUpdated, prospect)
	alerts.ResolveFor(h.DB, models.RelatedTypeProspect, prospect.ID)
	if oldStatus != prospect.Status {
		alerts.ResolveFor(h.DB, models.RelatedTypeCompany, idsOf(prospect.CompanyID)...)
	}
	return utils.OK(c, prospect)
}

// Delete godoc
// @Summary Delete a potential customer (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Soft-deletes a Potential Customer (AuditedModel): recoverable via GET /prospects/trash and POST /prospects/:id/restore. A Sales Rep may only delete their own potential customers.
// @Tags prospects
// @Security BearerAuth
// @Param id path int true "Prospect ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not authorized to delete this potential customer"
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Router /prospects/{id} [delete]
func (h *ProspectHandler) Delete(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Potential Customer not found"); err != nil {
		return nil
	}
	if !CanWrite(c, prospect.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to delete this potential customer")
	}
	actorID := middleware.CurrentUserID(c)
	if err := utils.GenericSoftDelete(h.DB, &prospect, actorID); err != nil {
		return utils.Internal(c, "Failed to delete potential customer")
	}
	return utils.NoContent(c)
}

// Trash godoc
// @Summary List deleted potential customers (Admin/Sales Manager)
// @Description Returns soft-deleted Potential Customers, paginated.
// @Tags prospects
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "Paginated prospect list (data, page, per_page, total)"
// @Router /prospects/trash [get]
func (h *ProspectHandler) Trash(c *fiber.Ctx) error {
	return utils.GenericTrash[models.Prospect](c, h.DB, "Failed to list deleted potential customers")
}

// Restore godoc
// @Summary Restore a deleted potential customer (Admin/Sales Manager)
// @Description Restores a soft-deleted Potential Customer.
// @Tags prospects
// @Security BearerAuth
// @Produce json
// @Param id path int true "Prospect ID"
// @Success 200 {object} models.Prospect
// @Failure 404 {object} map[string]interface{} "Deleted potential customer not found"
// @Router /prospects/{id}/restore [post]
func (h *ProspectHandler) Restore(c *fiber.Ctx) error {
	return utils.GenericRestore[models.Prospect](c, h.DB, "Deleted potential customer not found", "Failed to restore potential customer")
}

// BulkReassign godoc
// @Summary Bulk reassign potential customers (Admin/Sales Manager)
// @Description Reassigns a set of Potential Customers to a new owner in one transaction.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkReassignForm true "Prospect IDs and new assignee"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /prospects/bulk-reassign [patch]
func (h *ProspectHandler) BulkReassign(c *fiber.Ctx) error {
	return bulkReassignEntity(c, h.DB, "prospect",
		func(p *models.Prospect) *uint { return p.AssignedTo },
		func(p *models.Prospect, v *uint) { p.AssignedTo = v })
}

// BulkTag godoc
// @Summary Bulk tag potential customers (Admin/Sales Manager)
// @Description Adds or replaces tags on a set of Potential Customers in one transaction. mode "add" (default) merges tags, "set" replaces them.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkTagForm true "Prospect IDs, tags, and mode"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /prospects/bulk-tag [patch]
func (h *ProspectHandler) BulkTag(c *fiber.Ctx) error {
	return bulkTagEntity(c, h.DB, "prospect",
		func(p *models.Prospect) *uint { return p.AssignedTo },
		func(p *models.Prospect) []string { return []string(p.Tags) },
		func(p *models.Prospect, tags []string) { p.Tags = tags })
}

// BulkArchive godoc
// @Summary Bulk archive potential customers (Admin/Sales Manager)
// @Description Soft-deletes a set of Potential Customers (same effect as Delete), in one transaction.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkIDsForm true "Prospect IDs"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /prospects/bulk-archive [patch]
func (h *ProspectHandler) BulkArchive(c *fiber.Ctx) error {
	return bulkArchiveEntity(c, h.DB, "prospect", func(p *models.Prospect) *uint { return p.AssignedTo })
}

type prospectConvertRequest struct {
	CompanyID *uint `json:"company_id"`
	// CompanyName; see convertRequest.CompanyName.
	CompanyName string `json:"company_name"`
	ContactID   *uint  `json:"contact_id"`
	Lead        struct {
		AssignedTo *uint `json:"assigned_to"`
		// Ad attribution for the new Lead; each omitted key is copied from
		// the Potential Customer.
		attributionForm
	} `json:"lead"`
}

// Convert godoc
// @Summary Convert a potential customer into a lead (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Converts a Potential Customer into a Lead (and a Company/Contact if not supplied or not already linked) in one transaction: resolve-or-create Company, resolve-or-create Contact, create the Lead with a back-reference to the source Potential Customer, carry over Attachments, then mark the Potential Customer "Converted" and stamp its converted_lead_id. Fails with 409 if already converted, including by a concurrent request. An explicit company_id/contact_id must exist (404), and the contact must belong to that company (422). Without contact_id, a Contact in the company with the same email (case-insensitive) is reused. A created Company is named company_name, else the Potential Customer's soft-deleted Company's name, else the Potential Customer's name. Source/tags are carried over as-is even if they aren't among the Lead's own configured options.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Prospect ID"
// @Param body body prospectConvertRequest true "Optional company_id/company_name/contact_id, and lead.assigned_to"
// @Success 200 {object} map[string]interface{} "lead, company, contact"
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 403 {object} map[string]interface{} "Not authorized to convert this potential customer"
// @Failure 404 {object} map[string]interface{} "Potential Customer, company or contact not found"
// @Failure 409 {object} map[string]interface{} "Potential Customer has already been converted"
// @Failure 422 {object} map[string]interface{} "contact_id does not belong to the company"
// @Router /prospects/{id}/convert [post]
func (h *ProspectHandler) Convert(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Potential Customer not found"); err != nil {
		return nil
	}
	if !CanWrite(c, prospect.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to convert this potential customer")
	}
	// Fast path only: the authoritative check is the locked re-read inside
	// the transaction below.
	if prospect.ConvertedLeadID != nil {
		return utils.Conflict(c, "Potential Customer has already been converted")
	}

	var req prospectConvertRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	attribution, err := resolveAttribution(c, h.DB, req.Lead.attributionForm, nestedBodyKeys(c, "lead"), false, prospect.AdAttribution)
	if err != nil {
		return nil
	}

	var company models.Company
	var contact models.Contact
	var lead models.Lead

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		// Locked re-read + re-check; see LeadHandler.Convert.
		if err := lockForConvert(tx, &prospect, prospect.ID); err != nil {
			return err
		}
		if prospect.ConvertedLeadID != nil {
			return errAlreadyConverted
		}
		var err error
		company, err = resolveOrCreateCompany(tx, req.CompanyID, prospect.CompanyID, newCompanyNames{explicit: req.CompanyName, contact: prospect.Name})
		if err != nil {
			return err
		}
		contact, err = resolveOrCreateContact(tx, req.ContactID, company.ID, prospect.Name, prospect.Email, prospect.Phone, prospect.LineID)
		if err != nil {
			return err
		}

		lead = models.Lead{
			// Source is carried over as-is. Prospect and Lead share one source
			// list (LeadSourceOption), but a Prospect saved before 2026-12-08
			// may hold a value from the retired Prospect-only list ("LINE OA",
			// ...) or a since-deactivated source. That's kept rather than
			// lossily mapped to "Other": it's real information about how this
			// Lead originated, and the frontend keeps it selectable.
			Name: prospect.Name, CompanyID: &company.ID, Email: prospect.Email, Phone: prospect.Phone, LineID: prospect.LineID,
			Source: models.LeadSource(prospect.Source), Status: utils.DefaultLeadStage(tx), AssignedTo: req.Lead.AssignedTo,
			ProspectID: &prospect.ID,
			// The Contact this conversion resolved or created is this person.
			ContactID: &contact.ID,
			// The person's marketing consent follows them to the Lead.
			ConsentFields: prospect.ConsentFields,
			// Carried over as-is, same reasoning as Source above; this
			// Convert takes no per-call Deal-style payload for these (unlike
			// Lead→Deal's Convert, which lets the frontend form override
			// them), so the Prospect's own tag just passes straight through.
			BusinessUnit: prospect.BusinessUnit, BusinessUnitItem: prospect.BusinessUnitItem,
			AdAttribution: attribution,
		}
		if lead.AssignedTo == nil {
			lead.AssignedTo = prospect.AssignedTo
		}
		lead.Position = leadLanes.next(tx, lead.Status)
		// Scored like any new Lead (it used to start at 0 until its first edit).
		if _, err := scoring.Score(tx, &lead, time.Now()); err != nil {
			return err
		}
		if err := tx.Create(&lead).Error; err != nil {
			return err
		}
		if err := notifyLeadAssigned(tx, lead, nil, middleware.CurrentUserID(c)); err != nil {
			return err
		}

		// Carry any Prospect attachments over to the new Lead rather than
		// leaving them stranded on a Prospect that's no longer actively
		// worked once converted, same reasoning as FR-CRM-090's Lead→Deal
		// carry-over.
		if err := tx.Model(&models.Attachment{}).
			Where("related_type = ? AND related_id = ?", models.AttachmentRelatedProspect, prospect.ID).
			Updates(map[string]interface{}{"related_type": models.AttachmentRelatedLead, "related_id": lead.ID}).Error; err != nil {
			return err
		}

		fromStatus := prospect.Status
		prospect.Status = models.ProspectStatusConverted
		prospect.Position = prospectLanes.next(tx, prospect.Status)
		prospect.MarkStageEntered(string(fromStatus))
		prospect.ConvertedLeadID = &lead.ID
		if err := tx.Save(&prospect).Error; err != nil {
			return err
		}
		return utils.LogCompanyActivity(tx, company.ID, "Potential Customer converted to Lead", middleware.CurrentUserID(c))
	})
	if err != nil {
		if writeConvertTxError(c, err, "Potential Customer has already been converted") {
			return nil
		}
		return utils.Internal(c, "Failed to convert potential customer")
	}

	payload := fiber.Map{"prospect_id": prospect.ID, "lead": lead, "company": company, "contact": contact}
	webhooks.Emit(h.DB, models.EventProspectConverted, payload)
	webhooks.Emit(h.DB, models.EventLeadCreated, lead)
	alerts.ResolveFor(h.DB, models.RelatedTypeProspect, prospect.ID)
	alerts.ResolveFor(h.DB, models.RelatedTypeCompany, company.ID)
	return utils.OK(c, fiber.Map{"lead": lead, "company": company, "contact": contact})
}
