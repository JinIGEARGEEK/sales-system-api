// Package uploads finds and removes stored files that no record points to
// any more ("orphans"): files of records deleted before deletes removed
// their files, files whose record failed to save, and deletes whose storage
// call failed (handlers.removeUpload only logs that). Run it with
// `./api storage-cleanup` (cmd/api/storage_cleanup.go).
package uploads

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

// DefaultMinAge: objects younger than this are never touched, so a file
// saved a moment before its record is committed isn't taken for an orphan.
const DefaultMinAge = 24 * time.Hour

// uploadKeyPattern is the shape of every key Storage.Save makes
// ("<unix nanos>-<uuid><ext>"). Anything else in the bucket wasn't put there
// by this API and is never deleted.
var uploadKeyPattern = regexp.MustCompile(`^[0-9]+-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[a-z]+$`)

// referenceQuery selects every stored file URL a record points to. Keep in
// step with the columns handlers write utils.UploadURL into.
const referenceQuery = `
SELECT file_url AS url FROM attachments WHERE file_url LIKE '/uploads/%'
UNION ALL
SELECT file_url FROM quotes WHERE file_url LIKE '/uploads/%'
UNION ALL
SELECT signed_file_url FROM contracts WHERE signed_file_url LIKE '/uploads/%'
UNION ALL
SELECT completion_file_url FROM projects WHERE completion_file_url LIKE '/uploads/%'
UNION ALL
SELECT f->>'url' FROM projects, jsonb_array_elements(projects.completion_files) AS f WHERE f->>'url' LIKE '/uploads/%'`

// Report is what one cleanup run found and did.
type Report struct {
	Scanned     int      // objects listed
	Referenced  int      // of those, pointed to by a record
	TooNew      int      // unreferenced but younger than MinAge (kept)
	Foreign     int      // not a key this API makes (kept)
	Orphans     []string // unreferenced, old enough: deleted when Apply
	OrphanBytes int64
	Deleted     int
	Failed      int
}

// Options for Cleanup.
type Options struct {
	MinAge time.Duration
	// Apply deletes the orphans; false only reports them (dry run).
	Apply bool
	Now   time.Time
}

// Cleanup lists storage, then loads every referenced key, and reports (or,
// with Apply, deletes) the objects that are old enough, look like ours and
// aren't referenced. The listing comes first on purpose: a file saved and
// committed while the listing runs is in the references loaded after it.
func Cleanup(ctx context.Context, db *gorm.DB, storage utils.Storage, opts Options) (Report, error) {
	var rep Report
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	var objects []utils.StoredObject
	if err := storage.List(ctx, func(o utils.StoredObject) error {
		objects = append(objects, o)
		return nil
	}); err != nil {
		return rep, fmt.Errorf("list storage: %w", err)
	}

	var urls []string
	if err := db.WithContext(ctx).Raw(referenceQuery).Scan(&urls).Error; err != nil {
		return rep, fmt.Errorf("load file references: %w", err)
	}
	referenced := make(map[string]bool, len(urls))
	for _, u := range urls {
		if key, ok := utils.UploadKeyFromURL(u); ok {
			referenced[key] = true
		}
	}

	rep.Scanned = len(objects)
	for _, o := range objects {
		switch {
		case referenced[o.Key]:
			rep.Referenced++
		case !uploadKeyPattern.MatchString(o.Key):
			rep.Foreign++
		case opts.Now.Sub(o.LastModified) < opts.MinAge:
			rep.TooNew++
		default:
			rep.Orphans = append(rep.Orphans, o.Key)
			rep.OrphanBytes += o.Size
		}
	}
	sort.Strings(rep.Orphans)
	if !opts.Apply {
		return rep, nil
	}
	for _, key := range rep.Orphans {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if err := storage.Delete(key); err != nil {
			rep.Failed++
			continue
		}
		rep.Deleted++
	}
	return rep, nil
}
