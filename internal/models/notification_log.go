package models

import "time"

// NotificationLog records that NotificationRule RuleID already fired for
// entity EntityID in Context: the idempotency mechanism the background
// notifier ticker uses in place of Task's single NotifiedAt column, since one
// rule fires against many entities, and a "deal" rule can validly re-fire if
// the Deal idles again after later moving to a different stage. Context is
// the Deal's stage at the time of firing for "deal" rules (followed by
// "|<last activity time>" when it fires again in a stage it already fired
// in), the Prospect's status for "prospect", the stale tier for "company",
// "due_soon"/"overdue" for "payment_installment" (one alert per state), the
// date itself for "customer_product_renewal"/"contract_expiry"/
// "deal_close_date", "first" (the owner) or "late" (the managers) for
// "lead", or "" for "quote"/"contract" rules (which only ever need to fire
// once per entity: their validity/target date doesn't change after the fact).
type NotificationLog struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	RuleID     uint      `gorm:"not null;uniqueIndex:idx_notification_log_unique" json:"rule_id"`
	EntityID   uint      `gorm:"not null;uniqueIndex:idx_notification_log_unique" json:"entity_id"`
	Context    string    `gorm:"not null;default:'';uniqueIndex:idx_notification_log_unique" json:"context"`
	NotifiedAt time.Time `json:"notified_at"`
	// EntityType is the rule's type when it fired, which says what EntityID
	// is an id of even if an Admin has since given the rule another type.
	// "" on rows from before the column existed.
	EntityType NotificationEntityType `gorm:"type:varchar(32);not null;default:''" json:"-"`
}

func (NotificationLog) TableName() string { return "notification_logs" }
