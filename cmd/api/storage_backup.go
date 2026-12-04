package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/uploads"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// runStorageBackup is `./api storage-backup [-mirror]`: it copies every
// stored upload that the backup bucket doesn't have yet into it (see
// uploads.Backup). The source is the server's own storage (STORAGE_BACKEND,
// S3_*); the backup bucket is BACKUP_S3_BUCKET, BACKUP_S3_REGION,
// BACKUP_S3_ACCESS_KEY_ID, BACKUP_S3_SECRET_ACCESS_KEY and optionally
// BACKUP_S3_ENDPOINT / BACKUP_S3_FORCE_PATH_STYLE — a different bucket,
// ideally at a different provider or account. Needs no database. Meant for a
// scheduled job (a Railway cron service running this image with this
// command).
func runStorageBackup(args []string) int {
	fs := flag.NewFlagSet("storage-backup", flag.ContinueOnError)
	mirror := fs.Bool("mirror", false, "also remove backup files that are no longer in storage (default: never remove)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg := config.Load()
	source, err := newStorageBackend(cfg)
	if err != nil {
		log.Print(err)
		return 1
	}
	env := os.Getenv
	if missing := missingVars(
		"BACKUP_S3_BUCKET", env("BACKUP_S3_BUCKET"),
		"BACKUP_S3_REGION", env("BACKUP_S3_REGION"),
		"BACKUP_S3_ACCESS_KEY_ID", env("BACKUP_S3_ACCESS_KEY_ID"),
		"BACKUP_S3_SECRET_ACCESS_KEY", env("BACKUP_S3_SECRET_ACCESS_KEY"),
	); len(missing) > 0 {
		log.Printf("storage-backup requires %s to be set", strings.Join(missing, ", "))
		return 1
	}
	if env("BACKUP_S3_BUCKET") == cfg.S3Bucket && env("BACKUP_S3_ENDPOINT") == cfg.S3Endpoint {
		log.Print("BACKUP_S3_BUCKET is the storage bucket itself — a backup must go elsewhere")
		return 1
	}
	target, err := utils.NewS3Storage(context.Background(), env("BACKUP_S3_BUCKET"), env("BACKUP_S3_REGION"), env("BACKUP_S3_ENDPOINT"),
		env("BACKUP_S3_ACCESS_KEY_ID"), env("BACKUP_S3_SECRET_ACCESS_KEY"), env("BACKUP_S3_FORCE_PATH_STYLE") == "true")
	if err != nil {
		log.Print(err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rep, err := uploads.Backup(ctx, source, target, *mirror)
	if err != nil {
		log.Print(err)
		return 1
	}
	fmt.Printf("storage-backup: %d files in storage, %d copied (%.1f MB), %d already backed up",
		rep.SourceObjects, rep.Copied, float64(rep.CopiedBytes)/(1<<20), rep.UpToDate)
	if *mirror {
		fmt.Printf(", %d removed from backup", rep.Removed)
	}
	fmt.Println()
	for _, f := range rep.Failed {
		fmt.Println("failed:", f)
	}
	if len(rep.Failed) > 0 {
		return 1
	}
	return 0
}
