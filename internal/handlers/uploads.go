package handlers

import (
	"log"
	"mime/multipart"

	"github.com/igeargeek/sales-system-api/internal/models"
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

// savedUpload is one file saveUploads stored: its file_url and what the
// client sent about it.
type savedUpload struct {
	URL  string
	Name string
	Size int64
	Mime string
}

// saveUploads stores every file, all or nothing: if one fails, the ones
// already saved are removed and the error (for utils.RespondUploadError)
// is returned.
func saveUploads(storage utils.Storage, files []*multipart.FileHeader) ([]savedUpload, error) {
	out := make([]savedUpload, 0, len(files))
	for _, fh := range files {
		key, size, err := storage.Save(fh)
		if err != nil {
			removeUploads(storage, out)
			return nil, err
		}
		out = append(out, savedUpload{URL: utils.UploadURL(key), Name: fh.Filename, Size: size, Mime: fh.Header.Get("Content-Type")})
	}
	return out, nil
}

// removeUploads removes files saveUploads stored, when the records that
// would point to them couldn't be written.
func removeUploads(storage utils.Storage, saved []savedUpload) {
	for i := range saved {
		removeUpload(storage, &saved[i].URL)
	}
}

// completionFiles is saved as a Project's evidence list.
func completionFiles(saved []savedUpload) models.CompletionFiles {
	files := make(models.CompletionFiles, len(saved))
	for i, f := range saved {
		files[i] = models.CompletionFile{URL: f.URL, Name: f.Name}
	}
	return files
}
