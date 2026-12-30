package handlers

import (
	"log"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

type ActivityHandler struct {
	DB *gorm.DB
}

func NewActivityHandler(db *gorm.DB) *ActivityHandler {
	return &ActivityHandler{DB: db}
}

// List: GET /activities. Filters:
//   - related_type+related_id together (a record's own timeline), or
//     related_type alone (every activity on that kind of record);
//   - type;
//   - search: subject/notes, or the linked record's display name.
//
// include_stage_changes=true additionally interleaves Deal stage-change
// history into the same paged, filtered, sorted list; see listFeed
// (activity_feed.go). Without the flag the response is the plain Activity
// list.
func (h *ActivityHandler) List(c *fiber.Ctx) error {
	relatedType := c.Query("related_type")
	relatedID := c.Query("related_id")
	if relatedID != "" && relatedType == "" {
		return utils.BadRequest(c, "related_id requires related_type")
	}

	page, perPage, offset := utils.Pagination(c)
	if c.QueryBool("include_stage_changes") && canSeeStageHistory(middleware.CurrentRole(c)) {
		return h.listFeed(c, relatedType, relatedID, page, perPage, offset)
	}

	query := applyActivityFilters(h.DB.Model(&models.Activity{}), c, relatedType, relatedID)
	var ok bool
	if query, ok = applyUpdatedSince(c, query, "activities"); !ok {
		return nil
	}

	var total int64
	query.Count(&total)

	var activities []models.Activity
	query = utils.ApplySort(query, c.Query("sort"), map[string]bool{"created_at": true}, "-created_at")
	if err := query.Limit(perPage).Offset(offset).Find(&activities).Error; err != nil {
		return utils.Internal(c, "Failed to list activities")
	}

	h.populateCreatedBy(activities)
	return utils.List(c, activities, page, perPage, total)
}

func (h *ActivityHandler) populateCreatedBy(activities []models.Activity) {
	ids := make([]uint, len(activities))
	for i, a := range activities {
		ids[i] = a.CreatedByID
	}
	names := userNamesByID(h.DB, ids)
	for i := range activities {
		activities[i].CreatedBy = names[activities[i].CreatedByID]
	}
}

// userNamesByID returns "First Last" for each distinct user id in ids, in one
// query. Unknown ids are simply absent from the map.
func userNamesByID(db *gorm.DB, ids []uint) map[uint]string {
	seen := make(map[uint]bool, len(ids))
	idList := make([]uint, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			idList = append(idList, id)
		}
	}
	names := make(map[uint]string, len(idList))
	if len(idList) == 0 {
		return names
	}
	var users []models.User
	db.Where("id IN ?", idList).Find(&users)
	for _, u := range users {
		names[u.ID] = u.FirstName + " " + u.LastName
	}
	return names
}

type activityForm struct {
	Type        models.ActivityType        `json:"type"`
	Subject     string                     `json:"subject"`
	Notes       string                     `json:"notes"`
	RelatedType models.ActivityRelatedType `json:"related_type"`
	RelatedID   uint                       `json:"related_id"`
	// CreatedAt lets a caller backdate a manually-logged Activity (e.g.
	// "mark as contacted on <past date>" from the Company page). Left nil,
	// GORM's default CreatedAt convention stamps the current time as usual.
	CreatedAt *time.Time `json:"created_at"`
	// MentionedUserIDs: teammates the note @mentions (FR-CRM-034); see
	// mentions.go for the format and which ids count.
	MentionedUserIDs []uint `json:"mentioned_user_ids"`
}

// createdActivity is Create's response: the activity, plus lead_status, the
// Lead's new status when logging a first contact moved it
// (lead_first_contact.go).
type createdActivity struct {
	models.Activity
	LeadStatus models.LeadStatus `json:"lead_status,omitempty"`
}

// Create: POST /activities. Sets CreatedByID from the caller: FR-CRM-031.
// mentioned_user_ids @mention teammates in the notes, each notified in-app
// (FR-CRM-034, mentions.go). A call, email, meeting or LINE chat on a Lead
// still in its first status moves it to the next one, and an activity closes
// the alert Tasks it answers (internal/alerts).
func (h *ActivityHandler) Create(c *fiber.Ctx) error {
	var form activityForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.RelatedType == "" || form.RelatedID == 0 {
		return utils.ValidationError(c, "related_type and related_id are required", map[string][]string{
			"related_type": {"required"},
			"related_id":   {"required"},
		})
	}
	if form.CreatedAt != nil && form.CreatedAt.After(time.Now()) {
		return utils.ValidationError(c, "created_at cannot be in the future", map[string][]string{
			"created_at": {"invalid"},
		})
	}

	// Notes are rich text: sanitized HTML (or legacy plain text). A body with
	// no text stores as "" (notes is optional on create).
	notes, problem := utils.CleanRichText(form.Notes, 0)
	if problem == utils.RichTextTooLong {
		return utils.ValidationError(c, "notes is too long", map[string][]string{"notes": {"too_long"}})
	}
	form.Notes = notes

	actorID := middleware.CurrentUserID(c)
	activity := models.Activity{
		Type: form.Type, Subject: form.Subject, Notes: form.Notes,
		RelatedType: form.RelatedType, RelatedID: form.RelatedID, CreatedByID: actorID,
	}
	if form.CreatedAt != nil {
		activity.CreatedAt = *form.CreatedAt
	}
	mentioned, err := resolveMentions(h.DB, form.Notes, form.MentionedUserIDs, actorID)
	if err != nil {
		return utils.Internal(c, "Failed to create activity")
	}
	for _, u := range mentioned {
		activity.MentionedUserIDs = append(activity.MentionedUserIDs, int64(u.ID))
	}
	// The activity and its mention notifications land together: a mentioned
	// teammate is never told about a note that failed to save.
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&activity).Error; err != nil {
			return err
		}
		return notifyMentions(tx, activity, mentioned, actorID)
	}); err != nil {
		return utils.Internal(c, "Failed to create activity")
	}
	leadStatus := moveContactedLead(c, h.DB, activity)
	if leadStatus == "" { // a move rescores the Lead itself
		rescoreLeadFor(h.DB, activity)
	}
	alerts.ResolveFor(h.DB, activity.RelatedType, activity.RelatedID)

	var user models.User
	if err := h.DB.First(&user, actorID).Error; err == nil {
		activity.CreatedBy = user.FirstName + " " + user.LastName
	}
	return utils.Created(c, createdActivity{Activity: activity, LeadStatus: leadStatus})
}

