// lead_scores.go — keeps Lead scores current as days pass. Recency
// (internal/scoring) decays with time since a Lead's last engagement, which
// no write triggers, so one pass per local day rescores every open Lead.
// The first pass runs at boot, which also backfills the 4-part score
// columns after the migration that added them.
package notifier

import (
	"context"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/scoring"
)

// leadScoreInterval: hourly checks, one real pass per local day — a failed
// pass is retried within the hour. Rescoring is idempotent, so two replicas
// both running the day's pass is harmless.
const leadScoreInterval = time.Hour

// StartLeadScoreRefresh launches the daily lead rescore. Stops when ctx is
// cancelled (see runEvery).
func StartLeadScoreRefresh(ctx context.Context, db *gorm.DB) {
	var mu sync.Mutex
	var lastDay time.Time
	runEvery(ctx, "lead score refresh", leadScoreInterval, func() {
		now := time.Now()
		today := calendar.Today(now)
		mu.Lock()
		done := lastDay.Equal(today)
		mu.Unlock()
		if done {
			return
		}
		changed, err := scoring.RefreshAll(db, now)
		if err != nil {
			log.Printf("notifier: lead score refresh: %v", err)
			return
		}
		mu.Lock()
		lastDay = today
		mu.Unlock()
		if changed > 0 {
			log.Printf("notifier: lead score refresh: %d lead(s) rescored", changed)
		}
	})
}
