package models

import "time"

// Social results (api-system-spec.md §7.10). Like ad spend, these are typed
// in or imported from the platform's export; the CRM never calls a social
// platform.

// SocialPost is one published post on one of the team's own accounts, with
// its results so far.
type SocialPost struct {
	ID      uint          `gorm:"primaryKey" json:"id"`
	Channel SocialChannel `gorm:"type:varchar(16);not null;index:idx_social_posts_channel_day,priority:1" json:"channel"`
	// Title is the post's first line: what the hook library ranks.
	Title string `gorm:"type:varchar(300);not null" json:"title"`
	// Format may be "" when the export doesn't say.
	Format   ContentFormat `gorm:"type:varchar(16);not null;default:''" json:"format"`
	PostedOn DateOnly      `gorm:"type:date;not null;index:idx_social_posts_channel_day,priority:2" json:"posted_on"`
	URL      string        `gorm:"type:varchar(500);not null;default:''" json:"url"`
	Views    int64         `gorm:"not null;default:0" json:"views"`
	Reach    int64         `gorm:"not null;default:0" json:"reach"`
	Likes    int64         `gorm:"not null;default:0" json:"likes"`
	Comments int64         `gorm:"not null;default:0" json:"comments"`
	Saves    int64         `gorm:"not null;default:0" json:"saves"`
	Shares   int64         `gorm:"not null;default:0" json:"shares"`
	// ContentPostID: the content board's post these results belong to; nil
	// for a post made outside the board.
	ContentPostID *uint `gorm:"uniqueIndex" json:"content_post_id"`
	// MatchKey makes re-importing an export idempotent: the URL, or the day
	// and title without one, prefixed with the channel.
	MatchKey  string    `gorm:"type:varchar(540);not null;uniqueIndex" json:"-"`
	CreatedBy *uint     `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SocialPost) TableName() string { return "social_posts" }

// SocialDailyStat is one account's totals for one day, one row per
// (channel, day).
type SocialDailyStat struct {
	ID           uint          `gorm:"primaryKey" json:"id"`
	Channel      SocialChannel `gorm:"type:varchar(16);not null;uniqueIndex:idx_social_daily_channel_day,priority:1" json:"channel"`
	Day          DateOnly      `gorm:"type:date;not null;uniqueIndex:idx_social_daily_channel_day,priority:2" json:"day"`
	Views        int64         `gorm:"not null;default:0" json:"views"`
	Reach        int64         `gorm:"not null;default:0" json:"reach"`
	Engagements  int64         `gorm:"not null;default:0" json:"engagements"`
	Shares       int64         `gorm:"not null;default:0" json:"shares"`
	NewFollowers int64         `gorm:"not null;default:0" json:"new_followers"`
	// Followers is the account's total that day; nil when not recorded.
	Followers *int64    `json:"followers"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SocialDailyStat) TableName() string { return "social_daily_stats" }
