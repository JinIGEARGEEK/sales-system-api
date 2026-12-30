package handlers

import (
	"bytes"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

type ContractHandler struct {
	DB      *gorm.DB
	Storage utils.Storage
}

func NewContractHandler(db *gorm.DB, storage utils.Storage) *ContractHandler {
	return &ContractHandler{DB: db, Storage: storage}
}

// List godoc
// @Summary List contracts for a deal (Admin/Sales Rep/Sales Manager)
// @Description Returns contracts for a Deal, ordered newest first. api-system-spec.md §8.1.
// @Tags contracts
// @Security BearerAuth
// @Produce json
// @Param dealId path int true "Deal ID"
// @Success 200 {array} models.Contract
// @Router /deals/{dealId}/contracts [get]
func (h *ContractHandler) List(c *fiber.Ctx) error {
	var contracts []models.Contract
	if err := h.DB.Where("deal_id = ?", c.Params("dealId")).Order("created_at DESC").Find(&contracts).Error; err != nil {
		return utils.Internal(c, "Failed to list contracts")
	}
	return utils.OK(c, contracts)
}

type contractForm struct {
	Status  models.ContractStatus `json:"status"`
	QuoteID *uint                 `json:"quote_id"`
	// EndDate: the term's end, YYYY-MM-DD or RFC 3339, stored as a date.
	// On Update, omitted keeps the stored value and null/"" clears it.
	EndDate *string `json:"end_date"`
}

// applyContractEndDate parses form.EndDate onto contract when the body had
// an end_date key. Writes the 422 itself and returns false on failure.
func applyContractEndDate(c *fiber.Ctx, contract *models.Contract, endDate *string, present bool) bool {
	if !present {
		return true
	}
	d, ok := parseOptionalCalendarDate(c, "end_date", endDate)
	if ok {
		contract.EndDate = d
	}
	return ok
}

// parseOptionalCalendarDate parses an optional date-column field (Contract
// end_date, CustomerProduct renewal_date) with calendar.Parse: nil
// or "" is (nil, true) (clear it) and an unparseable value writes the 422
// for field and returns ok=false.
func parseOptionalCalendarDate(c *fiber.Ctx, field string, v *string) (*time.Time, bool) {
	if v == nil || *v == "" {
		return nil, true
	}
	d, err := calendar.Parse(*v)
	if err != nil {
		_ = utils.ValidationError(c, field+" is invalid", map[string][]string{field: {err.Error()}})
		return nil, false
	}
	return &d, true
}

// validateContractForm is the pre-save gate shared by Create and Update:
// status must be in the enum and, if quote_id is set, the Quote must exist
// and belong to this same Deal.
func validateContractForm(c *fiber.Ctx, db *gorm.DB, dealID uint, form contractForm) bool {
	if !models.IsValidContractStatus(form.Status) {
		_ = utils.ValidationError(c, "status is invalid", map[string][]string{"status": {"invalid"}})
		return false
	}
	if form.QuoteID != nil {
		var quote models.Quote
		if err := db.First(&quote, *form.QuoteID).Error; err != nil {
			_ = utils.NotFound(c, "Quote not found")
			return false
		}
		if quote.DealID != dealID {
			_ = utils.ValidationError(c, "quote does not belong to this deal", map[string][]string{"quote_id": {"invalid"}})
			return false
		}
	}
	return true
}

// hasSignedDocument reports whether the contract carries what makes it
// signed: an uploaded signed file and a signed_date. Upload sets both.
func hasSignedDocument(contract models.Contract) bool {
	return contract.SignedFileURL != nil && *contract.SignedFileURL != "" && contract.SignedDate != nil
}

// requireSignedDocument is the 422 for setting status signed by hand on a
// contract without hasSignedDocument: signed comes from POST
// /contracts/:id/upload. Writes the response itself and returns false.
func requireSignedDocument(c *fiber.Ctx, contract models.Contract, to models.ContractStatus) bool {
	if to != models.ContractStatusSigned || hasSignedDocument(contract) {
		return true
	}
	_ = utils.ValidationError(c, "a contract becomes signed by uploading the signed document", map[string][]string{
		"status": {"requires_signed_document"},
	})
	return false
}

// signedContractChange returns the first field form would change on a
// contract whose stored status is signed, or "". A signed contract is
// locked: no status change (back to draft or otherwise), quote_id or
// end_date edit. Keys off the stored status, never a derived one (a signed
// contract past its end_date may display as expired but stays signed).
// Resending the stored values is not a change.
func signedContractChange(c *fiber.Ctx, contract models.Contract, form contractForm) string {
	if form.Status != "" && form.Status != contract.Status {
		return "status"
	}
	if form.QuoteID != nil && (contract.QuoteID == nil || *form.QuoteID != *contract.QuoteID) {
		return "quote_id"
	}
	if bodyHas(c, "end_date") {
		next := models.Contract{}
		if d, err := calendar.Parse(stringOrEmpty(form.EndDate)); err == nil {
			next.EndDate = &d
		}
		if !sameDay(next.EndDate, contract.EndDate) {
			return "end_date"
		}
	}
	return ""
}

func stringOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// sameDay compares two optional date-column values by calendar day.
func sameDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Format("2006-01-02") == b.Format("2006-01-02")
}

