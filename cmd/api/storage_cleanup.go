package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/uploads"
)

// runStorageCleanup is `./api storage-cleanup [-apply] [-min-age 24h]`: it
// lists the stored files no Attachment, Quote or Contract points to (see
// internal/uploads) and, with -apply, deletes them. Without -apply it only
// reports. Uses the same env as the server (STORAGE_BACKEND, S3_*, DB) and
// runs no migrations. On Railway: `railway ssh` into sales-system-api, then
// `./api storage-cleanup`.
func runStorageCleanup(args []string) int {
	fs := flag.NewFlagSet("storage-cleanup", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "delete the orphaned files (default: report only)")
	minAge := fs.Duration("min-age", uploads.DefaultMinAge, "never touch files younger than this")
	verbose := fs.Bool("v", false, "print every orphaned key")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *minAge < 0 {
		fmt.Fprintln(os.Stderr, "-min-age can't be negative")
		return 2
	}

	cfg := config.Load()
	storage, err := newStorageBackend(cfg)
	if err != nil {
		log.Print(err)
		return 1
	}
	db, err := database.Connect(cfg)
	if err != nil {
		log.Printf("failed to connect to database: %v", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rep, err := uploads.Cleanup(ctx, db, storage, uploads.Options{MinAge: *minAge, Apply: *apply})
	if err != nil {
		log.Print(err)
		return 1
	}
	if *verbose {
		for _, key := range rep.Orphans {
			fmt.Println(key)
		}
	}
	fmt.Printf("storage backend %q: %d files, %d in use, %d newer than %s (kept), %d not made by this API (kept)\n",
		cfg.StorageBackend, rep.Scanned, rep.Referenced, rep.TooNew, *minAge, rep.Foreign)
	fmt.Printf("orphaned: %d files, %.1f MB\n", len(rep.Orphans), float64(rep.OrphanBytes)/(1<<20))
	if !*apply {
		if len(rep.Orphans) > 0 {
			fmt.Println("dry run — nothing deleted. Run again with -apply to delete them.")
		}
		return 0
	}
	fmt.Printf("deleted %d, failed %d\n", rep.Deleted, rep.Failed)
	if rep.Failed > 0 {
		return 1
	}
	return 0
}
