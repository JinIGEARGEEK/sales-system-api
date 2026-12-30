package models

import (
	"slices"
	"time"
)

// Marketing mode's research records (api-system-spec.md §7.10): competitors,
// trends and saved opening lines. All typed in by the team.

// Research text limits, mirrored in the rules contract.
const (
	MarketingMaxName = 200
	MarketingMaxNote = 2000
)

// MarketingCompetitor is an account the team keeps an eye on.
type MarketingCompetitor struct {
	AuditedModel
	Name    string        `gorm:"type:varchar(200);not null" json:"name"`
	Channel SocialChannel `gorm:"type:varchar(16);not null" json:"channel"`
	Handle  string        `gorm:"type:varchar(200);not null;default:''" json:"handle"`
	URL     string        `gorm:"type:varchar(500);not null;default:''" json:"url"`
	// Followers as last counted, on CheckedOn. Each count is also kept in
	// MarketingCompetitorCount, which the 7-day change is read from.
	Followers int64     `gorm:"not null;default:0" json:"followers"`
	CheckedOn *DateOnly `gorm:"type:date" json:"checked_on"`
	// Note: what they are doing.
	Note          string `gorm:"type:text;not null;default:''" json:"note"`
	BestHook      string `gorm:"type:varchar(300);not null;default:''" json:"best_hook"`
	BestHookViews int64  `gorm:"not null;default:0" json:"best_hook_views"`
	// FollowersChange is Followers minus the newest count at least 7 days
	// older than CheckedOn; nil without one. Computed, never stored.
	FollowersChange *int64 `gorm:"-" json:"followers_change"`
	// ChangeSince is the date of the count FollowersChange compares with.
	ChangeSince *DateOnly `gorm:"-" json:"change_since"`
}

func (MarketingCompetitor) TableName() string { return "marketing_competitors" }

// MarketingCompetitorCount is a competitor's followers on one day.
type MarketingCompetitorCount struct {
	ID           uint     `gorm:"primaryKey"`
	CompetitorID uint     `gorm:"not null;uniqueIndex:idx_competitor_count_day"`
	Day          DateOnly `gorm:"type:date;not null;uniqueIndex:idx_competitor_count_day"`
	Followers    int64    `gorm:"not null"`
}

func (MarketingCompetitorCount) TableName() string { return "marketing_competitor_counts" }

// TrendDecision is what the team decided to do with a trend.
type TrendDecision string

const (
	TrendUndecided TrendDecision = "undecided"
	TrendUse       TrendDecision = "use"
	TrendSkip      TrendDecision = "skip"
)

// ValidTrendDecisions in display order.
var ValidTrendDecisions = []TrendDecision{TrendUndecided, TrendUse, TrendSkip}

func IsValidTrendDecision(d TrendDecision) bool { return slices.Contains(ValidTrendDecisions, d) }

// MarketingTrend is a story or trend someone spotted.
type MarketingTrend struct {
	AuditedModel
	Title      string        `gorm:"type:varchar(200);not null" json:"title"`
	Category   string        `gorm:"type:varchar(60);not null;default:''" json:"category"`
	SourceName string        `gorm:"type:varchar(200);not null;default:''" json:"source_name"`
	SourceURL  string        `gorm:"type:varchar(500);not null;default:''" json:"source_url"`
	Note       string        `gorm:"type:text;not null;default:''" json:"note"`
	Decision   TrendDecision `gorm:"type:varchar(16);not null;default:'undecided';index" json:"decision"`
	SpottedOn  DateOnly      `gorm:"type:date;not null;index" json:"spotted_on"`
	// ContentCardID: the idea made from it, if any.
	ContentCardID *uint `gorm:"index" json:"content_card_id"`
}

func (MarketingTrend) TableName() string { return "marketing_trends" }

// MarketingHook is an opening line saved to the hook library (a
// competitor's, or one typed in). The team's own hooks are not copied here:
// they are the first lines of its SocialPosts.
type MarketingHook struct {
	ID           uint          `gorm:"primaryKey" json:"id"`
	Text         string        `gorm:"type:varchar(300);not null" json:"text"`
	Channel      SocialChannel `gorm:"type:varchar(16);not null;default:''" json:"channel"`
	Views        int64         `gorm:"not null;default:0" json:"views"`
	CompetitorID *uint         `gorm:"index" json:"competitor_id"`
	CreatedBy    *uint         `json:"created_by"`
	CreatedAt    time.Time     `json:"created_at"`
}

func (MarketingHook) TableName() string { return "marketing_hooks" }
