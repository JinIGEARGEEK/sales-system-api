package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// UploadDir is exported so LocalStorage's caller (routes.go, tests) can find
// the same directory Save writes to.
const UploadDir = "./uploads"

// MaxUploadSize is the per-file cap on every upload (attachments, job
// evidence, quote PDFs, signed contracts): 20 MB since 2026-12-05 (was 10).
const MaxUploadSize = 20 * 1024 * 1024

// MaxFilesPerUpload is how many files one multipart request may carry
// (repeated `file` parts) on the endpoints that take several: attachments
// and job-closure evidence.
const MaxFilesPerUpload = 5

// ErrFileTooLarge is a sentinel so callers can use errors.Is instead of
// matching on err.Error() text, which silently breaks if this message changes.
var ErrFileTooLarge = errors.New("file too large")

// ErrUnsupportedFileType is returned when the upload's extension isn't on
// allowedUploadExts.
var ErrUnsupportedFileType = errors.New("unsupported file type")

// allowedUploadExts restricts uploads (Quote/Contract docs, Attachments) to
// document/image formats a browser won't execute. This matters once the file
// is actually served (see the /uploads route) — an .html or .svg "attachment"
// served from this app's own origin would be a stored-XSS vector against
// anyone who opens the link; none of these extensions render as executable
// content.
var allowedUploadExts = map[string]bool{
	".pdf": true, ".png": true, ".jpg": true, ".jpeg": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".csv": true,
}

// allowedContentTypesByExt maps each allowed extension to the sniffed
// content types (via http.DetectContentType against the file's first bytes)
// it's permitted to actually contain — closing the gap where the extension
// check above trusts the filename alone. Without this, a caller could
// rename a disallowed file (HTML, SVG, ...) to a permitted extension to
// slip past allowedUploadExts; since /uploads (routes.go) serves the file
// back with Content-Disposition: attachment (forcing a download rather than
// inline rendering), the practical risk this closes is narrower than a
// stored-XSS render, but it still stops a caller from stashing arbitrary
// (and mislabeled) content behind a trusted-looking extension.
//
// Deliberately not stricter than this: Go's stdlib sniffer has no OOXML- or
// legacy-CFB-specific signature, so .docx/.xlsx (zip-based) and .doc/.xls
// (binary OLE) all fall back to a generic "could be any binary blob" result
// (application/zip or application/octet-stream) that's allowed through here
// rather than rejected — validating further into those container formats
// would need a dedicated library this codebase doesn't otherwise depend on.
// What this DOES catch: an HTML/SVG/script payload (or a plain-text file)
// renamed to any of these extensions, and an image renamed to a document
// extension or vice versa.
var allowedContentTypesByExt = map[string]map[string]bool{
	".pdf":  {"application/pdf": true},
	".png":  {"image/png": true},
	".jpg":  {"image/jpeg": true},
	".jpeg": {"image/jpeg": true},
	".doc":  {"application/octet-stream": true, "application/x-cfb": true},
	".xls":  {"application/octet-stream": true, "application/x-cfb": true},
	".docx": {"application/zip": true, "application/octet-stream": true},
	".xlsx": {"application/zip": true, "application/octet-stream": true},
	".csv":  {"application/octet-stream": true, "text/plain; charset=utf-8": true},
}

// Storage abstracts where uploaded files (Quote PDFs, signed Contracts,
// Attachments) actually live — see biz_spec/s3-migration-plan.md for why:
// local disk on a stateless container platform is wiped on every redeploy
// and doesn't work past one replica. Handlers and the /uploads route only
// ever talk to this interface, never to os/S3 directly, so the backend is a
// config choice (STORAGE_BACKEND), not a code change.
type Storage interface {
	// Save validates fh (size, extension, sniffed content) and persists it
	// under a new key, returning that key — NOT a URL. Callers store
	// UploadURL(key) as the record's file_url; downloads go through this
	// API (handlers.FileHandler), never to the bucket directly.
	Save(fh *multipart.FileHeader) (key string, size int64, err error)
	// PutKey writes r (size bytes) under key as is — no validation, no new
	// key. For copying objects between storages (internal/uploads backup)
	// and for Save itself (saveUpload); handlers use Save.
	PutKey(key string, r io.Reader, size int64) error
	// Open streams the object identified by key back out, for the /uploads
	// route. Returns an error satisfying errors.Is(err, os.ErrNotExist) (or
	// equivalent) when the key doesn't exist.
	Open(key string) (io.ReadCloser, error)
	// Delete removes the object identified by key. A key that doesn't exist
	// is not an error, so deleting twice (or a file already gone) is fine.
	Delete(key string) error
	// List calls fn for every stored object, for the orphan cleanup
	// (internal/uploads). Stops at, and returns, fn's first error.
	List(ctx context.Context, fn func(StoredObject) error) error
}

// StoredObject is one entry from Storage.List.
type StoredObject struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// UploadURLPrefix is what Save's key is prefixed with in the file_url /
// signed_file_url a record stores, and the route that serves it.
const UploadURLPrefix = "/uploads/"

