package handlers

import (
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/models"
)

// Handlers call alerts.ResolveFor after a write that can settle a record's
// alert Tasks, so they are gone from the list as soon as the work is done. A
// write that doesn't (a delete, a bulk change) is picked up by the notifier's
// next pass, within 15 minutes.

// resolveDealAlerts closes the alert Tasks a saved Deal settles. A stage move
// is also logged as contact with its Company (logDealStageActivity).
func resolveDealAlerts(db *gorm.DB, deal models.Deal, stageChanged bool) {
	alerts.ResolveFor(db, models.RelatedTypeDeal, deal.ID)
	if stageChanged {
		alerts.ResolveFor(db, models.RelatedTypeCompany, deal.CompanyID)
	}
}

// idsOf returns the ids that are set, for ResolveFor on optional links.
func idsOf(refs ...*uint) []uint {
	var ids []uint
	for _, id := range refs {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	return ids
}
