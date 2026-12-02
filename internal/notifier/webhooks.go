// webhooks.go — delivers queued outbound webhooks (internal/webhooks).
package notifier

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// webhookInterval is how often due deliveries are picked up, so a receiver
// hears about an event within about this long.
const webhookInterval = 5 * time.Second

// StartWebhookDelivery launches the delivery worker, which also prunes
// finished deliveries older than webhooks.Retention once an hour. Safe on
// several replicas: deliveries are claimed with FOR UPDATE SKIP LOCKED, and
// pruning twice is harmless.
func StartWebhookDelivery(ctx context.Context, db *gorm.DB, cfg *config.Config) {
	opts := webhooks.Options{AllowPrivate: cfg.WebhookAllowPrivate}
	var lastPrune time.Time // only touched by this job's goroutine
	runEvery(ctx, "webhook delivery", webhookInterval, func() {
		if now := time.Now(); now.Sub(lastPrune) >= time.Hour {
			lastPrune = now
			if _, err := webhooks.Prune(db, now); err != nil {
				log.Printf("notifier: prune webhook deliveries: %v", err)
			}
		}
		for {
			n, err := webhooks.DeliverDue(db, opts, 50)
			if err != nil {
				log.Printf("notifier: webhook delivery: %v", err)
				return
			}
			if n < 50 || ctx.Err() != nil {
				return
			}
		}
	})
}
