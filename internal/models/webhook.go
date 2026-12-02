package models

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// WebhookSubscription is an outbound webhook an Admin registers so another
// system (expense, marketing, operations) is told about CRM changes instead
// of polling the Open API. Every matching event is queued as a
// WebhookDelivery and POSTed to URL, signed with Secret (internal/webhooks).
type WebhookSubscription struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Name      string    `gorm:"not null" json:"name"`
	URL       string    `gorm:"not null" json:"url"`
	// Secret signs every delivery (HMAC-SHA256). Stored as given, since the
	// server has to sign with it; shown to the Admin only at create/rotate.
	Secret string `gorm:"not null" json:"-"`
	// Events is the event names this subscription receives (WebhookEvents),
	// or ["*"] for all of them.
	Events    pq.StringArray `gorm:"type:text[];not null" json:"events"`
	IsActive  bool           `gorm:"not null;default:true" json:"is_active"`
	CreatedBy *uint          `json:"created_by,omitempty"`
}

func (WebhookSubscription) TableName() string { return "webhook_subscriptions" }

type WebhookDeliveryStatus string

const (
	WebhookDeliveryPending   WebhookDeliveryStatus = "pending"
	WebhookDeliveryDelivered WebhookDeliveryStatus = "delivered"
	WebhookDeliveryFailed    WebhookDeliveryStatus = "failed"
)

// WebhookDelivery is one event queued for one subscription. The delivery
// worker (notifier.StartWebhookDelivery) POSTs pending rows whose
// NextAttemptAt has passed, retrying with backoff until it gets a 2xx or
// runs out of attempts.
type WebhookDelivery struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	SubscriptionID uint      `gorm:"not null;index" json:"subscription_id"`
	// EventID is the same for every subscription's copy of one event, so a
	// receiver can de-duplicate a redelivery.
	EventID        string                `gorm:"type:varchar(36);not null;index" json:"event_id"`
	Event          string                `gorm:"type:varchar(64);not null" json:"event"`
	Payload        json.RawMessage       `gorm:"type:jsonb;not null" json:"payload"`
	Status         WebhookDeliveryStatus `gorm:"type:varchar(16);not null;default:'pending';index:idx_webhook_deliveries_due,priority:1" json:"status"`
	Attempts       int                   `gorm:"not null;default:0" json:"attempts"`
	NextAttemptAt  time.Time             `gorm:"not null;index:idx_webhook_deliveries_due,priority:2" json:"next_attempt_at"`
	LastStatusCode *int                  `json:"last_status_code"`
	LastError      string                `json:"last_error"`
	DeliveredAt    *time.Time            `json:"delivered_at"`
}

func (WebhookDelivery) TableName() string { return "webhook_deliveries" }

// Webhook event names. "<resource>.created/updated" fire on every create
// and update of that resource (staff app and Open API alike); the others
// mark a specific transition.
const (
	EventCompanyCreated    = "company.created"
	EventCompanyUpdated    = "company.updated"
	EventContactCreated    = "contact.created"
	EventContactUpdated    = "contact.updated"
	EventProspectCreated   = "prospect.created"
	EventProspectUpdated   = "prospect.updated"
	EventProspectConverted = "prospect.converted"
	EventLeadCreated       = "lead.created"
	EventLeadUpdated       = "lead.updated"
	EventLeadConverted     = "lead.converted"
	EventDealCreated       = "deal.created"
	EventDealUpdated       = "deal.updated"
	EventDealStageChanged  = "deal.stage_changed"
	EventDealWon           = "deal.won"
	EventDealLost          = "deal.lost"
	EventContractCreated   = "contract.created"
	EventContractUpdated   = "contract.updated"
	EventPaymentCreated    = "payment.created"
	EventPaymentUpdated    = "payment.updated"
	EventPaymentDeleted    = "payment.deleted"
	EventProjectCreated    = "project.created"
	EventProjectUpdated    = "project.updated"
	EventTaskCreated       = "task.created"
	EventTaskUpdated       = "task.updated"
	EventTaskCompleted     = "task.completed"
	EventCampaignCreated   = "campaign.created"
	EventWebhookPing       = "webhook.ping"
)

// WebhookEvents is every event a subscription may list.
var WebhookEvents = []string{
	EventCompanyCreated, EventCompanyUpdated,
	EventContactCreated, EventContactUpdated,
	EventProspectCreated, EventProspectUpdated, EventProspectConverted,
	EventLeadCreated, EventLeadUpdated, EventLeadConverted,
	EventDealCreated, EventDealUpdated, EventDealStageChanged, EventDealWon, EventDealLost,
	EventContractCreated, EventContractUpdated,
	EventPaymentCreated, EventPaymentUpdated, EventPaymentDeleted,
	EventProjectCreated, EventProjectUpdated,
	EventTaskCreated, EventTaskUpdated, EventTaskCompleted,
	EventCampaignCreated,
	EventWebhookPing,
}

// IsValidWebhookEvent reports whether e is "*" or in WebhookEvents.
func IsValidWebhookEvent(e string) bool {
	if e == "*" {
		return true
	}
	for _, v := range WebhookEvents {
		if v == e {
			return true
		}
	}
	return false
}
