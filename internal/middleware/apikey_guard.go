package middleware

import (
	"strconv"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

// APIKeyFailureGuard limits failed API-key authentications per client IP.
// It goes in front of RequireAPIKey: every unknown key costs RequireAPIKey a
// database lookup (an unknown key can't be cached without letting an attacker
// fill the cache with random keys), so a client that keeps sending bad keys
// is turned away with 429 before reaching it — no lookup at all — until its
// window ends.
//
// Only 401s from what follows count, so an integration with a valid key is
// never limited by this however many requests it makes (its 403/404/422s
// don't count either); the per-key openLimiter covers volume.
//
// State is per process and bounded: at most maxGuardEntries IPs are
// tracked; past that, expired entries are dropped, then everything (an
// attacker rotating IPs fast enough to fill it gains nothing but a reset).
func APIKeyFailureGuard(keyFn func(*fiber.Ctx) string, maxFailures int, window time.Duration) fiber.Handler {
	g := &failureGuard{max: maxFailures, window: window, now: time.Now, entries: map[string]*failureEntry{}}
	return func(c *fiber.Ctx) error {
		ip := keyFn(c)
		if wait, blocked := g.blocked(ip); blocked {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(wait.Seconds())+1))
			return utils.ErrorResponse(c, fiber.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Too many requests with an invalid API key — try again later")
		}
		err := c.Next()
		// A missing header costs RequireAPIKey no lookup, so only a key that
		// was sent and refused counts.
		if c.Response().StatusCode() == fiber.StatusUnauthorized && c.Get(apiKeyHeader) != "" {
			g.fail(ip)
		}
		return err
	}
}

const maxGuardEntries = 10000

type failureEntry struct {
	count int
	start time.Time
}

type failureGuard struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	now     func() time.Time
	entries map[string]*failureEntry
}

// blocked reports whether ip has used up its failures in the current
// window, and how long until the window ends.
func (g *failureGuard) blocked(ip string) (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.entries[ip]
	if !ok {
		return 0, false
	}
	left := g.window - g.now().Sub(e.start)
	if left <= 0 {
		delete(g.entries, ip)
		return 0, false
	}
	return left, e.count >= g.max
}

func (g *failureGuard) fail(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	e, ok := g.entries[ip]
	if !ok || now.Sub(e.start) >= g.window {
		if !ok && len(g.entries) >= maxGuardEntries {
			for k, old := range g.entries {
				if now.Sub(old.start) >= g.window {
					delete(g.entries, k)
				}
			}
			if len(g.entries) >= maxGuardEntries {
				g.entries = map[string]*failureEntry{}
			}
		}
		g.entries[ip] = &failureEntry{count: 1, start: now}
		return
	}
	e.count++
}
