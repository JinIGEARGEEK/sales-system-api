package notifier

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// contentClock is a Wednesday, 10:00 in Bangkok.
var contentClock = time.Date(2026, 12, 30, 10, 0, 0, 0, time.FixedZone("ICT", 7*3600))

func contentDay(days int) models.DateOnly {
	return models.DateOnly(calendar.Today(contentClock).AddDate(0, 0, days))
}

func seedContent(t *testing.T, db *gorm.DB, card models.ContentCard, assignees []uint, posts ...models.ContentPost) models.ContentCard {
	t.Helper()
	if card.Title == "" {
		card.Title = "Piece"
	}
	card.StageEnteredAt = contentClock
	require.NoError(t, db.Create(&card).Error)
	for _, id := range assignees {
		require.NoError(t, db.Create(&models.ContentCardAssignee{CardID: card.ID, UserID: id}).Error)
	}
	for i := range posts {
		posts[i].CardID = card.ID
		require.NoError(t, db.Create(&posts[i]).Error)
	}
	return card
}

func kindsFor(t *testing.T, db *gorm.DB, userID uint) []models.NotificationKind {
	t.Helper()
	kinds := []models.NotificationKind{}
	for _, n := range notificationsFor(t, db, userID) {
		kinds = append(kinds, n.Kind)
	}
	return kinds
}

func slot(channel models.SocialChannel, days int, at string) models.ContentPost {
	return models.ContentPost{Channel: channel, PostDate: contentDay(days), PostTime: at, Status: models.ContentPostScheduled}
}

// One alert per card for every channel due now, once per slot, also with two
// instances running; a new time is announced again.
func TestRemindPostsDue(t *testing.T) {
	_, db := testutil.App(t)
	marketer, maker := testutil.CreateUser(t, db, models.RoleMarketing), testutil.CreateUser(t, db, models.RoleOperation)
	card := seedContent(t, db, models.ContentCard{Title: "Office tour", Stage: models.ContentStageScheduled}, []uint{marketer.ID, maker.ID},
		slot(models.SocialChannelFacebook, 0, "10:00"), slot(models.SocialChannelInstagram, 0, "07:30"),
		slot(models.SocialChannelTikTok, 0, "10:01"))
	done := slot(models.SocialChannelInstagram, 0, "09:00")
	done.Status = models.ContentPostPosted
	seedContent(t, db, models.ContentCard{Title: "Out", Stage: models.ContentStagePosted}, []uint{marketer.ID}, done)
	seedContent(t, db, models.ContentCard{Title: "Long missed", Stage: models.ContentStageScheduled}, []uint{marketer.ID}, slot(models.SocialChannelInstagram, -3, "09:00"))

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, remindPostsDue(db, contentClock))
		}()
	}
	wg.Wait()
	require.NoError(t, remindPostsDue(db, contentClock))

	rows := notificationsFor(t, db, marketer.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, models.NotificationKindContentPostDue, rows[0].Kind)
	assert.Equal(t, card.ID, *rows[0].ContentCardID)
	assert.Equal(t, "Office tour", rows[0].Title)
	assert.Equal(t, "Instagram 07:30, Facebook 10:00", rows[0].Body)
	assert.Nil(t, rows[0].ActorID)
	assert.Empty(t, notificationsFor(t, db, maker.ID), "Operation can't mark a post")

	require.NoError(t, remindPostsDue(db, contentClock.Add(time.Minute)))
	rows = notificationsFor(t, db, marketer.ID)
	require.Len(t, rows, 2)
	assert.Equal(t, "TikTok 10:01", rows[1].Body)

	require.NoError(t, db.Model(&models.ContentPost{}).Where("card_id = ? AND channel = ?", card.ID, models.SocialChannelFacebook).Update("post_time", "10:05").Error)
	require.NoError(t, remindPostsDue(db, contentClock.Add(10*time.Minute)))
	assert.Len(t, notificationsFor(t, db, marketer.ID), 3)
}

