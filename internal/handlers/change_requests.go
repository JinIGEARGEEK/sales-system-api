package handlers

import (
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// maxChangeAmount caps a change request's price.
const maxChangeAmount = 1_000_000_000

const entityChangeRequest = "change_request"

// ChangeRequestHandler serves scope added to a Won Deal
// (api-system-spec.md §7.11).
type ChangeRequestHandler struct {
	DB *gorm.DB
}

func NewChangeRequestHandler(db *gorm.DB) *ChangeRequestHandler {
	return &ChangeRequestHandler{DB: db}
}

// changeRequestForm documents the create/edit body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type changeRequestForm struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	VatEnabled  bool    `json:"vat_enabled"`
	Status      string  `json:"status"`
}

// List godoc
// @Summary A Deal's change requests (Sales roles)
// @Description Every change request on the Deal, newest first. api-system-spec.md §7.11.
// @Tags change-requests
// @Security BearerAuth
// @Produce json
// @Param dealId path int true "Deal ID"
// @Success 200 {array} models.ChangeRequest
// @Router /deals/{dealId}/change-requests [get]
func (h *ChangeRequestHandler) List(c *fiber.Ctx) error {
	list := []models.ChangeRequest{}
	if err := h.DB.Where("deal_id = ?", c.Params("dealId")).Order("number DESC, id DESC").Find(&list).Error; err != nil {
		return utils.Internal(c, "Failed to list change requests")
	}
	return utils.OK(c, list)
}

// Create godoc
// @Summary Add a change request to a Won Deal (Sales roles)
// @Description title and amount (before VAT, 0 or more) are required; vat_enabled defaults to true and status to draft (draft, sent or rejected). total_amount is the amount with VAT. Nothing is owed until it is approved. Only the Deal's owner, or anyone when it has none, or a manager.
// @Tags change-requests
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param dealId path int true "Deal ID"
// @Param body body changeRequestForm true "Change request"
// @Success 201 {object} models.ChangeRequest
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Validation error, or the Deal isn't Won (fields.deal_id not_won)"
// @Router /deals/{dealId}/change-requests [post]
func (h *ChangeRequestHandler) Create(c *fiber.Ctx) error {
	deal, err := dealForSubResource(c, h.DB, c.Params("dealId"))
	if err != nil {
		return respondFindErr(c, err, "Deal not found")
	}
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	item := models.ChangeRequest{DealID: deal.ID, VatEnabled: true, Status: models.ChangeRequestDraft, CreatedBy: &actorID}
	if fields := readChangeRequest(keys, true, &item); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		locked, err := lockDeal(tx, deal.ID)
		if err != nil {
			return err
		}
		if err := requireWonDeal(c, locked); err != nil {
			return err
		}
		if err := tx.Model(&models.ChangeRequest{}).Where("deal_id = ?", deal.ID).
			Select("COALESCE(MAX(number), 0) + 1").Scan(&item.Number).Error; err != nil {
			return err
		}
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityChangeRequest, item.ID, "created", nil, snapshotOf(item), actorID)
	})
	if err != nil {
		return handledOr(c, err, "Failed to save the change request")
	}
	return utils.Created(c, item)
}

// readChangeRequest copies the body's keys onto item and works out its total.
func readChangeRequest(keys bodyFields, create bool, item *models.ChangeRequest) map[string][]string {
	r := newFieldReader(keys, create)
	r.text("title", models.ChangeRequestMaxTitle, true, &item.Title)
	r.text("description", models.ChangeRequestMaxText, false, &item.Description)
	r.amount("amount", maxChangeAmount, true, &item.Amount)
	r.flag("vat_enabled", &item.VatEnabled)
	readEnum(r, "status", models.ChangeRequestEditableStatuses, false, false, &item.Status)
	item.TotalAmount = item.Amount
	if item.VatEnabled {
		item.TotalAmount = utils.RoundSatang(item.Amount + item.Amount*utils.VATPercent/100)
	}
	return r.failed()
}

// requireWonDeal answers 422 for a Deal that isn't Won.
func requireWonDeal(c *fiber.Ctx, deal *models.Deal) error {
	if deal.Status == models.DealStatusWon {
		return nil
	}
	_ = utils.ValidationError(c, "Change requests are for a Won deal", map[string][]string{"deal_id": {"not_won"}})
	return utils.ErrHandled
}