type activityUpdateForm struct {
	// Type: omitted/"" keeps the current type.
	Type             models.ActivityType `json:"type"`
	Subject          string              `json:"subject"`
	Notes            string              `json:"notes"`
	MentionedUserIDs []uint              `json:"mentioned_user_ids"`
}

// Update: PUT /activities/:id. Only the author may edit (not a manager:
// it's their note, in their name), and only what they wrote: type,
// subject, notes and @mentions; the record it's on and its date stay.
// Mentions are re-resolved against the new notes (mentions.go); only a
// teammate the note didn't already mention is notified. Stamps edited_at.
func (h *ActivityHandler) Update(c *fiber.Ctx) error {
	var activity models.Activity
	if err := utils.FindByID(c, h.DB, &activity, "Activity not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	if activity.CreatedByID != actorID {
		return utils.Forbidden(c, "Only the author can edit this activity")
	}
	var form activityUpdateForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	notes, problem := utils.CleanRichText(form.Notes, 0)
	if problem == utils.RichTextTooLong {
		return utils.ValidationError(c, "notes is too long", map[string][]string{"notes": {"too_long"}})
	}
	form.Notes = notes
	if strings.TrimSpace(form.Subject) == "" && form.Notes == "" {
		return utils.ValidationError(c, "notes is required", map[string][]string{"notes": {"required"}})
	}

	mentioned, err := resolveMentions(h.DB, form.Notes, form.MentionedUserIDs, actorID)
	if err != nil {
		return utils.Internal(c, "Failed to update activity")
	}
	already := make(map[int64]bool, len(activity.MentionedUserIDs))
	for _, id := range activity.MentionedUserIDs {
		already[id] = true
	}
	var newlyMentioned []models.User
	ids := pq.Int64Array{}
	for _, u := range mentioned {
		ids = append(ids, int64(u.ID))
		if !already[int64(u.ID)] {
			newlyMentioned = append(newlyMentioned, u)
		}
	}

	if form.Type != "" {
		activity.Type = form.Type
	}
	activity.Subject = form.Subject
	activity.Notes = form.Notes
	activity.MentionedUserIDs = ids
	now := time.Now()
	activity.EditedAt = &now
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&activity).Select("type", "subject", "notes", "mentioned_user_ids", "edited_at", "updated_at").Updates(&activity).Error; err != nil {
			return err
		}
		return notifyMentions(tx, activity, newlyMentioned, actorID)
	}); err != nil {
		return utils.Internal(c, "Failed to update activity")
	}
	rescoreLeadFor(h.DB, activity)

	out := []models.Activity{activity}
	h.populateCreatedBy(out)
	return utils.OK(c, out[0])
}

// Delete: DELETE /activities/:id (hard delete).
func (h *ActivityHandler) Delete(c *fiber.Ctx) error {
	var activity models.Activity
	if err := utils.FindByID(c, h.DB, &activity, "Activity not found"); err != nil {
		return nil
	}
	if !CanWrite(c, &activity.CreatedByID) {
		return utils.Forbidden(c, "Not authorized to delete this activity")
	}
	if err := h.DB.Delete(&activity).Error; err != nil {
		return utils.Internal(c, "Failed to delete activity")
	}
	rescoreLeadFor(h.DB, activity)
	return utils.NoContent(c)
}

// rescoreLeadFor recomputes a Lead's score after an activity on it was
// logged or deleted (Behavior counts and Recency both read activities).
// The activity write already succeeded, so a scoring failure is logged
// rather than failing the request; the daily refresh catches it up.
func rescoreLeadFor(db *gorm.DB, activity models.Activity) {
	if activity.RelatedType != models.RelatedTypeLead {
		return
	}
	if err := scoring.RefreshIDs(db, []uint{activity.RelatedID}, time.Now()); err != nil {
		log.Printf("activities: rescore lead %d: %v", activity.RelatedID, err)
	}
}
