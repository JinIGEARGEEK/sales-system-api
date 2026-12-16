package handlers

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

type AttachmentHandler struct {
	DB      *gorm.DB
	Storage utils.Storage
}

func NewAttachmentHandler(db *gorm.DB, storage utils.Storage) *AttachmentHandler {
	return &AttachmentHandler{DB: db, Storage: storage}
}

// errUnknownRelatedType is attachmentParentAccess's "related_type isn't one
// of models.AttachmentRelated*" result, answered with a 422.
var errUnknownRelatedType = errors.New("unknown related_type")

// attachmentParent describes one related_type: whether reading it is
// limited to models.SalesPipelineRoles, and how to load it. load returns
// the owner CanWrite checks on a write, or ok=false when the parent has no
// ownership rule; a missing record is gorm's not-found error.
type attachmentParent struct {
	pipelineOnly bool
	load         func(db *gorm.DB, id uint) (owner *uint, ok bool, err error)
}

// assignedOwner loads a T row's assigned_to.
func assignedOwner[T any](db *gorm.DB, id uint) (*uint, bool, error) {
	var row struct{ AssignedTo *uint }
	err := db.Model(new(T)).Select("assigned_to").Where("id = ?", id).Take(&row).Error
	return row.AssignedTo, true, err
}

// quoteOwner is a Quote's Deal's assigned_to, in one joined query.
func quoteOwner(db *gorm.DB, id uint) (*uint, bool, error) {
	var row struct{ AssignedTo *uint }
	err := db.Model(&models.Quote{}).Select("deals.assigned_to").
		Joins("JOIN deals ON deals.id = quotes.deal_id AND deals.deleted_at IS NULL").
		Where("quotes.id = ?", id).Take(&row).Error
	return row.AssignedTo, true, err
}

// unowned only checks a T row exists.
func unowned[T any](db *gorm.DB, id uint) (*uint, bool, error) {
	return nil, false, db.Select("id").First(new(T), id).Error
}

// attachmentParents mirrors each parent's own routes: Deals/Quotes/Prospects
// are readable by SalesPipelineRoles only, Leads/Companies/Projects by any
// authenticated role; writes add the parent's CanWrite ownership rule where
// it has one (a Quote's is its Deal's, as in dealForSubResource).
var attachmentParents = map[models.AttachmentRelatedType]attachmentParent{
	models.AttachmentRelatedDeal:     {pipelineOnly: true, load: assignedOwner[models.Deal]},
	models.AttachmentRelatedQuote:    {pipelineOnly: true, load: quoteOwner},
	models.AttachmentRelatedProspect: {pipelineOnly: true, load: assignedOwner[models.Prospect]},
	models.AttachmentRelatedLead:     {load: assignedOwner[models.Lead]},
	models.AttachmentRelatedCompany:  {load: unowned[models.Company]},
	models.AttachmentRelatedProject:  {load: unowned[models.Project]},
	// A Team Board card: any role reads and (like editing the card) writes.
	models.AttachmentRelatedTeamCard: {load: unowned[models.TeamBoardCard]},
}

// attachmentParentAccess checks the record an attachment hangs off exists
// and that the caller may read it (write=false) or attach to it (write=true)
// — see attachmentParents. Returns errUnknownRelatedType, errForbidden, or
// the gorm not-found error for respondAttachmentParentErr.
func attachmentParentAccess(c *fiber.Ctx, db *gorm.DB, relatedType models.AttachmentRelatedType, relatedID uint, write bool) error {
	parent, known := attachmentParents[relatedType]
	if !known {
		return errUnknownRelatedType
	}
	if parent.pipelineOnly && !slices.Contains(models.SalesPipelineRoles, middleware.CurrentRole(c)) {
		return errForbidden
	}
	owner, owned, err := parent.load(db, relatedID)
	if err != nil {
		return err
	}
	if write && owned && !CanWrite(c, owner) {
		return errForbidden
	}
	return nil
}

// respondAttachmentParentErr maps attachmentParentAccess's error to a
// response: 422 unknown related_type, 403 forbidden, 404 otherwise.
func respondAttachmentParentErr(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, errUnknownRelatedType):
		return utils.ValidationError(c, "related_type is not a supported record type", map[string][]string{
			"related_type": {"must be one of lead, deal, company, project, quote, prospect, team_card"},
		})
	case errors.Is(err, errForbidden):
		return utils.Forbidden(c, "Not authorized to access this record's attachments")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return utils.NotFound(c, "Related record not found")
	}
	return utils.Internal(c, "Failed to load related record")
}

