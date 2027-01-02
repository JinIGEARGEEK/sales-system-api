package handlers

import (
	"errors"
	"log"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// errForbidden lets a resource-loading helper (e.g. dealForSubResource) distinguish
// "not found" from "found but not yours to write" without a second return value
// at every call site.
var errForbidden = errors.New("forbidden")

// CanWrite implements §1.7's Sales Rep scope: full CRUD on records assigned to
// them or unassigned; Admin/Sales Manager can write anything.
func CanWrite(c *fiber.Ctx, assignedTo *uint) bool {
	if middleware.IsManager(c) {
		return true
	}
	return assignedTo == nil || *assignedTo == middleware.CurrentUserID(c)
}

// respondFindErr maps errForbidden/gorm-not-found from a Deal sub-resource
// loader (dealForSubResource and friends) to the right HTTP status, so call
// sites don't need to know which occurred.
func respondFindErr(c *fiber.Ctx, err error, notFoundMsg string) error {
	if errors.Is(err, errForbidden) {
		return utils.Forbidden(c, "Not authorized to modify this deal's records")
	}
	return utils.NotFound(c, notFoundMsg)
}

// handledOr ends a handler whose transaction failed: nothing more to write
// when a response already went out (utils.ErrHandled), else a 500 with msg.
func handledOr(c *fiber.Ctx, err error, msg string) error {
	if errors.Is(err, utils.ErrHandled) {
		return nil
	}
	return utils.Internal(c, msg)
}

// errInvalidAssignee is returned by validateAssignee when assigned_to doesn't
// name an active user in a sales-pipeline role; callers answer 422 on field
// "assigned_to".
var errInvalidAssignee = errors.New("assigned_to must be an active user in a sales role")

// validateAssignee checks that id (when set) is an existing, active user whose
// role may own pipeline records (models.SalesPipelineRoles). nil is valid.
func validateAssignee(db *gorm.DB, id *uint) error {
	return validateAssigneeIn(db, id, models.SalesPipelineRoles)
}

// validateAssigneeIn is validateAssignee for a given role set (Tasks also
// take Operation: models.TaskAssigneeRoles).
func validateAssigneeIn(db *gorm.DB, id *uint, roles []models.Role) error {
	if id == nil {
		return nil
	}
	var n int64
	if err := db.Model(&models.User{}).
		Where("id = ? AND is_active = ? AND role IN ?", *id, true, roles).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return errInvalidAssignee
	}
	return nil
}

// respondAssigneeErr writes the response for a validateAssignee error.
func respondAssigneeErr(c *fiber.Ctx, err error) error {
	if errors.Is(err, errInvalidAssignee) {
		return utils.ValidationError(c, err.Error(), map[string][]string{"assigned_to": {"invalid"}})
	}
	return utils.Internal(c, "Failed to validate assignee")
}

// Handing work on (2026-12-05): whoever may write a record (CanWrite on its
// current owner) may give it to any active user who can own it
// (validateAssignee), or unassign it; before, only Admin/Sales Manager could
// assign to someone else. Every owner change is audited ("reassigned", see
// auditOwnerChange) so a hand-off can be traced.

// auditOwnerChange writes a "reassigned" audit row when a write changed a
// record's assigned_to (before → after). No row when nothing changed.
func auditOwnerChange(db *gorm.DB, entityType string, entityID uint, before, after *uint, actorID uint) error {
	if sameAssignee(before, after) {
		return nil
	}
	return utils.WriteAuditLog(db, entityType, entityID, "reassigned",
		models.JSONMap{"assigned_to": before}, models.JSONMap{"assigned_to": after}, actorID)
}

// auditOwnerOnCreate audits a new record created for someone other than its
// creator (a hand-off at creation). Creating one for yourself or unassigned
// isn't logged. A failure is logged, not returned: the record is saved.
func auditOwnerOnCreate(db *gorm.DB, entityType string, entityID uint, owner *uint, actorID uint) {
	if owner == nil || *owner == actorID {
		return
	}
	if err := auditOwnerChange(db, entityType, entityID, nil, owner, actorID); err != nil {
		log.Printf("audit %s %d assignment: %v", entityType, entityID, err)
	}
}

// notifyLeadAssigned rings the bell of the Lead's owner when someone else
// gave it to them (before = the previous owner, nil on a create). A bulk
// reassign doesn't: one alert per row would bury the bell.
func notifyLeadAssigned(tx *gorm.DB, lead models.Lead, before *uint, actorID uint) error {
	if lead.AssignedTo == nil || *lead.AssignedTo == actorID || sameAssignee(before, lead.AssignedTo) {
		return nil
	}
	leadID := lead.ID
	return tx.Create(&models.Notification{
		UserID: *lead.AssignedTo, Kind: models.NotificationKindLeadAssigned,
		LeadID: &leadID, ActorID: &actorID, Title: lead.Name,
	}).Error
}

// sameAssignee reports whether two nullable assigned_to values are equal.
func sameAssignee(a, b *uint) bool {
	return utils.UintPtrEqual(a, b)
}

// checkNewAssignee applies the incoming-assignee rule a write that sets
// assigned_to shares: when next differs from current, validateAssignee (422
// on assigned_to). Anyone may hand a record on (see auditOwnerChange). An
// unchanged assignee isn't re-validated, so a record still owned by a
// since-deactivated user stays editable. Pass current nil on a create.
//
// Returns utils.ErrHandled once a response is written; the caller should
// `return nil`.
func checkNewAssignee(c *fiber.Ctx, db *gorm.DB, current, next *uint, forbiddenMsg string) error {
	return checkNewAssigneeIn(c, db, current, next, forbiddenMsg, models.SalesPipelineRoles)
}

// checkNewAssigneeIn is checkNewAssignee for a given assignee role set.
func checkNewAssigneeIn(c *fiber.Ctx, db *gorm.DB, current, next *uint, forbiddenMsg string, roles []models.Role) error {
	if sameAssignee(current, next) {
		return nil
	}
	if err := validateAssigneeIn(db, next, roles); err != nil {
		_ = respondAssigneeErr(c, err)
		return utils.ErrHandled
	}
	return nil
}