func TestRemindOverdueContent(t *testing.T) {
	_, db := testutil.App(t)
	marketer, maker := testutil.CreateUser(t, db, models.RoleMarketing), testutil.CreateUser(t, db, models.RoleOperation)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	due := func(days int) *models.DateOnly { d := contentDay(days); return &d }
	late := seedContent(t, db, models.ContentCard{Title: "Late edit", Stage: models.ContentStageProduction, DueDate: due(-1)}, []uint{maker.ID})
	seedContent(t, db, models.ContentCard{Title: "Due today", Stage: models.ContentStageScript, DueDate: due(0)}, []uint{maker.ID})
	seedContent(t, db, models.ContentCard{Title: "Old", Stage: models.ContentStageScript, DueDate: due(-8)}, []uint{maker.ID})
	seedContent(t, db, models.ContentCard{Title: "Kept", Stage: models.ContentStageIdea, IdeaStatus: models.ContentIdeaConsidering, DueDate: due(-1)}, []uint{maker.ID})
	// Sent in from Sales, nobody on it: the team's, not the sender's.
	asked := models.ContentCard{Title: "Asked", Stage: models.ContentStageIdea, DueDate: due(-2), RequestedBy: &rep.ID}
	asked.CreatedBy = &rep.ID
	seedContent(t, db, asked, nil)

	require.NoError(t, remindOverdueContent(db, contentClock.Add(-3*time.Hour)), "07:00")
	assert.Empty(t, notificationsFor(t, db, maker.ID), "waits for the morning")

	for i := 0; i < 2; i++ {
		require.NoError(t, remindOverdueContent(db, contentClock))
	}
	rows := notificationsFor(t, db, maker.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, late.ID, *rows[0].ContentCardID)
	assert.Equal(t, []models.NotificationKind{models.NotificationKindContentCardOverdue}, kindsFor(t, db, marketer.ID))
	assert.Empty(t, notificationsFor(t, db, rep.ID))

	// A new due date that passes too is reminded again.
	require.NoError(t, db.Model(&models.ContentCard{}).Where("id = ?", late.ID).Update("due_date", contentDay(1)).Error)
	require.NoError(t, remindOverdueContent(db, contentClock))
	assert.Len(t, notificationsFor(t, db, maker.ID), 1)
	require.NoError(t, remindOverdueContent(db, contentClock.AddDate(0, 0, 2)))
	assert.Len(t, notificationsFor(t, db, maker.ID), 3, "and the one that was due today")
}

// One alert a week per person, whatever they have waiting.
func TestRemindResultsDue(t *testing.T) {
	_, db := testutil.App(t)
	// The settings row outlives a test, so a run before this one may have
	// claimed the week.
	require.NoError(t, db.Model(&models.AppSettings{}).Where("id > 0").UpdateColumn("last_results_reminder_at", nil).Error)
	ann, ben := testutil.CreateUser(t, db, models.RoleMarketing), testutil.CreateUser(t, db, models.RoleMarketing)
	posted := func(daysAgo int) models.ContentPost {
		at := contentClock.AddDate(0, 0, -daysAgo)
		return models.ContentPost{Channel: models.SocialChannelInstagram, PostDate: contentDay(-daysAgo), PostTime: "09:00", Status: models.ContentPostPosted, PostedAt: &at}
	}
	var oldest models.ContentCard
	for i, title := range []string{"A", "B", "C", "D"} {
		other := posted(20 - i)
		other.Channel = models.SocialChannelTikTok
		card := seedContent(t, db, models.ContentCard{Title: title, Stage: models.ContentStagePosted}, []uint{ann.ID}, posted(20-i), other)
		if i == 0 {
			oldest = card
		}
	}
	seedContent(t, db, models.ContentCard{Title: "Too new", Stage: models.ContentStagePosted}, []uint{ben.ID}, posted(3))

	monday := calendar.WeekStart(contentClock)
	require.NoError(t, remindResultsDue(db, monday.Add(8*time.Hour)))
	assert.Empty(t, notificationsFor(t, db, ann.ID), "not before 09:00 on Monday")

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, remindResultsDue(db, contentClock))
		}()
	}
	wg.Wait()
	rows := notificationsFor(t, db, ann.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, models.NotificationKindContentResultsDue, rows[0].Kind)
	assert.Equal(t, oldest.ID, *rows[0].ContentCardID)
	assert.Equal(t, "A · B · C +1", rows[0].Body)
	assert.Empty(t, notificationsFor(t, db, ben.ID))

	require.NoError(t, remindResultsDue(db, contentClock.AddDate(0, 0, 7)))
	assert.Len(t, notificationsFor(t, db, ann.ID), 2, "again next week")
}
