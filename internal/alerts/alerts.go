// Package alerts closes the Tasks that notification rules created
// (internal/notifier/workflow_rules.go) once their reason is gone: the deal
// moved on, the quote was accepted, the installment was paid. The person who
// did the work shouldn't also have to tick off the reminder about it.
//
// It runs in two places: Sweep on the rules ticker, for every open alert
// Task, and ResolveFor right after a write that can settle a record's
// alerts. It is a package of its own because handlers don't import notifier.
package alerts

import (
	"log"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// sweepBatch is how many open alert Tasks Sweep loads and checks at a time.
const sweepBatch = 500

// alert is one alert Task with the rule firing it came from.
type alert struct {
	TaskID      uint
	RelatedType models.TaskRelatedType
	RelatedID   uint

	LogID      uint
	RuleID     uint
	EntityType models.NotificationEntityType
	// EntityID is an id of EntityType. For a type that is the related record
	// itself, checkers use RelatedID, which a merge re-points.
	EntityID   uint
	Context    string
	NotifiedAt time.Time
	// ThresholdDays is the rule's setting today, not when it fired.
	ThresholdDays int
}

// Sweep closes every open alert Task whose reason is gone, including those
// of rules an Admin has since deactivated.
func Sweep(db *gorm.DB, now time.Time) {
	var after uint
	for {
		var batch []alert
		err := openAlerts(db).Where("tasks.id > ?", after).
			Order("tasks.id").Limit(sweepBatch).Scan(&batch).Error
		if err != nil {
			log.Printf("alerts: load open alert tasks: %v", err)
			return
		}
		closeSettled(db, batch, now)
		if len(batch) < sweepBatch {
			return
		}
		after = batch[len(batch)-1].TaskID
	}
}

// ResolveFor is Sweep for the alert Tasks on the given records only. Call it
// after a write to one of them has committed. That write already succeeded,
// so a failure here is logged, and the next Sweep tries again.
func ResolveFor(db *gorm.DB, relatedType models.TaskRelatedType, ids ...uint) {
	if len(ids) == 0 {
		return
	}
	var open []alert
	err := openAlerts(db).Where("tasks.related_type = ? AND tasks.related_id IN ?", relatedType, ids).
		Order("tasks.id").Scan(&open).Error
	if err != nil {
		log.Printf("alerts: load open alert tasks of %s %v: %v", relatedType, ids, err)
		return
	}
	closeSettled(db, open, time.Now())
}

// ReasonGone reports whether the alert behind taskID is settled, whatever
// the Task's own status. False when the Task isn't an alert, or when it
// can't be told.
func ReasonGone(db *gorm.DB, taskID uint) bool {
	var found []alert
	if err := allAlerts(db).Where("tasks.id = ?", taskID).Scan(&found).Error; err != nil {
		log.Printf("alerts: load alert of task %d: %v", taskID, err)
		return false
	}
	return len(settled(db, found, time.Now())) > 0
}

func allAlerts(db *gorm.DB) *gorm.DB {
	return db.Table("tasks").
		Select("tasks.id AS task_id, tasks.related_type, tasks.related_id, l.id AS log_id, l.rule_id, " +
			"l.entity_type, l.entity_id, l.context, l.notified_at, r.threshold_days").
		Joins("JOIN notification_logs l ON l.id = tasks.notification_log_id").
		Joins("JOIN notification_rules r ON r.id = l.rule_id")
}

func openAlerts(db *gorm.DB) *gorm.DB {
	return allAlerts(db).Where("tasks.status = ?", models.TaskStatusPending)
}

// settled returns the alerts whose reason is gone. A type whose records
// can't be loaded is left out: a failed query must not read as "deleted".
func settled(db *gorm.DB, open []alert, now time.Time) []alert {
	byType := map[models.NotificationEntityType][]alert{}
	for _, a := range open {
		byType[a.EntityType] = append(byType[a.EntityType], a)
	}
	var out []alert
	for entityType, group := range byType {
		check, ok := checkers[entityType]
		if !ok {
			continue
		}
		gone, err := check(db, group, now)
		if err != nil {
			log.Printf("alerts: check %s alerts: %v", entityType, err)
			continue
		}
		for _, a := range group {
			if gone(a) {
				out = append(out, a)
			}
		}
	}
	return out
}

func closeSettled(db *gorm.DB, open []alert, now time.Time) {
	for _, a := range settled(db, open, now) {
		if err := closeTask(db, a, now); err != nil {
			log.Printf("alerts: close task %d: %v", a.TaskID, err)
		}
	}
}

// closeTask marks the Task done and its bell notifications read. The UPDATE
// is the claim: it matches only while the Task is still open, so of two API
// instances (or a request and the ticker) one closes it and sends the
// webhooks, the same pair a person completing it sends (TaskHandler.Toggle).
func closeTask(db *gorm.DB, a alert, now time.Time) error {
	closed := false
	err := db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Task{}).
			Where("id = ? AND status = ? AND notification_log_id = ?", a.TaskID, models.TaskStatusPending, a.LogID).
			Updates(map[string]interface{}{"status": models.TaskStatusDone, "auto_closed_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		closed = true
		return tx.Model(&models.Notification{}).
			Where("task_id = ? AND read_at IS NULL", a.TaskID).Update("read_at", now).Error
	})
	if err != nil || !closed {
		return err
	}
	var task models.Task
	if err := db.First(&task, a.TaskID).Error; err != nil {
		return err
	}
	webhooks.Emit(db, models.EventTaskUpdated, task)
	webhooks.Emit(db, models.EventTaskCompleted, task)
	return nil
}