// saveContract persists a contract change inside a transaction that locks
// the row and checks its stored status is still oldStatus
// (lockStatusUnchanged), and writes a
// contract status_changed audit entry when the status moved.
func (h *ContractHandler) saveContract(c *fiber.Ctx, contract *models.Contract, oldStatus models.ContractStatus) error {
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockStatusUnchanged(tx, models.Contract{}.TableName(), contract.ID, oldStatus, "contract"); err != nil {
			return err
		}
		if err := tx.Save(contract).Error; err != nil {
			return err
		}
		if contract.Status == oldStatus {
			return nil
		}
		return utils.WriteAuditLog(tx, "contract", contract.ID, "status_changed",
			models.JSONMap{"status": oldStatus}, models.JSONMap{"status": contract.Status}, middleware.CurrentUserID(c))
	})
	if err != nil {
		return respondLifecycleErr(c, err, "Contract not found", "Failed to update contract")
	}
	webhooks.Emit(h.DB, models.EventContractUpdated, contract)
	alerts.ResolveFor(h.DB, models.RelatedTypeDeal, contract.DealID)
	return utils.OK(c, contract)
}

// Create godoc
// @Summary Create a contract (Admin/Sales Rep/Sales Manager)
// @Description Creates a Contract on a Deal, optionally linked to a Quote (quote_id) for PDF line items, with an optional end_date (YYYY-MM-DD). status defaults to draft; signed is a 422 (a contract becomes signed by uploading the signed document). Only the Deal's assigned Sales Rep (or Admin/Sales Manager) may create. api-system-spec.md §8.1.
// @Tags contracts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param dealId path int true "Deal ID"
// @Param body body contractForm true "Contract fields"
// @Success 201 {object} models.Contract
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 403 {object} map[string]interface{} "Not authorized to modify this deal's records"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Invalid status/quote_id/end_date, or status signed"
// @Router /deals/{dealId}/contracts [post]
func (h *ContractHandler) Create(c *fiber.Ctx) error {
	deal, err := dealForSubResource(c, h.DB, c.Params("dealId"))
	if err != nil {
		return respondFindErr(c, err, "Deal not found")
	}

	var form contractForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if !validateContractForm(c, h.DB, deal.ID, form) {
		return nil
	}

	contract := models.Contract{DealID: deal.ID, Status: form.Status, QuoteID: form.QuoteID}
	if contract.Status == "" {
		contract.Status = models.ContractStatusDraft
	}
	if !requireSignedDocument(c, contract, contract.Status) {
		return nil
	}
	if !applyContractEndDate(c, &contract, form.EndDate, true) {
		return nil
	}
	if err := h.DB.Create(&contract).Error; err != nil {
		return utils.Internal(c, "Failed to create contract")
	}
	webhooks.Emit(h.DB, models.EventContractCreated, contract)
	return utils.Created(c, contract)
}

