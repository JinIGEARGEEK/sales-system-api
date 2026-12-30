// content_reminders.go: the marketing team's reminders (api-system-spec.md
// §7.10 "Alerts"). Nothing publishes by itself and results are typed in, so
// someone has to be told when it is time. In-app only.
package notifier

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/contentalert"
	"github.com/igeargeek/sales-system-api/internal/models"
)

const (
	// contentReminderInterval: a post planned for 19:00 is announced at
	// 19:00, not up to a quarter of an hour later.
	contentReminderInterval = time.Minute
	// contentPostDueFor: a slot missed for longer than this isn't announced
	// any more (the first run on an old database, a server that was down).
	contentPostDueFor = 48 * time.Hour
	// contentOverdueForDays is the same for a card's due date.
	contentOverdueForDays = 7
	// contentMorningHour: overdue and results reminders wait for the working
	// day instead of arriving at midnight.
	contentMorningHour = 9
	// contentTitlesShown is how many titles the weekly reminder lists.
	contentTitlesShown = 3
)

// StartContentReminders tells the marketing team when a post is due, when a
// card is late, and once a week which posts still have no results. Stops
// when ctx is cancelled (see runEvery).
func StartContentReminders(ctx context.Context, db *gorm.DB) {
	runEvery(ctx, "content reminders", contentReminderInterval, func() {
		now := time.Now()
		for name, check := range map[string]func(*gorm.DB, time.Time) error{
			"post due": remindPostsDue, "overdue": remindOverdueContent, "results": remindResultsDue,
		} {
			if err := check(db, now); err != nil {
				log.Printf("notifier: content %s reminders: %v", name, err)
			}
		}
	})
}

// loadContentCards reads the cards by id.
func loadContentCards(db *gorm.DB, ids []uint) ([]models.ContentCard, error) {
	var cards []models.ContentCard
	err := db.Where("id IN ?", ids).Order("id").Find(&cards).Error
	return cards, err
}

// remindPostsDue announces the posts whose planned time has come, one alert
// per card. The posts are claimed and the alerts written in one transaction:
// of two instances only one finds a slot unclaimed, and a failure leaves it
// for the next pass.
func remindPostsDue(db *gorm.DB, now time.Time) error {
	local := now.In(time.Local)
	return db.Transaction(func(tx *gorm.DB) error {
		var due []models.ContentPost
		err := tx.Raw(`UPDATE content_posts SET reminded_slot = `+contentalert.SlotSQL+`
			FROM content_cards c
			WHERE c.id = content_posts.card_id AND c.deleted_at IS NULL AND content_posts.status = ?
				AND `+contentalert.SlotSQL+` BETWEEN ? AND ?
				AND content_posts.reminded_slot <> `+contentalert.SlotSQL+`
			RETURNING content_posts.*`,
			models.ContentPostScheduled, local.Add(-contentPostDueFor).Format(contentalert.SlotLayout), local.Format(contentalert.SlotLayout),
		).Scan(&due).Error
		if err != nil || len(due) == 0 {
			return err
		}
		channels, ids := map[uint][]string{}, []uint{}
		// Display order, so a card's line always reads the same way.
		for _, ch := range models.ValidSocialChannels {
			for _, p := range due {
				if p.Channel != ch {
					continue
				}
				if channels[p.CardID] == nil {
					ids = append(ids, p.CardID)
				}
				channels[p.CardID] = append(channels[p.CardID], p.Channel.Label()+" "+p.PostTime)
			}
		}
		return sendPerCard(tx, models.NotificationKindContentPostDue, ids, models.MarketingRoles, func(id uint) string {
			return strings.Join(channels[id], ", ")
		})
	})
}

// remindOverdueContent announces the cards still in the stage they were due
// to leave yesterday or earlier. An idea kept for later isn't chased.
func remindOverdueContent(db *gorm.DB, now time.Time) error {
	if now.In(time.Local).Hour() < contentMorningHour {
		return nil
	}
	today := calendar.Today(now)
	return db.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		err := tx.Raw(`UPDATE content_cards SET overdue_notified_for = due_date
			WHERE deleted_at IS NULL AND stage IN ? AND NOT (stage = ? AND idea_status = ?)
				AND due_date BETWEEN ? AND ? AND overdue_notified_for IS DISTINCT FROM due_date
			RETURNING id`,
			[]models.ContentStage{models.ContentStageIdea, models.ContentStageScript, models.ContentStageProduction, models.ContentStageReady},
			models.ContentStageIdea, models.ContentIdeaConsidering,
			models.DateOnly(today.AddDate(0, 0, -contentOverdueForDays)), models.DateOnly(today.AddDate(0, 0, -1)),
		).Scan(&ids).Error
		if err != nil || len(ids) == 0 {
			return err
		}
		return sendPerCard(tx, models.NotificationKindContentCardOverdue, ids, models.MarketingContentRoles, func(uint) string { return "" })
	})
}

// sendPerCard writes a reminder of kind about each card for its owners.
func sendPerCard(tx *gorm.DB, kind models.NotificationKind, ids []uint, roles []models.Role, body func(cardID uint) string) error {
	cards, err := loadContentCards(tx, ids)
	if err != nil {
		return err
	}
	owners, err := contentalert.Owners(tx, cards, roles)
	if err != nil {
		return err
	}
	for _, card := range cards {
		if err := contentalert.Send(tx, kind, card, body(card.ID), owners[card.ID], nil); err != nil {
			return err
		}
	}
	return nil
}

// remindResultsDue tells each marketer once a week, from Monday morning on,
// which of their posts have been out for a week without results: one alert
// per person however many posts there are, about the oldest one.
func remindResultsDue(db *gorm.DB, now time.Time) error {
	monday := calendar.WeekStart(now)
	if now.Before(monday.Add(contentMorningHour * time.Hour)) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// Claimed in the same transaction as the alerts, so a failed pass is
		// tried again.
		claim := tx.Model(&models.AppSettings{}).
			Where("last_results_reminder_at IS NULL OR last_results_reminder_at < ?", monday).
			UpdateColumn("last_results_reminder_at", now)
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		var ids []uint
		if err := contentalert.ResultsDuePosts(tx, now).Order("content_posts.posted_at, content_posts.id").
			Pluck("content_posts.card_id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		cards, err := loadContentCards(tx, ids)
		if err != nil {
			return err
		}
		owners, err := contentalert.Owners(tx, cards, models.MarketingRoles)
		if err != nil {
			return err
		}
		byID := map[uint]models.ContentCard{}
		for _, card := range cards {
			byID[card.ID] = card
		}
		waiting, people := map[uint][]uint{}, []uint{}
		for _, cardID := range ids {
			for _, user := range owners[cardID] {
				if waiting[user] == nil {
					people = append(people, user)
				}
				if !slices.Contains(waiting[user], cardID) {
					waiting[user] = append(waiting[user], cardID)
				}
			}
		}
		for _, user := range people {
			titles := []string{}
			for _, cardID := range waiting[user][:min(len(waiting[user]), contentTitlesShown)] {
				titles = append(titles, byID[cardID].Title)
			}
			body := strings.Join(titles, " · ")
			if more := len(waiting[user]) - len(titles); more > 0 {
				body += fmt.Sprintf(" +%d", more)
			}
			if err := contentalert.Send(tx, models.NotificationKindContentResultsDue, byID[waiting[user][0]], body, []uint{user}, nil); err != nil {
				return err
			}
		}
		return nil
	})
}