// change loads the :id request, checks the caller may write its Deal, then
// runs fn on both rows locked and saves the request with an audit entry.
func (h *ChangeRequestHandler) change(c *fiber.Ctx, action string,
	fn func(tx *gorm.DB, deal *models.Deal, item *models.ChangeRequest) error) error {
	var found models.ChangeRequest
	if err := utils.FindByID(c, h.DB, &found, "Change request not found"); err != nil {
		return nil
	}
	if _, err := dealForSubResource(c, h.DB, fmt.Sprint(found.DealID)); err != nil {
		return respondFindErr(c, err, "Deal not found")
	}
	actorID := middleware.CurrentUserID(c)
	var item models.ChangeRequest
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		deal, err := lockDeal(tx, found.DealID)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, found.ID).Error; err != nil {
			return err
		}
		before := snapshotOf(item)
		if err := fn(tx, deal, &item); err != nil {
			return err
		}
		item.UpdatedBy = &actorID
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityChangeRequest, item.ID, action, before, snapshotOf(item), actorID)
	})
	if err != nil {
		return handledOr(c, err, "Failed to save the change request")
	}
	// Approving or cancelling changes what is owed.
	alerts.ResolveFor(h.DB, models.RelatedTypeDeal, item.DealID)
	return utils.OK(c, item)
}

// openRequest answers 409 once a request is approved or cancelled.
func openRequest(c *fiber.Ctx, item *models.ChangeRequest) error {
	if item.Status != models.ChangeRequestApproved && item.Status != models.ChangeRequestCancelled {
		return nil
	}
	_ = utils.Conflict(c, "This change request is "+string(item.Status)+" and can't be changed")
	return utils.ErrHandled
}

// Patch godoc
// @Summary Edit a change request (Sales roles)
// @Description Only the keys sent change; status may be draft, sent or rejected. An approved or cancelled one can't be edited (409).
// @Tags change-requests
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Change request ID"
// @Param body body changeRequestForm true "Fields to change"
// @Success 200 {object} models.ChangeRequest
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Change request not found"
// @Failure 409 {object} map[string]interface{} "Approved or cancelled"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /change-requests/{id} [patch]
func (h *ChangeRequestHandler) Patch(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	return h.change(c, "updated", func(_ *gorm.DB, _ *models.Deal, item *models.ChangeRequest) error {
		if err := openRequest(c, item); err != nil {
			return err
		}
		if fields := readChangeRequest(keys, false, item); fields != nil {
			_ = utils.ValidationError(c, "Validation failed", fields)
			return utils.ErrHandled
		}
		return nil
	})
}

// changeApprovalForm documents the approval body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type changeApprovalForm struct {
	ApprovedByName string  `json:"approved_by_name"`
	ApprovedOn     *string `json:"approved_on"`
	DueDate        *string `json:"due_date"`
}

// Approve godoc
// @Summary Record the customer's approval of a change request (Sales roles)
// @Description approved_by_name (who at the customer said yes) is required; approved_on defaults to today and can't be later. With a price, due_date is required and a payment installment for total_amount is added to the Deal's schedule (installment_id). From then on total_amount is part of what the Deal owes. The Deal must be Won.
// @Tags change-requests
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Change request ID"
// @Param body body changeApprovalForm true "Approval"
// @Success 200 {object} models.ChangeRequest
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Change request not found"
// @Failure 409 {object} map[string]interface{} "Already approved or cancelled"
// @Failure 422 {object} map[string]interface{} "Validation error, or the Deal isn't Won"
// @Router /change-requests/{id}/approve [post]
func (h *ChangeRequestHandler) Approve(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	return h.change(c, "approved", func(tx *gorm.DB, deal *models.Deal, item *models.ChangeRequest) error {
		if err := openRequest(c, item); err != nil {
			return err
		}
		if err := requireWonDeal(c, deal); err != nil {
			return err
		}
		today := models.DateOnly(calendar.Today(time.Now()))
		var due *models.DateOnly
		r := newFieldReader(keys, true)
		r.text("approved_by_name", models.BriefMaxShort, true, &item.ApprovedByName)
		r.date("approved_on", &item.ApprovedOn)
		r.date("due_date", &due)
		if item.ApprovedOn == nil {
			item.ApprovedOn = &today
		} else if item.ApprovedOn.Time().After(today.Time()) {
			r.fail("approved_on", "in_future")
		}
		if item.TotalAmount > 0 && due == nil && r.errs["due_date"] == nil {
			r.fail("due_date", "required")
		}
		if fields := r.failed(); fields != nil {
			_ = utils.ValidationError(c, "Validation failed", fields)
			return utils.ErrHandled
		}
		item.Status = models.ChangeRequestApproved
		if item.TotalAmount <= 0 {
			return nil
		}
		// Noon server-local, so the due day reads the same in every client.
		d := due.Time()
		installment := models.PaymentInstallment{
			DealID: deal.ID, Amount: item.TotalAmount,
			DueDate: time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, time.Local),
			Note:    fmt.Sprintf("CR-%d: %s", item.Number, item.Title),
		}
		if err := tx.Create(&installment).Error; err != nil {
			return err
		}
		item.InstallmentID = &installment.ID
		return nil
	})
}

