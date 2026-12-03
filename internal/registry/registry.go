// Package registry looks a Thai juristic person up in an official registry by
// its 13-digit tax ID, for prefilling a Company (GET
// /companies/registry-lookup) and keeping its registry snapshot
// (models.CompanyRegistry, POST /companies/:id/registry/refresh).
//
// The one source today is the Department of Business Development's open data
// API (dbd.go): public, JSON, no key, licensed "Open Data Common". It is
// reached only from the server, through Cached (24 h cache, a global request
// rate cap), never from browsers. Lookuper lets another source (e.g. the
// Revenue Department's VAT service) slot in later.
package registry

import (
	"context"
	"errors"
	"sync"

	"github.com/igeargeek/sales-system-api/internal/models"
)

var (
	// ErrNotFound: the registry has no juristic person with that ID.
	ErrNotFound = errors.New("registry: no juristic person with that ID")
	// ErrUnavailable: the registry couldn't be asked or gave an answer that
	// couldn't be read (down, timed out, changed format, or lookups are
	// switched off). Callers say "try again later / fill it in by hand".
	ErrUnavailable = errors.New("registry: unavailable")
	// ErrBusy: too many lookups are already queued for the registry (Cached's
	// MaxWait); the caller should retry in a few seconds. Never cached.
	ErrBusy = errors.New("registry: too many lookups queued")
)

// Lookuper finds one juristic person by its normalized 13-digit tax ID.
type Lookuper interface {
	Lookup(ctx context.Context, taxID string) (*models.CompanyRegistry, error)
}

var (
	defaultMu sync.RWMutex
	current   Lookuper = disabled{}
)

// Default is the process-wide Lookuper the handlers use: set once at boot by
// routes.Setup from config, and swapped by tests via SetDefault.
func Default() Lookuper {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return current
}

// SetDefault replaces the process-wide Lookuper and returns the previous one,
// so a test can restore it.
func SetDefault(l Lookuper) Lookuper {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	prev := current
	if l == nil {
		l = disabled{}
	}
	current = l
	return prev
}

// disabled answers every lookup with ErrUnavailable (DBD_REGISTRY_URL empty).
type disabled struct{}

func (disabled) Lookup(context.Context, string) (*models.CompanyRegistry, error) {
	return nil, ErrUnavailable
}
