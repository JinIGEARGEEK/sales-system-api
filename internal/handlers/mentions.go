package handlers

import (
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Activity @mentions (FR-CRM-034).
//
// Storage format: the note keeps plain, readable text — "@First Last", the
// teammate's name exactly as GET /team-members gives it — and the client
// sends the picked users' ids alongside it as `mentioned_user_ids`. The ids
// say who (no parsing of names that may repeat or contain spaces), the text
// keeps the note readable everywhere the notes field already goes (CSV,
// Open API, webhooks, older clients). An id only counts while its user is
// active, isn't the author, and "@<their name>" is still in the note — so a
// mention deleted from the text before saving notifies nobody, and a
// client can't notify someone the note doesn't mention.

// maxMentionsPerActivity bounds the ids one request can make us look up.
const maxMentionsPerActivity = 50

// mentionExcerptRunes is how much of the note a mention notification keeps.
const mentionExcerptRunes = 140

// resolveMentions returns the users requested names that the note actually
// mentions (see the package comment above), each once, in id order.
func resolveMentions(db *gorm.DB, notes string, requested []uint, authorID uint) ([]models.User, error) {
	ids := make([]uint, 0, len(requested))
	seen := map[uint]bool{}
	for _, id := range requested {
		if id == 0 || id == authorID || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) == maxMentionsPerActivity {
			break
		}
	}
	if len(ids) == 0 {
		// The client sent no ids: take them from the editor's
		// <span data-mention="id"> markup.
		for _, id := range utils.MentionIDsFromHTML(notes) {
			if id == authorID || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
			if len(ids) == maxMentionsPerActivity {
				break
			}
		}
	}
	// A note may be sanitized HTML (utils/richtext.go): match names against
	// its plain-text view; legacy plain text passes through unchanged.
	notes = utils.HTMLToText(notes)
	if len(ids) == 0 || !strings.Contains(notes, "@") {
		return nil, nil
	}
	var users []models.User
	if err := db.Where("id IN ? AND is_active = ?", ids, true).Order("id").Find(&users).Error; err != nil {
		return nil, err
	}
	mentioned := users[:0]
	for _, u := range users {
		if mentionsName(notes, strings.TrimSpace(u.FirstName+" "+u.LastName)) {
			mentioned = append(mentioned, u)
		}
	}
	return mentioned, nil
}

// mentionsName reports whether notes contains "@name", case-insensitive.
// No word-boundary check after the name: Thai text runs on without spaces
// ("@สมชาย ใจดีครับ"), and the id was picked explicitly, so the text only
// has to show the mention is still there.
func mentionsName(notes, name string) bool {
	if name == "" {
		return false
	}
	return strings.Contains(strings.ToLower(notes), "@"+strings.ToLower(name))
}

// mentionExcerpt is the start of the note, for the notification list.
func mentionExcerpt(notes string) string {
	notes = strings.TrimSpace(utils.HTMLToText(notes))
	if utf8.RuneCountInString(notes) <= mentionExcerptRunes {
		return notes
	}
	return string([]rune(notes)[:mentionExcerptRunes]) + "…"
}

// notifyMentions writes one mention Notification per user, from actorID,
// pointing at activity.
func notifyMentions(tx *gorm.DB, activity models.Activity, users []models.User, actorID uint) error {
	if len(users) == 0 {
		return nil
	}
	activityID := activity.ID
	actor := actorID
	rows := make([]models.Notification, 0, len(users))
	for _, u := range users {
		rows = append(rows, models.Notification{
			UserID: u.ID, Kind: models.NotificationKindMention, ActivityID: &activityID, ActorID: &actor,
			Title: activity.Subject, Body: mentionExcerpt(activity.Notes),
		})
	}
	return tx.Create(&rows).Error
}
