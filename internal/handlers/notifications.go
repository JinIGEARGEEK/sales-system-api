package handlers

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// NotificationHandler serves the caller's own in-app notifications: the
// top-bar bell (api-system-spec.md §7.8): due/overdue Task reminders and
// Activity @mentions. Every route acts only on the caller's rows, so any
// authenticated role may use it; another user's notification is a 404.
type NotificationHandler struct {
	DB *gorm.DB
}

func NewNotificationHandler(db *gorm.DB) *NotificationHandler {
	return &NotificationHandler{DB: db}
}

// relatedTypeTeamCard is the related_type of a Team Board notification: the
// bell opens the card (related_id) on the Team Board.
const relatedTypeTeamCard models.ActivityRelatedType = "team_card"

// relatedTypeContentCard is the same for a marketing content card.
const relatedTypeContentCard models.ActivityRelatedType = "content_card"

// notificationRow is one GET /notifications row: the stored notification
// plus the CRM record to open, resolved from its Task/Activity now.
type notificationRow struct {
	models.Notification
	// RelatedType/RelatedID/RelatedName: the Deal/Contact/Company/
	// Prospect/Lead the source Task or Activity belongs to.
	RelatedType models.ActivityRelatedType `json:"related_type"`
	RelatedID   uint                       `json:"related_id"`
	RelatedName string                     `json:"related_name"`
	// ActorName: the mentioning user's "First Last"; "" for task reminders.
	ActorName string `json:"actor_name"`
	// TaskStatus/DueDate: the Task's current state, for task_* rows.
	TaskStatus models.TaskStatus `json:"task_status,omitempty"`
	DueDate    *time.Time        `json:"due_date,omitempty"`
}

// liveNotifications scopes to the caller's notifications whose source Task/
// Activity still exists: a deleted Task or Activity takes its alerts with
// it (both are hard-deleted), without a cascade to keep in step.
func (h *NotificationHandler) liveNotifications(c *fiber.Ctx) *gorm.DB {
	return h.DB.Model(&models.Notification{}).
		Where("notifications.user_id = ?", middleware.CurrentUserID(c)).
		Where("(notifications.task_id IS NULL OR EXISTS (SELECT 1 FROM tasks t WHERE t.id = notifications.task_id))").
		Where("(notifications.activity_id IS NULL OR EXISTS (SELECT 1 FROM activities a WHERE a.id = notifications.activity_id))").
		Where("(notifications.team_card_id IS NULL OR EXISTS (SELECT 1 FROM team_board_cards b WHERE b.id = notifications.team_card_id AND b.deleted_at IS NULL))").
		Where("(notifications.content_card_id IS NULL OR EXISTS (SELECT 1 FROM content_cards cc WHERE cc.id = notifications.content_card_id AND cc.deleted_at IS NULL))").
		Where("(notifications.lead_id IS NULL OR EXISTS (SELECT 1 FROM leads l WHERE l.id = notifications.lead_id AND l.deleted_at IS NULL))")
}

// List: GET /notifications. The caller's notifications, newest first,
// paginated (§1.4). `unread=true` narrows to unread ones.
//
// @Summary List my in-app notifications
// @Description The caller's own notifications (task_due, task_overdue, mention, team_card_assigned, team_card_mention, content_card_assigned, content_request_posted, content_request_dropped, content_idea_received, content_card_ready, content_card_overdue, content_post_due, content_results_due, lead_assigned, lead_uncontacted, weekly_digest), newest first, each with the CRM record to open (related_type/related_id/related_name). weekly_digest is about no record: its data has the week and its figures. Any authenticated role.
// @Tags notifications
// @Security BearerAuth
// @Produce json
// @Param unread query bool false "Only unread notifications"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Rows per page (default 20, max 200)"
// @Success 200 {object} map[string]interface{} "Paginated notification list (data, page, per_page, total)"
// @Router /notifications [get]
func (h *NotificationHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.liveNotifications(c)
	if c.QueryBool("unread") {
		query = query.Where("notifications.read_at IS NULL")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list notifications")
	}
	var notifications []models.Notification
	if err := query.Order("notifications.created_at DESC, notifications.id DESC").Limit(perPage).Offset(offset).Find(&notifications).Error; err != nil {
		return utils.Internal(c, "Failed to list notifications")
	}
	return utils.List(c, h.resolveRows(notifications), page, perPage, total)
}

