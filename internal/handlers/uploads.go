package handlers

import (
	"log"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

// removeUpload deletes the stored file behind fileURL (a record's file_url
// or signed_file_url) once nothing points to it any more: after the record
// is deleted, after its file is replaced, or when the record that would
// have pointed to a just-saved file couldn't be written.
//
// Best-effort: the record change has already happened, so a storage error
// is logged rather than failing the request. A file left behind that way is
// what `./api storage-cleanup` (internal/uploads) sweeps up. A nil or
// non-upload URL (an external link) is ignored.
//
// Safe because every Storage.Save makes a new unique key and no code copies
// a file_url onto another record, so one key belongs to one record.
func removeUpload(storage utils.Storage, fileURL *string) {
	if storage == nil || fileURL == nil {
		return
	}
	key, ok := utils.UploadKeyFromURL(*fileURL)
	if !ok {
		return
	}
	if err := storage.Delete(key); err != nil {
		log.Printf("storage: delete %s: %v", key, err)
	}
}