// UploadURL is the file_url stored for a saved key.
func UploadURL(key string) string { return UploadURLPrefix + key }

// UploadKeyFromURL returns the storage key in a stored file_url, or false
// when the URL isn't one of ours (empty, external, or malformed).
func UploadKeyFromURL(fileURL string) (string, bool) {
	key, ok := strings.CutPrefix(fileURL, UploadURLPrefix)
	if !ok || !validKey(key) {
		return "", false
	}
	return key, true
}

// validKey: Save only ever makes keys of one path segment
// ("<nanos>-<uuid><ext>"), so anything else isn't ours to delete.
func validKey(key string) bool {
	return key != "" && key != "." && key != ".." && !strings.ContainsAny(key, "/\\")
}

func validateUpload(fh *multipart.FileHeader) (ext string, err error) {
	if fh.Size > MaxUploadSize {
		return "", ErrFileTooLarge
	}
	ext = strings.ToLower(filepath.Ext(fh.Filename))
	if !allowedUploadExts[ext] {
		return "", ErrUnsupportedFileType
	}
	if err := validateContentSniff(fh, ext); err != nil {
		return "", err
	}
	return ext, nil
}

// validateContentSniff rejects a file whose actual bytes (sniffed via
// http.DetectContentType, the same algorithm net/http uses to guess a
// response's Content-Type) don't match what ext claims to be — see
// allowedContentTypesByExt's own doc for exactly what this does and doesn't
// catch. The client-supplied fh.Header's Content-Type is never trusted for
// this; it's attacker-controlled the same as the filename/extension.
func validateContentSniff(fh *multipart.FileHeader, ext string) error {
	// validateUpload only ever calls this after confirming ext is a key of
	// allowedUploadExts, which allowedContentTypesByExt mirrors exactly —
	// so allowed is never the nil map from a missing key in practice. If
	// that precondition were ever violated, failing closed (nil map's zero
	// value makes every sniffed type "not allowed" below) is the safe
	// direction to get it wrong in, not silently skipping the check.
	allowed := allowedContentTypesByExt[ext]
	src, err := fh.Open()
	if err != nil {
		return err
	}
	defer src.Close()

	// http.DetectContentType only ever looks at (up to) the first 512
	// bytes — reading less than that (a small file) is fine, and
	// io.ReadFull's ErrUnexpectedEOF/EOF for a short read just means "sniff
	// on however many bytes the file actually has."
	buf := make([]byte, 512)
	n, err := io.ReadFull(src, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	if !allowed[http.DetectContentType(buf[:n])] {
		return ErrUnsupportedFileType
	}
	return nil
}

func newUploadKey(ext string) string {
	return fmt.Sprintf("%d-%s%s", time.Now().UnixNano(), uuid.NewString(), ext)
}

// saveUpload is every backend's Save: validate fh, give it a new key, and
// write it with the backend's PutKey.
func saveUpload(w interface {
	PutKey(key string, r io.Reader, size int64) error
}, fh *multipart.FileHeader) (string, int64, error) {
	ext, err := validateUpload(fh)
	if err != nil {
		return "", 0, err
	}
	src, err := fh.Open()
	if err != nil {
		return "", 0, err
	}
	defer src.Close()
	key := newUploadKey(ext)
	if err := w.PutKey(key, src, fh.Size); err != nil {
		return "", 0, err
	}
	return key, fh.Size, nil
}

// errInvalidKey is returned for a key Save could never have made.
func errInvalidKey(key string) error { return fmt.Errorf("invalid storage key %q", key) }

// UploadContentType is the MIME type stored and served for an allowed
// upload extension.
func UploadContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".pdf":
		return "application/pdf"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".csv":
		return "text/csv"
	}
	return "application/octet-stream"
}

// RespondUploadError maps a Storage.Save error to the right HTTP response,
// so callers don't each re-implement the ErrFileTooLarge/ErrUnsupportedFileType checks.
func RespondUploadError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, ErrFileTooLarge):
		return ErrorResponse(c, fiber.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", fmt.Sprintf("File exceeds %dMB limit", MaxUploadSize>>20))
	case errors.Is(err, ErrUnsupportedFileType):
		return BadRequest(c, "Unsupported file type")
	default:
		return Internal(c, "Failed to save file")
	}
}

// FormFiles returns the request's repeated `file` parts, in the order
// sent. Nil when the request isn't multipart or carries no file. The
// caller checks the count against MaxFilesPerUpload (TooManyFiles).
func FormFiles(c *fiber.Ctx) []*multipart.FileHeader {
	form, err := c.MultipartForm()
	if err != nil {
		return nil
	}
	return form.File["file"]
}

// TooManyFiles is the 422 for more than MaxFilesPerUpload files.
func TooManyFiles(c *fiber.Ctx) error {
	msg := fmt.Sprintf("at most %d files per upload", MaxFilesPerUpload)
	return ValidationError(c, msg, map[string][]string{"file": {msg}})
}