// changeCancelForm documents the cancel body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type changeCancelForm struct {
	Reason string `json:"reason"`
}

// Cancel godoc
// @Summary Cancel an approved change request (Admin/Sales Manager)
// @Description reason is required. Its installment leaves the schedule and its amount is no longer owed. 409 when a payment is linked to that installment, or when the customer has already paid more than the Deal would then owe.
// @Tags change-requests
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Change request ID"
// @Param body body changeCancelForm true "Reason"
// @Success 200 {object} models.ChangeRequest
// @Failure 404 {object} map[string]interface{} "Change request not found"
// @Failure 409 {object} map[string]interface{} "Not approved, or already paid for"
// @Failure 422 {object} map[string]interface{} "reason is missing or too long"
// @Router /change-requests/{id}/cancel [post]
func (h *ChangeRequestHandler) Cancel(c *fiber.Ctx) error {
	keys, _ := bodyKeys(c)
	return h.change(c, "cancelled", func(tx *gorm.DB, deal *models.Deal, item *models.ChangeRequest) error {
		if item.Status != models.ChangeRequestApproved {
			_ = utils.Conflict(c, "Only an approved change request can be cancelled")
			return utils.ErrHandled
		}
		r := newFieldReader(keys, true)
		r.text("reason", models.ChangeRequestMaxReason, true, &item.CancelReason)
		if fields := r.failed(); fields != nil {
			_ = utils.ValidationError(c, "Validation failed", fields)
			return utils.ErrHandled
		}
		paid, err := changeIsPaid(tx, deal, item)
		if err != nil {
			return err
		}
		if paid {
			_ = utils.Conflict(c, "The customer has already paid for this change request")
			return utils.ErrHandled
		}
		if item.InstallmentID != nil {
			// A deleted Payment may still point at the row.
			if err := tx.Unscoped().Model(&models.Payment{}).Where("installment_id = ?", *item.InstallmentID).
				Update("installment_id", nil).Error; err != nil {
				return err
			}
			if err := tx.Delete(&models.PaymentInstallment{}, *item.InstallmentID).Error; err != nil {
				return err
			}
			item.InstallmentID = nil
		}
		now := time.Now()
		item.Status, item.CancelledAt = models.ChangeRequestCancelled, &now
		return nil
	})
}

// changeIsPaid reports whether money was received for an approved request: a
// payment linked to its installment, or payments that add up to more than
// the Deal owes without it.
func changeIsPaid(tx *gorm.DB, deal *models.Deal, item *models.ChangeRequest) (bool, error) {
	if item.TotalAmount <= 0 {
		return false, nil
	}
	var payments []models.Payment
	if err := tx.Where("deal_id = ?", deal.ID).Find(&payments).Error; err != nil {
		return false, err
	}
	settled := 0.0
	for i := range payments {
		if item.InstallmentID != nil && payments[i].InstallmentID != nil && *payments[i].InstallmentID == *item.InstallmentID {
			return true, nil
		}
		settled += payments[i].SettledAmount()
	}
	owed, err := dealReceivable(tx, deal)
	if err != nil {
		return false, err
	}
	return settled > 0 && settled > owed-item.TotalAmount+utils.MoneyEpsilon, nil
}

// Delete godoc
// @Summary Delete a change request (Sales roles)
// @Description Hard delete, with an audit entry. An approved or cancelled one stays (409): cancel an approved one instead.
// @Tags change-requests
// @Security BearerAuth
// @Param id path int true "Change request ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Change request not found"
// @Failure 409 {object} map[string]interface{} "Approved or cancelled"
// @Router /change-requests/{id} [delete]
func (h *ChangeRequestHandler) Delete(c *fiber.Ctx) error {
	var found models.ChangeRequest
	if err := utils.FindByID(c, h.DB, &found, "Change request not found"); err != nil {
		return nil
	}
	if _, err := dealForSubResource(c, h.DB, fmt.Sprint(found.DealID)); err != nil {
		return respondFindErr(c, err, "Deal not found")
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockDeal(tx, found.DealID); err != nil {
			return err
		}
		var item models.ChangeRequest
		if err := tx.First(&item, found.ID).Error; err != nil {
			return err
		}
		if err := openRequest(c, &item); err != nil {
			return err
		}
		if err := tx.Delete(&item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityChangeRequest, item.ID, "deleted", snapshotOf(item), nil, middleware.CurrentUserID(c))
	})
	if err != nil {
		return handledOr(c, err, "Failed to delete the change request")
	}
	return utils.NoContent(c)
}
