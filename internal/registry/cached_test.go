package registry

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
)

type fakeLookuper struct {
	calls atomic.Int32
	delay time.Duration
	fn    func(taxID string) (*models.CompanyRegistry, error)
}

func (f *fakeLookuper) Lookup(_ context.Context, taxID string) (*models.CompanyRegistry, error) {
	f.calls.Add(1)
	time.Sleep(f.delay)
	return f.fn(taxID)
}

func newTestCached(next Lookuper, now *time.Time) *Cached {
	c := NewCached(next)
	c.MinInterval = 0
	c.Now = func() time.Time { return *now }
	return c
}

func TestCached_CachesFoundAndNotFound(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	fake := &fakeLookuper{fn: func(id string) (*models.CompanyRegistry, error) {
		if id == "missing" {
			return nil, ErrNotFound
		}
		return &models.CompanyRegistry{JuristicID: id, NameTH: "บริษัท ก"}, nil
	}}
	c := newTestCached(fake, &now)

	for i := 0; i < 3; i++ {
		snap, err := c.Lookup(context.Background(), "found")
		require.NoError(t, err)
		assert.Equal(t, "found", snap.JuristicID)
		_, err = c.Lookup(context.Background(), "missing")
		assert.ErrorIs(t, err, ErrNotFound)
	}
	assert.Equal(t, int32(2), fake.calls.Load(), "one upstream call per ID")

	// A caller mutating its copy doesn't change the cache.
	snap, _ := c.Lookup(context.Background(), "found")
	snap.NameTH = "changed"
	again, _ := c.Lookup(context.Background(), "found")
	assert.Equal(t, "บริษัท ก", again.NameTH)

	now = now.Add(2 * time.Hour) // not-found expired (1 h), found still cached (24 h)
	_, _ = c.Lookup(context.Background(), "found")
	_, _ = c.Lookup(context.Background(), "missing")
	assert.Equal(t, int32(3), fake.calls.Load())

	now = now.Add(23 * time.Hour)
	_, _ = c.Lookup(context.Background(), "found")
	assert.Equal(t, int32(4), fake.calls.Load())
}

func TestCached_NeverCachesUnavailable(t *testing.T) {
	now := time.Now()
	fake := &fakeLookuper{fn: func(string) (*models.CompanyRegistry, error) { return nil, ErrUnavailable }}
	c := newTestCached(fake, &now)
	_, err := c.Lookup(context.Background(), "x")
	assert.ErrorIs(t, err, ErrUnavailable)
	_, _ = c.Lookup(context.Background(), "x")
	assert.Equal(t, int32(2), fake.calls.Load())
}

func TestCached_SharesConcurrentLookups(t *testing.T) {
	now := time.Now()
	fake := &fakeLookuper{delay: 50 * time.Millisecond, fn: func(id string) (*models.CompanyRegistry, error) {
		return &models.CompanyRegistry{JuristicID: id}, nil
	}}
	c := newTestCached(fake, &now)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, err := c.Lookup(context.Background(), "same")
			assert.NoError(t, err)
			assert.Equal(t, "same", snap.JuristicID)
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), fake.calls.Load())
}

func TestCached_SpacesUpstreamCalls(t *testing.T) {
	fake := &fakeLookuper{fn: func(id string) (*models.CompanyRegistry, error) { return &models.CompanyRegistry{JuristicID: id}, nil }}
	c := NewCached(fake)
	c.MinInterval = 40 * time.Millisecond
	start := time.Now()
	for _, id := range []string{"a", "b", "c"} {
		_, err := c.Lookup(context.Background(), id)
		require.NoError(t, err)
	}
	assert.GreaterOrEqual(t, time.Since(start), 80*time.Millisecond, "three calls need two gaps")
}

func TestCached_CancelledWhileWaiting(t *testing.T) {
	fake := &fakeLookuper{fn: func(id string) (*models.CompanyRegistry, error) { return &models.CompanyRegistry{JuristicID: id}, nil }}
	c := NewCached(fake)
	c.MinInterval = time.Hour
	c.MaxWait = 0 // queue, don't refuse
	_, _ = c.Lookup(context.Background(), "first")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := c.Lookup(ctx, "second")
	assert.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, int32(1), fake.calls.Load())
}

func TestCached_RefusesWhenQueueIsTooLong(t *testing.T) {
	fake := &fakeLookuper{fn: func(id string) (*models.CompanyRegistry, error) { return &models.CompanyRegistry{JuristicID: id}, nil }}
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	c := NewCached(fake)
	c.Now = func() time.Time { return now }
	c.MinInterval = time.Hour
	c.MaxWait = time.Minute
	_, err := c.Lookup(context.Background(), "first")
	require.NoError(t, err, "nothing queued: goes straight through")

	_, err = c.Lookup(context.Background(), "second")
	assert.ErrorIs(t, err, ErrBusy, "the next slot is an hour away, past MaxWait")
	assert.Equal(t, int32(1), fake.calls.Load())

	got, err := c.Lookup(context.Background(), "first")
	require.NoError(t, err, "a cached ID is still answered while the queue is full")
	assert.Equal(t, "first", got.JuristicID)

	now = now.Add(time.Hour)
	_, err = c.Lookup(context.Background(), "second")
	assert.NoError(t, err, "a refusal isn't cached")
}

func TestSetDefault(t *testing.T) {
	prev := SetDefault(nil)
	defer SetDefault(prev)
	_, err := Default().Lookup(context.Background(), "0107544000108")
	assert.ErrorIs(t, err, ErrUnavailable, "nil means switched off")
}
