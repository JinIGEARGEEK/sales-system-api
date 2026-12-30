package handlers

import (
	"errors"
	"log"
	"slices"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// contactActivityTypes are the activities that mean someone was in touch
// with the Lead; a note alone doesn't.
var contactActivityTypes = []models.ActivityType{
	models.ActivityTypeCall, models.ActivityTypeEmail, models.ActivityTypeMeeting,
}

// moveContactedLead moves a Lead out of the status every Lead starts in
// (New) to the next one (Contacted) when a call, email or meeting was just
// logged on it, and returns the new status, or "" when nothing moved.
//
// Logging an activity is open to every role, moving a Lead isn't, so this
// asks what PATCH /leads/:id/status would: a sales pipeline role, ownership
// (CanWrite) and, for an API key, the leads:write scope. It moves only to a
// plain status: if the next one is flagged qualified, disqualified or parked,
// where the Lead goes is a decision, so it stays put.
//
// The activity is saved by now, so a failure is logged, not returned.
func moveContactedLead(c *fiber.Ctx, db *gorm.DB, activity models.Activity) models.LeadStatus {
	if activity.RelatedType != models.RelatedTypeLead || !slices.Contains(contactActivityTypes, activity.Type) {
		return ""
	}
	if !slices.Contains(models.SalesPipelineRoles, middleware.CurrentRole(c)) {
		return ""
	}
	if _, isAPIKey := middleware.CurrentAPIKeyID(c); isAPIKey && !middleware.HasScope(c, models.ScopeLeadsWrite) {
		return ""
	}
	var lead models.Lead
	if err := db.First(&lead, activity.RelatedID).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("activities: load lead %d: %v", activity.RelatedID, err)
		}
		return ""
	}
	if lead.ConvertedDealID != nil || !CanWrite(c, lead.AssignedTo) || lead.Status != utils.DefaultLeadStage(db) {
		return ""
	}
	next := utils.NextLeadStage(db, lead.Status)
	if next == "" {
		return ""
	}
	if _, err := NewLeadHandler(db).moveToStatus(&lead, leadMove{Status: next}, middleware.CurrentUserID(c)); err != nil {
		log.Printf("activities: move contacted lead %d to %q: %v", lead.ID, next, err)
		return ""
	}
	return next
}