// isHTTPURL reports whether raw is an absolute http:// or https:// URL —
// external_url is rendered as a link, so anything else (javascript:, data:,
// file:) is rejected rather than handed to the frontend.
func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// List godoc
// @Summary List attachments for a record
// @Description Returns one record's attachments. related_type and related_id are both required, and the caller must be able to read that record (deal/quote/prospect: Admin/Sales Rep/Sales Manager/Marketing; lead/company/project/team_card: any authenticated role). Optional category filter.
// @Tags attachments
// @Security BearerAuth
// @Produce json
// @Param related_type query string true "lead, deal, company, project, quote, prospect, or team_card"
// @Param related_id query int true "Related record ID"
// @Param category query string false "Filter by category"
// @Success 200 {object} map[string]interface{} "Paginated attachment list (data, page, per_page, total)"
// @Failure 403 {object} map[string]interface{} "Caller's role cannot read this record type"
// @Failure 404 {object} map[string]interface{} "Related record not found"
// @Failure 422 {object} map[string]interface{} "related_type/related_id missing or invalid"
// @Router /attachments [get]
func (h *AttachmentHandler) List(c *fiber.Ctx) error {
	relatedType := models.AttachmentRelatedType(c.Query("related_type"))
	relatedID, parseErr := strconv.ParseUint(c.Query("related_id"), 10, 64)
	if relatedType == "" || parseErr != nil || relatedID == 0 {
		return utils.ValidationError(c, "related_type and related_id are required", map[string][]string{
			"related_type": {"required"},
			"related_id":   {"required"},
		})
	}
	if err := attachmentParentAccess(c, h.DB, relatedType, uint(relatedID), false); err != nil {
		return respondAttachmentParentErr(c, err)
	}

	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.Attachment{}).
		Where("related_type = ? AND related_id = ?", relatedType, relatedID)
	if v := c.Query("category"); v != "" {
		query = query.Where("category = ?", v)
	}

	var total int64
	query.Count(&total)

	var attachments []models.Attachment
	query = utils.ApplySort(query, c.Query("sort"), map[string]bool{"created_at": true}, "-created_at")
	if err := query.Limit(perPage).Offset(offset).Find(&attachments).Error; err != nil {
		return utils.Internal(c, "Failed to list attachments")
	}
	return utils.List(c, attachments, page, perPage, total)
}

// maxAttachmentCaptionLen bounds Attachment.caption.
const maxAttachmentCaptionLen = 255

