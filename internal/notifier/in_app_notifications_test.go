package notifier

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// In-app task reminders (FR-CRM-032): the bell gets them whether or not
// SMTP is configured (testutil.Config() has none).

func notificationsFor(t *testing.T, db *gorm.DB, userID uint) []models.Notification {
	t.Helper()
	var rows []models.Notification
	require.NoError(t, db.Where("user_id = ?", userID).Order("id").Find(&rows).Error)
	return rows
}

// Racing passes write exactly one task_due notification per task, the same
// at-most-once the email has — the notification shares the claim's
// transaction.
func TestCheckDueTasks_OneInAppNotificationPerTask(t *testing.T) {
	_, db := testutil.App(t)
	captureMail(t, false)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	const n = 4
	for i := 0; i < n; i++ {
		seedDueTask(t, db, "Call back", &owner.ID)
	}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkDueTasks(db, testutil.Config())
		}()
	}
	wg.Wait()
	checkDueTasks(db, testutil.Config())

	rows := notificationsFor(t, db, owner.ID)
	require.Len(t, rows, n)
	for _, r := range rows {
		assert.Equal(t, models.NotificationKindTaskDue, r.Kind)
		assert.Equal(t, "Call back", r.Title)
		require.NotNil(t, r.TaskID)
		assert.Nil(t, r.ReadAt)
	}
}

// Nobody to remind → claimed with no notification; an assignee without an
// email address still gets the in-app one (and no email).
func TestCheckDueTasks_InAppRecipients(t *testing.T) {
	_, db := testutil.App(t)
	sent := captureMail(t, false)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).UpdateColumn("is_active", false).Error)
	noEmail := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(noEmail).UpdateColumn("email", "").Error)

	seedDueTask(t, db, "For inactive", &inactive.ID)
	seedDueTask(t, db, "Unassigned", nil)
	seedDueTask(t, db, "For no-email", &noEmail.ID)

	checkDueTasks(db, testutil.Config())

	assert.Empty(t, notificationsFor(t, db, inactive.ID))
	assert.Len(t, notificationsFor(t, db, noEmail.ID), 1)
	var total int64
	db.Model(&models.Notification{}).Count(&total)
	assert.EqualValues(t, 1, total)
	assert.Empty(t, sent())
}

// A task still open a day after its due date gets one task_overdue
// notification; one due less than a day ago, a done one, and a second pass
// get none.
func TestCheckOverdueTasks_OncePerTask(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	now := time.Now()
	overdue := &models.Task{Title: "Overdue", DueDate: now.Add(-25 * time.Hour), Status: models.TaskStatusPending, AssignedTo: &owner.ID}
	recent := &models.Task{Title: "Due earlier today", DueDate: now.Add(-2 * time.Hour), Status: models.TaskStatusPending, AssignedTo: &owner.ID}
	done := &models.Task{Title: "Done", DueDate: now.Add(-48 * time.Hour), Status: models.TaskStatusDone, AssignedTo: &owner.ID}
	for _, task := range []*models.Task{overdue, recent, done} {
		require.NoError(t, db.Create(task).Error)
	}

	checkOverdueTasks(db, now)
	checkOverdueTasks(db, now)

	rows := notificationsFor(t, db, owner.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, models.NotificationKindTaskOverdue, rows[0].Kind)
	assert.Equal(t, overdue.ID, *rows[0].TaskID)
	var reloaded models.Task
	require.NoError(t, db.First(&reloaded, overdue.ID).Error)
	assert.NotNil(t, reloaded.OverdueNotifiedAt)
	assert.Nil(t, reloaded.NotifiedAt, "the overdue claim is separate from the due one")
}

// A task snoozed to a later date after the pass selected it loses the claim
// — no stale reminder for a task that is no longer due.
func TestClaimTaskColumn_SkipsSnoozedTask(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	task := seedDueTask(t, db, "Call back", &owner.ID)
	require.NoError(t, db.Model(task).UpdateColumn("due_date", time.Now().Add(48*time.Hour)).Error)

	claimed, err := claimTask(db, *task)
	require.NoError(t, err)
	assert.False(t, claimed)
}

// A workflow rule's alert Task reaches its owner's bell at once — the Task
// is pre-stamped NotifiedAt, so the due pass won't add a second one.
func TestFireRule_TaskAlsoNotifiesOwnerInApp(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDealForNotifier(t, db, &owner.ID)
	require.NoError(t, db.Model(deal).UpdateColumns(map[string]interface{}{
		"status": models.DealStatusOpen, "created_at": time.Now().AddDate(0, 0, -20),
	}).Error)
	rule := seedRule(t, db, models.NotificationEntityDeal, 14, true)

	checkDealIdleRule(db, testutil.Config(), rule, time.Now())
	checkDueTasks(db, testutil.Config())

	rows := notificationsFor(t, db, owner.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, models.NotificationKindTaskDue, rows[0].Kind)
	tasks := tasksFor(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, tasks[0].ID, *rows[0].TaskID)
}