// UnreadCount: GET /notifications/unread-count → { data: { count } }. The
// bell's badge; cheap enough to poll.
//
// @Summary Count my unread notifications
// @Tags notifications
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "data.count"
// @Router /notifications/unread-count [get]
func (h *NotificationHandler) UnreadCount(c *fiber.Ctx) error {
	var count int64
	if err := h.liveNotifications(c).Where("notifications.read_at IS NULL").Count(&count).Error; err != nil {
		return utils.Internal(c, "Failed to count notifications")
	}
	return utils.OK(c, fiber.Map{"count": count})
}

// MarkRead: PATCH /notifications/:id/read. Idempotent: an already-read
// notification keeps its first read_at.
//
// @Summary Mark one of my notifications read
// @Tags notifications
// @Security BearerAuth
// @Produce json
// @Param id path int true "Notification ID"
// @Success 200 {object} notificationRow
// @Failure 404 {object} map[string]interface{} "Not found, or another user's notification"
// @Router /notifications/{id}/read [patch]
func (h *NotificationHandler) MarkRead(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return utils.NotFound(c, "Notification not found")
	}
	var notification models.Notification
	if err := h.DB.Where("id = ? AND user_id = ?", id, middleware.CurrentUserID(c)).First(&notification).Error; err != nil {
		return utils.NotFound(c, "Notification not found")
	}
	if notification.ReadAt == nil {
		now := time.Now()
		if err := h.DB.Model(&notification).Update("read_at", now).Error; err != nil {
			return utils.Internal(c, "Failed to update notification")
		}
		notification.ReadAt = &now
	}
	return utils.OK(c, h.resolveRows([]models.Notification{notification})[0])
}

// MarkAllRead: PATCH /notifications/read-all → { data: { updated } }.
//
// @Summary Mark all my notifications read
// @Tags notifications
// @Security BearerAuth
// @Produce json
// @Success 200 {object} map[string]interface{} "data.updated"
// @Router /notifications/read-all [patch]
func (h *NotificationHandler) MarkAllRead(c *fiber.Ctx) error {
	res := h.DB.Model(&models.Notification{}).
		Where("user_id = ? AND read_at IS NULL", middleware.CurrentUserID(c)).
		Update("read_at", time.Now())
	if res.Error != nil {
		return utils.Internal(c, "Failed to update notifications")
	}
	return utils.OK(c, fiber.Map{"updated": res.RowsAffected})
}

