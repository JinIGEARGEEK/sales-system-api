package handlers

import (
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// emitDealCreated queues deal.created, plus deal.won/deal.lost for a Deal
// created straight into a closed stage.
func emitDealCreated(db *gorm.DB, deal models.Deal) {
	webhooks.Emit(db, models.EventDealCreated, deal)
	switch deal.Status {
	case models.DealStatusWon:
		webhooks.Emit(db, models.EventDealWon, deal)
	case models.DealStatusLost:
		webhooks.Emit(db, models.EventDealLost, deal)
	}
}

// emitDealUpdated queues deal.updated and, from the Deal's stage/status
// before the write, deal.stage_changed and deal.won/deal.lost when those
// changed. payload is what the endpoint returned.
func emitDealUpdated(db *gorm.DB, prevStage models.DealStage, prevStatus models.DealStatus, deal models.Deal, payload interface{}) {
	webhooks.Emit(db, models.EventDealUpdated, payload)
	if deal.Stage != prevStage {
		webhooks.Emit(db, models.EventDealStageChanged, map[string]interface{}{
			"from_stage": prevStage, "to_stage": deal.Stage, "deal": payload,
		})
	}
	if deal.Status != prevStatus {
		switch deal.Status {
		case models.DealStatusWon:
			webhooks.Emit(db, models.EventDealWon, payload)
		case models.DealStatusLost:
			webhooks.Emit(db, models.EventDealLost, payload)
		}
	}
}