// Update godoc
// @Summary Update a contract
// @Description Updates status, quote_id and/or end_date (YYYY-MM-DD; omitted keeps it, null clears it: drives the contract_expiry notification rule). status signed needs an uploaded signed document and signed_date (422 otherwise). A contract whose stored status is signed is locked: any change is a 409 (resending the stored values is not). Status changes are audited. Only the parent Deal's assigned Sales Rep (or Admin/Sales Manager) may update. api-system-spec.md §8.1.
// @Tags contracts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Contract ID"
// @Param body body contractForm true "Contract fields"
// @Success 200 {object} models.Contract
// @Failure 400 {object} map[string]interface{} "Invalid request body"
// @Failure 403 {object} map[string]interface{} "Not authorized to modify this deal's records"
// @Failure 404 {object} map[string]interface{} "Contract not found, or deal not found"
// @Failure 409 {object} map[string]interface{} "Contract is signed (locked), or its status changed meanwhile"
// @Failure 422 {object} map[string]interface{} "Invalid field, or status signed without a signed document"
// @Router /contracts/{id} [put]
func (h *ContractHandler) Update(c *fiber.Ctx) error {
	var contract models.Contract
	if err := utils.FindByID(c, h.DB, &contract, "Contract not found"); err != nil {
		return nil
	}
	if _, err := dealForSubResource(c, h.DB, fmt.Sprint(contract.DealID)); err != nil {
		return respondFindErr(c, err, "Deal not found")
	}

	var form contractForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if !validateContractForm(c, h.DB, contract.DealID, form) {
		return nil
	}

	// ---- Contract lifecycle guard ----
	oldStatus := contract.Status
	if oldStatus == models.ContractStatusSigned {
		if field := signedContractChange(c, contract, form); field != "" {
			return utils.Conflict(c, fmt.Sprintf("a signed contract is locked (%s can't change)", field))
		}
		return utils.OK(c, contract)
	}
	if form.Status != "" && !requireSignedDocument(c, contract, form.Status) {
		return nil
	}
	// ---- end contract lifecycle guard ----

	if form.Status != "" {
		contract.Status = form.Status
	}
	if form.QuoteID != nil {
		contract.QuoteID = form.QuoteID
	}
	if !applyContractEndDate(c, &contract, form.EndDate, bodyHas(c, "end_date")) {
		return nil
	}

	return h.saveContract(c, &contract, oldStatus)
}

// Upload godoc
// @Summary Upload a signed contract document
// @Description Uploads the signed document, sets signed_file_url/signed_date, and sets status to Signed (audited). A contract already signed is a 409: its signed document isn't replaced; add further files as Attachments. Only the parent Deal's assigned Sales Rep (or Admin/Sales Manager) may upload. api-system-spec.md §8.1.
// @Tags contracts
// @Security BearerAuth
// @Accept multipart/form-data
// @Produce json
// @Param id path int true "Contract ID"
// @Param file formData file true "Signed contract file"
// @Success 200 {object} models.Contract
// @Failure 400 {object} map[string]interface{} "Missing file, or unsupported file type"
// @Failure 403 {object} map[string]interface{} "Not authorized to modify this deal's records"
// @Failure 404 {object} map[string]interface{} "Contract not found, or deal not found"
// @Failure 409 {object} map[string]interface{} "Contract is already signed, or its status changed meanwhile"
// @Failure 413 {object} map[string]interface{} "File exceeds 20MB limit"
// @Router /contracts/{id}/upload [post]
func (h *ContractHandler) Upload(c *fiber.Ctx) error {
	var contract models.Contract
	if err := utils.FindByID(c, h.DB, &contract, "Contract not found"); err != nil {
		return nil
	}
	if _, err := dealForSubResource(c, h.DB, fmt.Sprint(contract.DealID)); err != nil {
		return respondFindErr(c, err, "Deal not found")
	}
	if contract.Status == models.ContractStatusSigned {
		return utils.Conflict(c, "this contract is already signed; its signed document can't be replaced")
	}

	fh, err := c.FormFile("file")
	if err != nil {
		return utils.BadRequest(c, "Missing file")
	}
	key, _, err := h.Storage.Save(fh)
	if err != nil {
		return utils.RespondUploadError(c, err)
	}
	fileURL := utils.UploadURL(key)

	now := time.Now()
	oldStatus := contract.Status
	previousFile := contract.SignedFileURL
	contract.SignedFileURL = &fileURL
	contract.SignedDate = &now
	contract.Status = models.ContractStatusSigned
	if err := h.saveContract(c, &contract, oldStatus); err != nil {
		return err
	}
	if c.Response().StatusCode() >= fiber.StatusBadRequest {
		removeUpload(h.Storage, &fileURL) // not saved: no record points to it
	} else if previousFile != nil && *previousFile != fileURL {
		removeUpload(h.Storage, previousFile) // replaced
	}
	return nil
}