// resolveRows batch-loads each notification's Task/Activity, the record
// those point at, and the mentioning user: a fixed handful of queries per
// page, not per row.
func (h *NotificationHandler) resolveRows(notifications []models.Notification) []notificationRow {
	var taskIDs, activityIDs, actorIDs, cardIDs, contentIDs []uint
	for _, n := range notifications {
		if n.TaskID != nil {
			taskIDs = append(taskIDs, *n.TaskID)
		}
		if n.ActivityID != nil {
			activityIDs = append(activityIDs, *n.ActivityID)
		}
		if n.ActorID != nil {
			actorIDs = append(actorIDs, *n.ActorID)
		}
		if n.TeamCardID != nil {
			cardIDs = append(cardIDs, *n.TeamCardID)
		}
		if n.ContentCardID != nil {
			contentIDs = append(contentIDs, *n.ContentCardID)
		}
	}
	contentTitles := map[uint]string{}
	if len(contentIDs) > 0 {
		var rows []models.ContentCard
		h.DB.Select("id", "title").Where("id IN ?", contentIDs).Find(&rows)
		for _, b := range rows {
			contentTitles[b.ID] = b.Title
		}
	}
	cardTitles := map[uint]string{}
	if len(cardIDs) > 0 {
		var rows []models.TeamBoardCard
		h.DB.Select("id", "title").Where("id IN ?", cardIDs).Find(&rows)
		for _, b := range rows {
			cardTitles[b.ID] = b.Title
		}
	}
	tasks := map[uint]models.Task{}
	if len(taskIDs) > 0 {
		var rows []models.Task
		h.DB.Where("id IN ?", taskIDs).Find(&rows)
		for _, t := range rows {
			tasks[t.ID] = t
		}
	}
	activities := map[uint]models.Activity{}
	if len(activityIDs) > 0 {
		var rows []models.Activity
		h.DB.Where("id IN ?", activityIDs).Find(&rows)
		for _, a := range rows {
			activities[a.ID] = a
		}
	}

	out := make([]notificationRow, len(notifications))
	refs := map[models.ActivityRelatedType][]uint{}
	for i, n := range notifications {
		row := notificationRow{Notification: n}
		if n.TaskID != nil {
			if t, ok := tasks[*n.TaskID]; ok {
				row.RelatedType, row.RelatedID = t.RelatedType, t.RelatedID
				row.TaskStatus = t.Status
				due := t.DueDate
				row.DueDate = &due
			}
		}
		if n.ActivityID != nil {
			if a, ok := activities[*n.ActivityID]; ok {
				row.RelatedType, row.RelatedID = a.RelatedType, a.RelatedID
			}
		}
		if n.TeamCardID != nil {
			row.RelatedType, row.RelatedID = relatedTypeTeamCard, *n.TeamCardID
			row.RelatedName = cardTitles[*n.TeamCardID]
		}
		if n.ContentCardID != nil {
			row.RelatedType, row.RelatedID = relatedTypeContentCard, *n.ContentCardID
			row.RelatedName = contentTitles[*n.ContentCardID]
		}
		if n.LeadID != nil {
			row.RelatedType, row.RelatedID = models.RelatedTypeLead, *n.LeadID
		}
		if row.RelatedID != 0 && n.TeamCardID == nil && n.ContentCardID == nil {
			refs[row.RelatedType] = append(refs[row.RelatedType], row.RelatedID)
		}
		out[i] = row
	}

	names := relatedRecordNames(h.DB, refs)
	actors := userNamesByID(h.DB, actorIDs)
	for i := range out {
		if notifications[i].TeamCardID == nil && notifications[i].ContentCardID == nil {
			out[i].RelatedName = names[relatedRef{out[i].RelatedType, out[i].RelatedID}]
		}
		if out[i].ActorID != nil {
			out[i].ActorName = actors[*out[i].ActorID]
		}
	}
	return out
}

// relatedRef is a polymorphic (related_type, related_id) pair.
type relatedRef struct {
	relatedType models.ActivityRelatedType
	relatedID   uint
}

// relatedRecordNames resolves (related_type, related_id) pairs to the label
// the frontend shows for them: Deal title, Contact/Company/Prospect/Lead
// name (relatedRecordNameMatch's mapping): one query per type present.
// Soft-deleted records keep their name; an unknown pair is absent.
func relatedRecordNames(db *gorm.DB, refs map[models.ActivityRelatedType][]uint) map[relatedRef]string {
	sources := map[models.ActivityRelatedType][2]string{
		models.RelatedTypeDeal:     {"deals", "title"},
		models.RelatedTypeContact:  {"contacts", "name"},
		models.RelatedTypeCompany:  {"companies", "name"},
		models.RelatedTypeProspect: {"prospects", "name"},
		models.RelatedTypeLead:     {"leads", "name"},
	}
	names := map[relatedRef]string{}
	for relatedType, ids := range refs {
		source, ok := sources[relatedType]
		if !ok || len(ids) == 0 {
			continue
		}
		var rows []struct {
			ID   uint
			Name string
		}
		db.Table(source[0]).Select("id, "+source[1]+" AS name").Where("id IN ?", ids).Scan(&rows)
		for _, r := range rows {
			names[relatedRef{relatedType, r.ID}] = r.Name
		}
	}
	return names
}
