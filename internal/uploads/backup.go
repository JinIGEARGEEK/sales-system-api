package uploads

import (
	"context"
	"fmt"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

// BackupTarget is where Backup copies to: listable, writable by key,
// deletable (only used with Mirror).
type BackupTarget interface {
	List(ctx context.Context, fn func(utils.StoredObject) error) error
	utils.KeyWriter
	Delete(key string) error
}

// BackupReport is what one backup run did.
type BackupReport struct {
	SourceObjects int
	Copied        int
	CopiedBytes   int64
	UpToDate      int
	Removed       int // Mirror only
	Failed        []string
}

// Backup copies every object in source that target lacks (or holds with a
// different size) into target, so it can run often and only moves what's
// new. Objects already in target are never rewritten.
//
// With mirror false (the default for `./api storage-backup`) nothing is ever
// removed from target, so a file deleted — by mistake or on purpose — stays
// recoverable there. With mirror true, target objects no longer in source
// are removed too, so a deleted file leaves the backup on the next run (what
// a PDPA erasure needs). Run the plain copy often and the mirror on whatever
// schedule your retention policy allows.
func Backup(ctx context.Context, source utils.Storage, target BackupTarget, mirror bool) (BackupReport, error) {
	var rep BackupReport
	have := map[string]int64{}
	if err := target.List(ctx, func(o utils.StoredObject) error {
		have[o.Key] = o.Size
		return nil
	}); err != nil {
		return rep, fmt.Errorf("list backup: %w", err)
	}
	var objects []utils.StoredObject
	if err := source.List(ctx, func(o utils.StoredObject) error {
		objects = append(objects, o)
		return nil
	}); err != nil {
		return rep, fmt.Errorf("list storage: %w", err)
	}
	rep.SourceObjects = len(objects)
	inSource := make(map[string]bool, len(objects))
	for _, o := range objects {
		inSource[o.Key] = true
		if size, ok := have[o.Key]; ok && size == o.Size {
			rep.UpToDate++
			continue
		}
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if err := copyObject(source, target, o); err != nil {
			rep.Failed = append(rep.Failed, o.Key+": "+err.Error())
			continue
		}
		rep.Copied++
		rep.CopiedBytes += o.Size
	}
	if !mirror {
		return rep, nil
	}
	for key := range have {
		if inSource[key] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if err := target.Delete(key); err != nil {
			rep.Failed = append(rep.Failed, key+": remove: "+err.Error())
			continue
		}
		rep.Removed++
	}
	return rep, nil
}

func copyObject(source utils.Storage, target utils.KeyWriter, o utils.StoredObject) error {
	r, err := source.Open(o.Key)
	if err != nil {
		return err
	}
	defer r.Close()
	return target.PutKey(o.Key, r, o.Size)
}