// ExportPDF godoc
// @Summary Export a contract as PDF
// @Description Renders a plain (unbranded, same style as the Quote export) PDF: party details (Company legal name/address/tax ID, Contact name/role), Deal info, the linked Quote's scope_of_work and line items/total (if quote_id is set), status, and a signature-line placeholder. Read-only, same access level as List (no CanWrite ownership check). api-system-spec.md §8.1.
// @Tags contracts
// @Security BearerAuth
// @Produce application/pdf
// @Param id path int true "Contract ID"
// @Success 200 {file} file
// @Failure 404 {object} map[string]interface{} "Contract not found, or deal not found"
// @Router /contracts/{id}/export-pdf [get]
func (h *ContractHandler) ExportPDF(c *fiber.Ctx) error {
	var contract models.Contract
	if err := utils.FindByID(c, h.DB, &contract, "Contract not found"); err != nil {
		return nil
	}
	var deal models.Deal
	if err := h.DB.First(&deal, contract.DealID).Error; err != nil {
		return utils.NotFound(c, "Deal not found")
	}
	var company models.Company
	h.DB.First(&company, deal.CompanyID)
	var contact models.Contact
	h.DB.First(&contact, deal.ContactID)

	var quote *models.Quote
	if contract.QuoteID != nil {
		var q models.Quote
		if err := h.DB.First(&q, *contract.QuoteID).Error; err == nil {
			quote = &q
		}
	}

	pdf := utils.NewPDF()
	pdf.AddPage()

	pdf.SetFont(utils.PDFFont, "B", 16)
	pdf.Cell(0, 10, "Contract")
	pdf.Ln(12)

	pdf.SetFont(utils.PDFFont, "", 11)
	pdf.Cell(0, 6, fmt.Sprintf("Deal: %s", deal.Title))
	pdf.Ln(6)
	utils.RenderPartyBlock(pdf, fmt.Sprintf("Party: %s", utils.StringOrDefault(company.LegalName, company.Name)), company)
	pdf.Cell(0, 6, fmt.Sprintf("Contact: %s (%s)", contact.Name, contact.RoleTitle))
	pdf.Ln(6)
	pdf.Cell(0, 6, fmt.Sprintf("Status: %s", contract.Status))
	pdf.Ln(6)
	if contract.SignedDate != nil {
		pdf.Cell(0, 6, fmt.Sprintf("Signed Date: %s", contract.SignedDate.Format("2006-01-02")))
		pdf.Ln(6)
	}
	if contract.EndDate != nil {
		pdf.Cell(0, 6, fmt.Sprintf("End Date: %s", contract.EndDate.Format("2006-01-02")))
		pdf.Ln(6)
	}
	pdf.Ln(4)

	if quote != nil {
		if quote.ScopeOfWork != "" {
			pdf.SetFont(utils.PDFFont, "B", 11)
			pdf.Cell(0, 6, "Scope of Work")
			pdf.Ln(7)
			pdf.SetFont(utils.PDFFont, "", 10)
			pdf.MultiCell(0, 5, quote.ScopeOfWork, "", "L", false)
			pdf.Ln(4)
		}
		utils.RenderLineItemsTable(pdf, quote.Items)
		pdf.Ln(16)
	} else {
		pdf.SetFont(utils.PDFFont, "I", 10)
		pdf.Cell(0, 6, "No linked quote: pricing not included.")
		pdf.Ln(16)
	}

	pdf.SetFont(utils.PDFFont, "", 10)
	pdf.Cell(85, 6, "___________________________")
	pdf.Cell(10, 6, "")
	pdf.Cell(85, 6, "___________________________")
	pdf.Ln(6)
	pdf.Cell(85, 6, "Company Signature")
	pdf.Cell(10, 6, "")
	pdf.Cell(85, 6, "Customer Signature")

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return utils.Internal(c, "Failed to generate PDF")
	}

	c.Set("Content-Type", "application/pdf")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="contract-%d.pdf"`, contract.ID))
	return c.Send(buf.Bytes())
}
