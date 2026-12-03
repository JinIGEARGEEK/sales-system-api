package registry

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// Cached wraps a Lookuper with what a public government API deserves from a
// well-behaved client:
//   - a found record is cached for FoundTTL (24 h) and a "not found" for
//     NotFoundTTL (1 h), so reopening a form or refreshing right after a
//     lookup doesn't ask again; an unavailable answer is never cached;
//   - concurrent lookups of the same ID share one upstream call;
//   - upstream calls are spaced at least MinInterval apart process-wide;
//   - a lookup that would wait more than MaxWait for its slot is refused
//     with ErrBusy instead of joining an ever-longer queue (a burst of
//     lookups for different IDs, e.g. a script, must not stall everyone's
//     form for minutes).
type Cached struct {
	Next        Lookuper
	FoundTTL    time.Duration
	NotFoundTTL time.Duration
	MinInterval time.Duration
	// MaxWait caps the queue: 0 means no cap.
	MaxWait time.Duration
	Now     func() time.Time

	mu       sync.Mutex
	entries  map[string]cacheEntry
	inflight map[string]*call
	// nextSlot is the earliest time the next upstream call may start.
	nextSlot time.Time
}

type cacheEntry struct {
	snap    *models.CompanyRegistry
	err     error
	expires time.Time
}

type call struct {
	done chan struct{}
	snap *models.CompanyRegistry
	err  error
}

// maxCacheEntries bounds memory; past it, expired entries are dropped, then
// the whole cache if that isn't enough (lookups are user-driven and rare).
const maxCacheEntries = 5000

// NewCached wraps next with the default TTLs and spacing.
func NewCached(next Lookuper) *Cached {
	return &Cached{
		Next: next, FoundTTL: 24 * time.Hour, NotFoundTTL: time.Hour,
		MinInterval: 250 * time.Millisecond, MaxWait: 5 * time.Second, Now: time.Now,
	}
}

func (c *Cached) Lookup(ctx context.Context, taxID string) (*models.CompanyRegistry, error) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries, c.inflight = map[string]cacheEntry{}, map[string]*call{}
	}
	now := c.Now()
	if e, ok := c.entries[taxID]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return copySnap(e.snap), e.err
	}
	if inflight, ok := c.inflight[taxID]; ok {
		c.mu.Unlock()
		select {
		case <-inflight.done:
			return copySnap(inflight.snap), inflight.err
		case <-ctx.Done():
			return nil, ErrUnavailable
		}
	}
	if c.MaxWait > 0 && c.nextSlot.Sub(now) > c.MaxWait {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[taxID] = cl
	wait := c.reserveSlot(now)
	c.mu.Unlock()

	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			c.finish(taxID, cl, nil, ErrUnavailable, false)
			return nil, ErrUnavailable
		}
	}
	snap, err := c.Next.Lookup(ctx, taxID)
	c.finish(taxID, cl, snap, err, true)
	return copySnap(snap), err
}

// reserveSlot books the next upstream slot (c.mu held) and returns how long
// to wait for it.
func (c *Cached) reserveSlot(now time.Time) time.Duration {
	start := now
	if c.nextSlot.After(start) {
		start = c.nextSlot
	}
	c.nextSlot = start.Add(c.MinInterval)
	return start.Sub(now)
}

func (c *Cached) finish(taxID string, cl *call, snap *models.CompanyRegistry, err error, cacheable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cl.snap, cl.err = snap, err
	close(cl.done)
	delete(c.inflight, taxID)
	if !cacheable {
		return
	}
	var ttl time.Duration
	switch {
	case err == nil:
		ttl = c.FoundTTL
	case errors.Is(err, ErrNotFound):
		ttl = c.NotFoundTTL
	default:
		return
	}
	now := c.Now()
	if len(c.entries) >= maxCacheEntries {
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCacheEntries {
			c.entries = map[string]cacheEntry{}
		}
	}
	c.entries[taxID] = cacheEntry{snap: snap, err: err, expires: now.Add(ttl)}
}

// copySnap hands each caller its own copy, so one request can't change
// another's cached snapshot.
func copySnap(s *models.CompanyRegistry) *models.CompanyRegistry {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}
