// Package contentalert decides who hears about a content card (marketing
// mode, api-system-spec.md §7.10 "Alerts"). Its own package so both the
// handlers and the background reminders (internal/notifier) use one answer.
package contentalert

import (
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/models"
)

// Team is who hears about work nobody has yet: every active Marketing user,
// or the Admins and Sales Managers when there is none.
func Team(db *gorm.DB) ([]uint, error) {
	for _, roles := range [][]models.Role{{models.RoleMarketing}, {models.RoleAdmin, models.RoleSalesManager}} {
		ids := []uint{}
		if err := db.Model(&models.User{}).Where("is_active = ? AND role IN ?", true, roles).Order("id").Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			return ids, nil
		}
	}
	return nil, nil
}

// Owners is who should act on each card: its active assignees in roles, else
// the marketer who added it, else the whole Team. A card sent in from Sales
// was added by the sender, who doesn't make it.
func Owners(db *gorm.DB, cards []models.ContentCard, roles []models.Role) (map[uint][]uint, error) {
	out := map[uint][]uint{}
	if len(cards) == 0 {
		return out, nil
	}
	ids, creators := make([]uint, len(cards)), []uint{}
	for i, card := range cards {
		ids[i] = card.ID
		if card.CreatedBy != nil && card.RequestedBy == nil {
			creators = append(creators, *card.CreatedBy)
		}
	}
	var assigned []models.ContentCardAssignee
	if err := db.Joins("JOIN users u ON u.id = content_card_assignees.user_id AND u.deleted_at IS NULL AND u.is_active").
		Where("content_card_assignees.card_id IN ? AND u.role IN ?", ids, roles).
		Order("content_card_assignees.id").Find(&assigned).Error; err != nil {
		return nil, err
	}
	for _, a := range assigned {
		out[a.CardID] = append(out[a.CardID], a.UserID)
	}
	marketers := []uint{}
	if err := db.Model(&models.User{}).Where("id IN ? AND is_active = ? AND role IN ?", creators, true, models.MarketingRoles).
		Pluck("id", &marketers).Error; err != nil {
		return nil, err
	}
	var team []uint
	for _, card := range cards {
		if len(out[card.ID]) > 0 {
			continue
		}
		if card.RequestedBy == nil && card.CreatedBy != nil && slices.Contains(marketers, *card.CreatedBy) {
			out[card.ID] = []uint{*card.CreatedBy}
			continue
		}
		if team == nil {
			var err error
			if team, err = Team(db); err != nil {
				return nil, err
			}
		}
		out[card.ID] = team
	}
	return out, nil
}

// Send writes one alert of kind about card for each of users, except the one
// who caused it (nil = a reminder, nobody did).
func Send(tx *gorm.DB, kind models.NotificationKind, card models.ContentCard, body string, users []uint, actorID *uint) error {
	alerts := []models.Notification{}
	for _, id := range users {
		if actorID != nil && *actorID == id {
			continue
		}
		cardID := card.ID
		alerts = append(alerts, models.Notification{UserID: id, Kind: kind, ContentCardID: &cardID, ActorID: actorID, Title: card.Title, Body: body})
	}
	if len(alerts) == 0 {
		return nil
	}
	return tx.Create(&alerts).Error
}

// ResultsDuePosts are the live cards' posts whose numbers are due: the SQL
// side of marketing.ResultsDue.
func ResultsDuePosts(db *gorm.DB, now time.Time) *gorm.DB {
	from, to := marketing.ResultsDueWindow(now)
	return db.Model(&models.ContentPost{}).
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ? AND content_posts.posted_at BETWEEN ? AND ?", models.ContentPostPosted, from, to).
		Where("NOT EXISTS (SELECT 1 FROM social_posts s WHERE s.content_post_id = content_posts.id)")
}

// SlotSQL is a content_posts row's planned moment as text that sorts by
// time; SlotLayout formats an instant the same way (server-local).
const (
	SlotSQL    = "(to_char(content_posts.post_date, 'YYYY-MM-DD') || ' ' || content_posts.post_time)"
	SlotLayout = "2006-01-02 15:04"
)