// Create godoc
// @Summary Create an attachment (Admin/Sales Rep/Sales Manager/Marketing)
// @Description Two shapes: multipart upload of 1–5 files as repeated `file` parts, each up to 20MB (related_type, related_id, category and optional caption form fields apply to all; one file returns the attachment object, several return an array in upload order, all or none are saved), or a JSON body with `external_url` (http:// or https:// only) for a linked doc. Exactly one is accepted. The related record must exist and the caller must be allowed to edit it (a Sales Rep/Marketing user only on deals, quotes, leads, and prospects assigned to them or unassigned).
// @Tags attachments
// @Security BearerAuth
// @Accept json
// @Accept multipart/form-data
// @Produce json
// @Success 201 {object} models.Attachment
// @Failure 400 {object} map[string]interface{} "Invalid body, or unsupported file type"
// @Failure 403 {object} map[string]interface{} "Not authorized to attach to this record"
// @Failure 404 {object} map[string]interface{} "Related record not found"
// @Failure 413 {object} map[string]interface{} "A file exceeds 20MB"
// @Failure 422 {object} map[string]interface{} "Missing fields, unknown related_type, more than 5 files, or external_url not http(s)"
// @Router /attachments [post]
func (h *AttachmentHandler) Create(c *fiber.Ctx) error {
	actorID := middleware.CurrentUserID(c)

	// Operation attaches only to Projects (evidence, handover documents) and
	// Team Board cards.
	if middleware.CurrentRole(c) == models.RoleOperation {
		var target struct {
			RelatedType models.AttachmentRelatedType `json:"related_type" form:"related_type"`
		}
		_ = c.BodyParser(&target)
		if target.RelatedType != models.AttachmentRelatedProject && target.RelatedType != models.AttachmentRelatedTeamCard {
			return utils.Forbidden(c, "Operation may only attach files to a Project or a Team Board card")
		}
	}

	if files := utils.FormFiles(c); len(files) > 0 {
		relatedType := models.AttachmentRelatedType(c.FormValue("related_type"))
		category := models.AttachmentCategory(c.FormValue("category"))
		relatedID, parseErr := strconv.ParseUint(c.FormValue("related_id"), 10, 64)
		if relatedType == "" || category == "" || parseErr != nil {
			return utils.ValidationError(c, "related_type, related_id, and category are required", map[string][]string{
				"related_type": {"required"},
				"related_id":   {"required"},
				"category":     {"required"},
			})
		}
		if len(files) > utils.MaxFilesPerUpload {
			return utils.TooManyFiles(c)
		}
		caption := c.FormValue("caption")
		captionValue, err := optionalText(c, "caption", &caption, maxAttachmentCaptionLen)
		if err != nil {
			return nil
		}
		// Before saving, so a rejected request leaves no orphan file.
		if err := attachmentParentAccess(c, h.DB, relatedType, uint(relatedID), true); err != nil {
			return respondAttachmentParentErr(c, err)
		}

		saved, err := saveUploads(h.Storage, files)
		if err != nil {
			return utils.RespondUploadError(c, err)
		}
		attachments := make([]models.Attachment, len(saved))
		for i := range saved {
			f := &saved[i]
			attachments[i] = models.Attachment{
				RelatedType: relatedType, RelatedID: uint(relatedID), Category: category,
				FileName: f.Name, FileURL: &f.URL, FileSize: &f.Size, MimeType: &f.Mime,
				Caption: captionValue, UploadedByID: actorID,
			}
		}
		if err := h.DB.Create(&attachments).Error; err != nil {
			removeUploads(h.Storage, saved) // no record will point to them
			return utils.Internal(c, "Failed to create attachment")
		}
		// One file keeps the original single-object response; several
		// return the list, in the order the files were sent.
		if len(attachments) == 1 {
			return utils.Created(c, attachments[0])
		}
		return utils.Created(c, attachments)
	}

	var form struct {
		RelatedType models.AttachmentRelatedType `json:"related_type"`
		RelatedID   uint                         `json:"related_id"`
		Category    models.AttachmentCategory    `json:"category"`
		FileName    string                       `json:"file_name"`
		ExternalURL string                       `json:"external_url"`
		Caption     *string                      `json:"caption"`
	}
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.RelatedType == "" || form.RelatedID == 0 || form.Category == "" || form.FileName == "" || form.ExternalURL == "" {
		return utils.ValidationError(c, "related_type, related_id, category, file_name, and external_url are required", map[string][]string{
			"related_type": {"required"},
			"related_id":   {"required"},
			"category":     {"required"},
			"file_name":    {"required"},
			"external_url": {"required"},
		})
	}
	if !isHTTPURL(form.ExternalURL) {
		return utils.ValidationError(c, "external_url must be an http:// or https:// URL", map[string][]string{
			"external_url": {"must be an http:// or https:// URL"},
		})
	}
	caption, err := optionalText(c, "caption", form.Caption, maxAttachmentCaptionLen)
	if err != nil {
		return nil
	}
	if err := attachmentParentAccess(c, h.DB, form.RelatedType, form.RelatedID, true); err != nil {
		return respondAttachmentParentErr(c, err)
	}

	attachment := models.Attachment{
		RelatedType: form.RelatedType, RelatedID: form.RelatedID, Category: form.Category,
		FileName: form.FileName, ExternalURL: &form.ExternalURL, Caption: caption, UploadedByID: actorID,
	}
	if err := h.DB.Create(&attachment).Error; err != nil {
		return utils.Internal(c, "Failed to create attachment")
	}
	return utils.Created(c, attachment)
}

// Delete — DELETE /attachments/:id (hard delete of the metadata row only —
// the file itself is left in object storage, no orphan-cleanup job in v1).
func (h *AttachmentHandler) Delete(c *fiber.Ctx) error {
	var attachment models.Attachment
	if err := utils.FindByID(c, h.DB, &attachment, "Attachment not found"); err != nil {
		return nil
	}
	if !CanWrite(c, &attachment.UploadedByID) {
		return utils.Forbidden(c, "Not authorized to delete this attachment")
	}
	if err := h.DB.Delete(&attachment).Error; err != nil {
		return utils.Internal(c, "Failed to delete attachment")
	}
	// Attachments are hard-deleted (no trash to restore from), so the
	// uploaded file goes too. A linked external_url is left alone.
	removeUpload(h.Storage, attachment.FileURL)
	return utils.NoContent(c)
}
