package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// In-app notifications (§7.8): GET/PATCH /notifications*, and the @mention
// side of POST /activities (FR-CRM-034).

type notificationListRow struct {
	ID          uint       `json:"id"`
	Kind        string     `json:"kind"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	TaskID      *uint      `json:"task_id"`
	ActivityID  *uint      `json:"activity_id"`
	ActorName   string     `json:"actor_name"`
	RelatedType string     `json:"related_type"`
	RelatedID   uint       `json:"related_id"`
	RelatedName string     `json:"related_name"`
	TaskStatus  string     `json:"task_status"`
	ReadAt      *time.Time `json:"read_at"`
}

func fullName(u *models.User) string { return u.FirstName + " " + u.LastName }

func getNotifications(t *testing.T, app *fiber.App, u *models.User, query string) ([]notificationListRow, int64) {
	t.Helper()
	var out struct {
		Data  []notificationListRow `json:"data"`
		Total int64                 `json:"total"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/notifications"+query, nil, u.ID, u.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	return out.Data, out.Total
}

func unreadCount(t *testing.T, app *fiber.App, u *models.User) int64 {
	t.Helper()
	var out struct {
		Data struct {
			Count int64 `json:"count"`
		} `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/notifications/unread-count", nil, u.ID, u.Role), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	return out.Data.Count
}

// Only ids whose user is active, isn't the author, and is still "@named" in
// the note are notified — once each — and the activity records them.
func TestActivityCreate_MentionsNotifyOnlyRealMentions(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	mentioned := testutil.CreateUser(t, db, models.RoleSalesManager)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).UpdateColumn("is_active", false).Error)
	notInText := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)

	notes := "Price agreed. @" + fullName(mentioned) + "ช่วยดูสัญญาด้วย, cc @" + fullName(inactive) + " @" + fullName(author)
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "subject": "Pricing call", "notes": notes, "related_type": "company", "related_id": company.ID,
		"mentioned_user_ids": []uint{mentioned.ID, mentioned.ID, inactive.ID, notInText.ID, author.ID, 999999},
	}, author.ID, author.Role)
	var created struct {
		Data struct {
			ID               uint    `json:"id"`
			MentionedUserIDs []int64 `json:"mentioned_user_ids"`
		} `json:"data"`
	}
	resp := doJSON(t, app, req, &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, []int64{int64(mentioned.ID)}, created.Data.MentionedUserIDs)

	rows, total := getNotifications(t, app, mentioned, "")
	require.EqualValues(t, 1, total)
	row := rows[0]
	assert.Equal(t, "mention", row.Kind)
	assert.Equal(t, "Pricing call", row.Title)
	assert.Equal(t, notes, row.Body)
	assert.Equal(t, fullName(author), row.ActorName)
	assert.Equal(t, "company", row.RelatedType)
	assert.Equal(t, company.ID, row.RelatedID)
	assert.Equal(t, company.Name, row.RelatedName)
	require.NotNil(t, row.ActivityID)
	assert.Equal(t, created.Data.ID, *row.ActivityID)

	for _, u := range []*models.User{author, inactive, notInText} {
		var n int64
		db.Model(&models.Notification{}).Where("user_id = ?", u.ID).Count(&n)
		assert.Zero(t, n, "user %d must not be notified", u.ID)
	}
}

// An activity with no mentions behaves as before: no notification, an
// empty mentioned_user_ids.
func TestActivityCreate_NoMentions(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "call", "subject": "call", "notes": "email me at a@b.co", "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role)
	resp := doJSON(t, app, req, nil)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var n int64
	db.Model(&models.Notification{}).Count(&n)
	assert.Zero(t, n)
}

// Each user sees, counts and marks only their own notifications; another
// user's id is a 404; a deleted source Task hides its notification.
func TestNotifications_ListReadAndScope(t *testing.T) {
	app, db := testutil.App(t)
	me := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &me.ID)

	task := &models.Task{RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID, Title: "Send proposal", DueDate: time.Now(), Status: models.TaskStatusPending, AssignedTo: &me.ID}
	gone := &models.Task{RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID, Title: "Deleted later", DueDate: time.Now(), Status: models.TaskStatusPending, AssignedTo: &me.ID}
	require.NoError(t, db.Create(task).Error)
	require.NoError(t, db.Create(gone).Error)
	mine1 := models.Notification{UserID: me.ID, Kind: models.NotificationKindTaskDue, TaskID: &task.ID, Title: task.Title}
	mine2 := models.Notification{UserID: me.ID, Kind: models.NotificationKindTaskOverdue, TaskID: &task.ID, Title: task.Title}
	orphan := models.Notification{UserID: me.ID, Kind: models.NotificationKindTaskDue, TaskID: &gone.ID, Title: gone.Title}
	theirs := models.Notification{UserID: other.ID, Kind: models.NotificationKindTaskDue, TaskID: &task.ID, Title: task.Title}
	for _, n := range []*models.Notification{&mine1, &mine2, &orphan, &theirs} {
		require.NoError(t, db.Create(n).Error)
	}
	require.NoError(t, db.Delete(gone).Error)

	rows, total := getNotifications(t, app, me, "")
	require.EqualValues(t, 2, total)
	assert.Equal(t, mine2.ID, rows[0].ID, "newest first")
	assert.Equal(t, deal.Title, rows[0].RelatedName)
	assert.Equal(t, "deal", rows[0].RelatedType)
	assert.Equal(t, "pending", rows[0].TaskStatus)
	assert.EqualValues(t, 2, unreadCount(t, app, me))

	// Someone else's notification can't be marked.
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/notifications/"+itoa(theirs.ID)+"/read", nil, me.ID, me.Role), nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	var marked struct {
		Data notificationListRow `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/notifications/"+itoa(mine1.ID)+"/read", nil, me.ID, me.Role), &marked)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, marked.Data.ReadAt)
	assert.EqualValues(t, 1, unreadCount(t, app, me))
	unread, _ := getNotifications(t, app, me, "?unread=true")
	require.Len(t, unread, 1)
	assert.Equal(t, mine2.ID, unread[0].ID)

	var all struct {
		Data struct {
			Updated int64 `json:"updated"`
		} `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/notifications/read-all", nil, me.ID, me.Role), &all)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Zero(t, unreadCount(t, app, me))
	assert.EqualValues(t, 1, unreadCount(t, app, other), "read-all leaves other users' notifications alone")
}

// Snoozing a task (a new due date) re-arms its reminders; an edit that keeps
// the due date doesn't.
func TestTaskUpdate_NewDueDateRearmsReminders(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	due := time.Now().Add(-time.Hour).Truncate(time.Second)
	stamped := time.Now()
	task := &models.Task{RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID, Title: "Call", DueDate: due, Status: models.TaskStatusPending, Priority: models.TaskPriorityMedium, AssignedTo: &rep.ID, NotifiedAt: &stamped, OverdueNotifiedAt: &stamped}
	require.NoError(t, db.Create(task).Error)

	patch := func(dueDate time.Time) models.Task {
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(task.ID), map[string]interface{}{
			"title": "Call again", "due_date": dueDate.Format(time.RFC3339), "priority": "medium", "assigned_to": rep.ID,
		}, rep.ID, rep.Role), nil)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var reloaded models.Task
		require.NoError(t, db.First(&reloaded, task.ID).Error)
		return reloaded
	}

	same := patch(due)
	assert.NotNil(t, same.NotifiedAt, "same due date keeps the stamp")
	assert.NotNil(t, same.OverdueNotifiedAt)

	snoozed := patch(due.AddDate(0, 0, 1))
	assert.Nil(t, snoozed.NotifiedAt)
	assert.Nil(t, snoozed.OverdueNotifiedAt)
}
