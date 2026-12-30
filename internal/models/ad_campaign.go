package models

import "time"

// AdPlatform is where an ad campaign runs. The CRM never talks to the ad
// platforms; Marketing records the campaigns and their monthly spend by hand
// or by importing the platform's export (2026-12-05).
type AdPlatform string

const (
	AdPlatformFacebook AdPlatform = "facebook"
	AdPlatformGoogle   AdPlatform = "google"
	AdPlatformTikTok   AdPlatform = "tiktok"
	AdPlatformLine     AdPlatform = "line"
	AdPlatformLinkedIn AdPlatform = "linkedin"
	AdPlatformOther    AdPlatform = "other"
)

// ValidAdPlatforms in display order; every value fits varchar(16).
var ValidAdPlatforms = []AdPlatform{
	AdPlatformFacebook, AdPlatformGoogle, AdPlatformTikTok, AdPlatformLine, AdPlatformLinkedIn, AdPlatformOther,
}

func IsValidAdPlatform(p AdPlatform) bool {
	for _, v := range ValidAdPlatforms {
		if v == p {
			return true
		}
	}
	return false
}

type AdCampaignStatus string

const (
	AdCampaignStatusActive AdCampaignStatus = "active"
	AdCampaignStatusEnded  AdCampaignStatus = "ended"
)

func IsValidAdCampaignStatus(s AdCampaignStatus) bool {
	return s == AdCampaignStatusActive || s == AdCampaignStatusEnded
}

// AdCampaign is one paid ad campaign (a Facebook/Google/... campaign) that
// Prospects, Leads and Deals can be attributed to through AdAttribution, with
// its spend per month in AdSpend. Soft-deleted: records keep pointing at a
// deleted campaign.
type AdCampaign struct {
	AuditedModel
	Name     string     `gorm:"type:varchar(255);not null" json:"name"`
	Platform AdPlatform `gorm:"type:varchar(16);not null;index" json:"platform"`
	// UTMCampaign is the utm_campaign value the campaign's ad links carry
	// ("" = none). Unique case-insensitively among non-deleted campaigns
	// (handler check plus idx_ad_campaigns_utm_campaign_unique); records
	// arriving with it are linked automatically.
	UTMCampaign string `gorm:"type:varchar(255);not null;default:''" json:"utm_campaign"`
	// StartDate/EndDate are date-only 'YYYY-MM-DD' strings end to end.
	StartDate *string          `gorm:"type:varchar(10);index" json:"start_date"`
	EndDate   *string          `gorm:"type:varchar(10)" json:"end_date"`
	Budget    *float64         `json:"budget"`
	Status    AdCampaignStatus `gorm:"type:varchar(16);not null;default:'active';index" json:"status"`
	Notes     string           `json:"notes"`
	// TotalSpend is the sum of the campaign's AdSpend rows; computed, never
	// stored.
	TotalSpend float64 `gorm:"-" json:"total_spend"`
	// Spend is filled only on GET /ad-campaigns/:id (and the spend writes'
	// responses), newest month first.
	Spend []AdSpend `gorm:"-" json:"spend,omitempty"`
}

func (AdCampaign) TableName() string { return "ad_campaigns" }

// AdSpend is what an AdCampaign cost in one calendar month ('YYYY-MM'), one
// row per (campaign, month).
type AdSpend struct {
	ID           uint    `gorm:"primaryKey" json:"id"`
	AdCampaignID uint    `gorm:"not null;uniqueIndex:idx_ad_spends_campaign_month" json:"ad_campaign_id"`
	Month        string  `gorm:"type:varchar(7);not null;uniqueIndex:idx_ad_spends_campaign_month" json:"month"`
	Amount       float64 `gorm:"not null;default:0" json:"amount"`
	// Delivery as the platform reports it for the month; nil = not recorded.
	Impressions *int64    `json:"impressions"`
	Reach       *int64    `json:"reach"`
	Clicks      *int64    `json:"clicks"`
	CreatedAt   time.Time `json:"-"`
	UpdatedAt   time.Time `json:"-"`
}

func (AdSpend) TableName() string { return "ad_spends" }

// AdAttribution is embedded in Prospect, Lead and Deal: which ad campaign
// the record came from, the UTM tags / click id it arrived with, and the
// content card behind it when it came from a post. Copied
// on conversion (Prospect → Lead → Deal).
type AdAttribution struct {
	AdCampaignID *uint  `gorm:"index" json:"ad_campaign_id"`
	UTMSource    string `gorm:"type:varchar(255);not null;default:''" json:"utm_source"`
	UTMMedium    string `gorm:"type:varchar(255);not null;default:''" json:"utm_medium"`
	UTMCampaign  string `gorm:"type:varchar(255);not null;default:''" json:"utm_campaign"`
	UTMContent   string `gorm:"type:varchar(255);not null;default:''" json:"utm_content"`
	UTMTerm      string `gorm:"type:varchar(255);not null;default:''" json:"utm_term"`
	// ClickID is the ad click's gclid / fbclid / ...
	ClickID string `gorm:"type:varchar(255);not null;default:''" json:"click_id"`
	// ContentCardID: the marketing content card (organic post) that brought
	// them in, from its tracked link or picked by hand.
	ContentCardID *uint `gorm:"index" json:"content_card_id"`
}
