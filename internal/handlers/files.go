package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// FileHandler serves stored uploads (GET /uploads/:key). A file is served
// only through the record that points to it — an Attachment, an uploaded
// Quote or a signed Contract — and only to someone who may see that record:
// the attachment rule (attachmentParentAccess) for the attachment's parent,
// the quote, or the contract's deal. A key no record points to
// (an orphan, or a guess) is a 404.
type FileHandler struct {
	DB      *gorm.DB
	Storage utils.Storage
}

func NewFileHandler(db *gorm.DB, storage utils.Storage) *FileHandler {
	return &FileHandler{DB: db, Storage: storage}
}

// inlineExts open in the browser (an image preview) instead of
// downloading. Only formats a browser renders as an inert picture: the
// upload sniff check (utils.validateContentSniff) guarantees the bytes are
// really that image.
var inlineExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true}

// fileOwner is the record behind one stored file.
type fileOwner struct {
	name string // download file name
	// access checks the caller may read the record: nil, errForbidden or
	// gorm.ErrRecordNotFound.
	access func() error
}

var errNoFileOwner = errors.New("no record points to this file")

// Download streams a stored upload (GET /uploads/:key — root-level, not
// under /api/v1, so it isn't in the swagger docs; api-system-spec.md
// "Downloads" is its contract). Needs access to the record the file belongs
// to (else 403); a key no record points to is 404. Sent under the record's
// original file name; PNG/JPEG open inline, everything else downloads.
func (h *FileHandler) Download(c *fiber.Ctx) error {
	key := c.Params("key")
	if _, ok := utils.UploadKeyFromURL(utils.UploadURL(key)); !ok {
		return utils.NotFound(c, "File not found")
	}
	owner, err := h.ownerOf(c, utils.UploadURL(key), filepath.Ext(key))
	if err != nil {
		if errors.Is(err, errNoFileOwner) {
			return utils.NotFound(c, "File not found")
		}
		return utils.Internal(c, "Failed to look up the file")
	}
	if err := owner.access(); err != nil {
		switch {
		case errors.Is(err, errForbidden):
			return utils.Forbidden(c, "Not authorized to access this file")
		case errors.Is(err, gorm.ErrRecordNotFound):
			return utils.NotFound(c, "File not found")
		}
		return utils.Internal(c, "Failed to check access to the file")
	}

	f, err := h.Storage.Open(key)
	if err != nil {
		return utils.NotFound(c, "File not found")
	}
	// No `defer f.Close()`: fasthttp reads a body stream only after this
	// handler returns, and closes it itself once sent (it's an io.Closer).
	// Closing it here dropped every download mid-response (502 behind
	// Railway's proxy).
	ext := strings.ToLower(filepath.Ext(key))
	c.Set(fiber.HeaderContentType, utils.UploadContentType(ext))
	disposition := "attachment"
	if inlineExts[ext] {
		disposition = "inline"
	}
	c.Set(fiber.HeaderContentDisposition, contentDisposition(disposition, owner.name))
	// Served from the API's own origin: never let a browser reinterpret the
	// bytes, or run anything in them.
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderContentSecurityPolicy, "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return c.SendStream(f)
}

// ownerOf finds the record whose stored file URL is fileURL. One key
// belongs to one record (every Save makes a new key; no code copies a
// file_url), so the first match is the only one.
func (h *FileHandler) ownerOf(c *fiber.Ctx, fileURL, ext string) (*fileOwner, error) {
	var att models.Attachment
	err := h.DB.Select("id, related_type, related_id, file_name").Where("file_url = ?", fileURL).Take(&att).Error
	if err == nil {
		return &fileOwner{
			name:   downloadName(att.FileName, fmt.Sprintf("attachment-%d", att.ID), ext),
			access: func() error { return attachmentParentAccess(c, h.DB, att.RelatedType, att.RelatedID, false) },
		}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	var quote models.Quote
	err = h.DB.Select("id, deal_id, file_name, number").Where("file_url = ?", fileURL).Take(&quote).Error
	if err == nil {
		fallback := fmt.Sprintf("quote-%d", quote.ID)
		if quote.Number != nil && *quote.Number != "" {
			fallback = *quote.Number
		}
		name := ""
		if quote.FileName != nil {
			name = *quote.FileName
		}
		return &fileOwner{
			name:   downloadName(name, fallback, ext),
			access: func() error { return attachmentParentAccess(c, h.DB, models.AttachmentRelatedQuote, quote.ID, false) },
		}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	var contract models.Contract
	err = h.DB.Select("id, deal_id").Where("signed_file_url = ?", fileURL).Take(&contract).Error
	if err == nil {
		return &fileOwner{
			name: downloadName("", fmt.Sprintf("contract-%d-signed", contract.ID), ext),
			access: func() error {
				return attachmentParentAccess(c, h.DB, models.AttachmentRelatedDeal, contract.DealID, false)
			},
		}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// A Project's job-closure evidence: one of completion_files, or the
	// legacy completion_file_url of a row from before the list. Read with
	// the Project's attachment access rule.
	var project models.Project
	// Contains an element with this url (whatever its name).
	match, _ := json.Marshal([]map[string]string{{"url": fileURL}})
	err = h.DB.Select("id, completion_files, completion_file_url, completion_file_name").
		Where("completion_files @> ?::jsonb OR completion_file_url = ?", string(match), fileURL).
		Take(&project).Error
	if err == nil {
		name, _ := project.EvidenceFileName(fileURL)
		return &fileOwner{
			name: downloadName(name, fmt.Sprintf("project-%d-evidence", project.ID), ext),
			access: func() error {
				return attachmentParentAccess(c, h.DB, models.AttachmentRelatedProject, project.ID, false)
			},
		}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	return nil, errNoFileOwner
}

// downloadName is the file name a download is saved as: the uploaded name,
// cleaned of anything that could break the header or point at a path, else
// fallback; with the stored file's extension if it lacks one.
func downloadName(name, fallback, ext string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f, r == '/', r == '\\', r == '"':
			return -1
		}
		return r
	}, filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = fallback
	}
	if ext != "" && !strings.EqualFold(filepath.Ext(name), ext) {
		name += strings.ToLower(ext)
	}
	return name
}

// contentDisposition builds the header with the file name. A non-ASCII
// name (e.g. Thai) goes in filename* (RFC 5987), with an ASCII stand-in in
// filename for clients that don't read filename*.
func contentDisposition(disposition, name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r > 0x7e {
			return '_'
		}
		return r
	}, name)
	header := mime.FormatMediaType(disposition, map[string]string{"filename": ascii})
	if header == "" {
		header = disposition
	}
	if ascii == name {
		return header
	}
	return header + "; filename*=UTF-8''" + encodeRFC5987(name)
}

// encodeRFC5987 percent-encodes s for a filename* value: everything but
// RFC 5987's attr-char.
func encodeRFC5987(s string) string {
	const attrChar = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!#$&+-.^_`|~"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(attrChar, s[i]) >= 0 {
			b.WriteByte(s[i])
		} else {
			fmt.Fprintf(&b, "%%%02X", s[i])
		}
	}
	return b.String()
}
