package models

import (
	"slices"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
)

// Marketing mode's content workflow (api-system-spec.md §7.10): a ContentCard
// goes from idea to posted, with one ContentPost per social channel once it
// is scheduled. The CRM never publishes: a person posts by hand and marks it.

// SocialChannel is a social account the team posts to.
type SocialChannel string

const (
	SocialChannelInstagram SocialChannel = "instagram"
	SocialChannelTikTok    SocialChannel = "tiktok"
	SocialChannelYouTube   SocialChannel = "youtube"
	SocialChannelFacebook  SocialChannel = "facebook"
)

// ValidSocialChannels in display order.
var ValidSocialChannels = []SocialChannel{
	SocialChannelInstagram, SocialChannelTikTok, SocialChannelYouTube, SocialChannelFacebook,
}

func IsValidSocialChannel(c SocialChannel) bool { return slices.Contains(ValidSocialChannels, c) }

// Label is the channel's own name, the same in every language.
func (c SocialChannel) Label() string {
	switch c {
	case SocialChannelInstagram:
		return "Instagram"
	case SocialChannelTikTok:
		return "TikTok"
	case SocialChannelYouTube:
		return "YouTube"
	case SocialChannelFacebook:
		return "Facebook"
	}
	return string(c)
}

// ContentFormat is what kind of piece a card is.
type ContentFormat string

const (
	ContentFormatReel     ContentFormat = "reel"
	ContentFormatVideo    ContentFormat = "video"
	ContentFormatCarousel ContentFormat = "carousel"
	ContentFormatPhoto    ContentFormat = "photo"
)

// ValidContentFormats in display order.
var ValidContentFormats = []ContentFormat{
	ContentFormatReel, ContentFormatVideo, ContentFormatCarousel, ContentFormatPhoto,
}

func IsValidContentFormat(f ContentFormat) bool { return slices.Contains(ValidContentFormats, f) }

// IsVideo reports whether f is edited video (Reel, Video) rather than
// graphics (Carousel, Photo): it picks who production is handed to.
func (f ContentFormat) IsVideo() bool { return f == ContentFormatReel || f == ContentFormatVideo }

// ContentSource is where an idea came from.
type ContentSource string

const (
	ContentSourceManual           ContentSource = "manual"
	ContentSourceOwnResults       ContentSource = "own_results"
	ContentSourceCompetitor       ContentSource = "competitor"
	ContentSourceTrend            ContentSource = "trend"
	ContentSourceMarketGap        ContentSource = "market_gap"
	ContentSourceCustomerQuestion ContentSource = "customer_question"
	ContentSourceHook             ContentSource = "hook"
)

// ValidContentSources in display order.
var ValidContentSources = []ContentSource{
	ContentSourceManual, ContentSourceOwnResults, ContentSourceCompetitor, ContentSourceTrend,
	ContentSourceMarketGap, ContentSourceCustomerQuestion, ContentSourceHook,
}

func IsValidContentSource(s ContentSource) bool { return slices.Contains(ValidContentSources, s) }

// ContentStage is a card's place in the workflow.
type ContentStage string

const (
	ContentStageIdea       ContentStage = "idea"
	ContentStageScript     ContentStage = "script"
	ContentStageProduction ContentStage = "production"
	ContentStageReady      ContentStage = "ready"
	ContentStageScheduled  ContentStage = "scheduled"
	ContentStagePosted     ContentStage = "posted"
	ContentStageDropped    ContentStage = "dropped"
)

// ValidContentStages in workflow order; dropped is off the board.
var ValidContentStages = []ContentStage{
	ContentStageIdea, ContentStageScript, ContentStageProduction, ContentStageReady,
	ContentStageScheduled, ContentStagePosted, ContentStageDropped,
}

func IsValidContentStage(s ContentStage) bool { return slices.Contains(ValidContentStages, s) }

// ContentStageMoves are the stages PATCH /marketing/contents/:id may move a
// card to. Scheduled and Posted are never set by hand: a card enters them
// through its schedule (PUT .../schedule, PATCH /marketing/posts/:id) and
// leaves Scheduled through DELETE .../schedule.
var ContentStageMoves = map[ContentStage][]ContentStage{
	ContentStageIdea:       {ContentStageScript, ContentStageDropped},
	ContentStageScript:     {ContentStageProduction, ContentStageIdea, ContentStageDropped},
	ContentStageProduction: {ContentStageReady, ContentStageScript, ContentStageDropped},
	ContentStageReady:      {ContentStageProduction, ContentStageDropped},
	ContentStageScheduled:  {},
	ContentStagePosted:     {},
	ContentStageDropped:    {ContentStageIdea},
}

// CanMoveContentStage reports whether a person may move a card from -> to.
func CanMoveContentStage(from, to ContentStage) bool {
	return slices.Contains(ContentStageMoves[from], to)
}

// ContentIdeaStatus sorts the ideas nobody has approved yet.
type ContentIdeaStatus string

const (
	ContentIdeaNew         ContentIdeaStatus = "new"
	ContentIdeaConsidering ContentIdeaStatus = "considering"
)

// ValidContentIdeaStatuses in display order.
var ValidContentIdeaStatuses = []ContentIdeaStatus{ContentIdeaNew, ContentIdeaConsidering}

func IsValidContentIdeaStatus(s ContentIdeaStatus) bool {
	return slices.Contains(ValidContentIdeaStatuses, s)
}

// ContentRepeat says how often a piece of regular content comes back: once a
// repeating card is posted, the next one is added at Script.
type ContentRepeat string

const (
	ContentRepeatNone     ContentRepeat = "none"
	ContentRepeatWeekly   ContentRepeat = "weekly"
	ContentRepeatBiweekly ContentRepeat = "biweekly"
	ContentRepeatMonthly  ContentRepeat = "monthly"
)

// ValidContentRepeats in display order.
var ValidContentRepeats = []ContentRepeat{
	ContentRepeatNone, ContentRepeatWeekly, ContentRepeatBiweekly, ContentRepeatMonthly,
}

// ContentLinkCampaignPrefix + a card's ID is the utm_campaign of its tracked
// links (utm_source is the channel, utm_medium ContentLinkMedium): a record
// arriving with it is linked to the card (AdAttribution.ContentCardID).
const (
	ContentLinkCampaignPrefix = "post-"
	ContentLinkMedium         = "social"
)

// Content card limits, mirrored in the rules contract.
const (
	ContentMaxTitle     = 200
	ContentMaxHotReason = 300
	ContentMaxNote      = 4000
	ContentMaxScript    = 10000
	ContentMaxHooks     = 3
	ContentMaxHook      = 300
	ContentMaxCaption   = 5000
	ContentMaxURL       = 500
	ContentMaxLength    = 40
	ContentMaxAssignees = 10
	ContentMaxReason    = 300
	// ContentMaxCaptionEnding: a channel's saved caption ending (settings).
	ContentMaxCaptionEnding = 1000
)

// ContentCard is one piece of content. Soft-deleted (AuditedModel).
type ContentCard struct {
	AuditedModel
	Title  string        `gorm:"type:varchar(200);not null" json:"title"`
	Format ContentFormat `gorm:"type:varchar(16);not null;default:'reel'" json:"format"`
	Source ContentSource `gorm:"type:varchar(24);not null;default:'manual'" json:"source"`
	Stage  ContentStage  `gorm:"type:varchar(16);not null;default:'idea';index" json:"stage"`
	// IdeaStatus only means something while Stage is idea.
	IdeaStatus ContentIdeaStatus `gorm:"type:varchar(16);not null;default:'new'" json:"idea_status"`
	// HotReason: why it is worth doing now; "" = no "worth doing" mark.
	HotReason string `gorm:"type:varchar(300);not null;default:''" json:"hot_reason"`
	Note      string `gorm:"type:text;not null;default:''" json:"note"`
	// HookOptions: up to 3 opening lines; SelectedHook is the index in use.
	HookOptions  pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"hook_options"`
	SelectedHook int            `gorm:"not null;default:0" json:"selected_hook"`
	Script       string         `gorm:"type:text;not null;default:''" json:"script"`
	// FileURL + FilePublic: the finished file and the tick that anyone with
	// the link can open it; both are needed to leave production.
	FileURL    string `gorm:"type:varchar(500);not null;default:''" json:"file_url"`
	FilePublic bool   `gorm:"not null;default:false" json:"file_public"`
	Length     string `gorm:"type:varchar(40);not null;default:''" json:"length"`
	// Captions per channel; a channel without one is absent.
	Captions map[SocialChannel]string `gorm:"type:jsonb;serializer:json;not null;default:'{}'" json:"captions"`
	// DueDate is reset on every stage change (see marketing.DueDate) and can
	// be edited; nil once posted or dropped.
	DueDate        *DateOnly  `gorm:"type:date" json:"due_date"`
	StageEnteredAt time.Time  `gorm:"not null;default:now()" json:"stage_entered_at"`
	ApprovedAt     *time.Time `json:"approved_at"`
	// Repeat: how often this piece comes back; "none" again once the next
	// one has been added, so posting it a second time adds nothing.
	Repeat ContentRepeat `gorm:"type:varchar(16);not null;default:'none'" json:"repeat"`
	// DropReason: why it was dropped, told to whoever sent it in from Sales;
	// "" while it isn't dropped.
	DropReason string `gorm:"type:varchar(300);not null;default:''" json:"drop_reason"`
	// OverdueNotifiedFor is the due date the assignees were last reminded
	// about, so each due date is reminded once.
	OverdueNotifiedFor *DateOnly `gorm:"type:date" json:"-"`
	// RequestedBy: who sent the idea in from Sales (POST
	// /marketing/idea-requests); they are told when the post goes live. Nil
	// for a card Marketing added itself.
	RequestedBy *uint `gorm:"index" json:"requested_by"`
	// RelatedType/RelatedID: the Lead, Deal, ... the idea came up on ("" /
	// nil = none).
	RelatedType ActivityRelatedType `gorm:"type:varchar(16);not null;default:''" json:"related_type"`
	RelatedID   *uint               `json:"related_id"`

	// Filled by the handlers, never null.
	AssigneeIDs []uint        `gorm:"-" json:"assignee_ids"`
	Posts       []ContentPost `gorm:"-" json:"posts"`
	RelatedName string        `gorm:"-" json:"related_name"`
}

func (ContentCard) TableName() string { return "content_cards" }

func (c *ContentCard) keepNonNil() {
	if c.HookOptions == nil {
		c.HookOptions = pq.StringArray{}
	}
	if c.Captions == nil {
		c.Captions = map[SocialChannel]string{}
	}
	if c.AssigneeIDs == nil {
		c.AssigneeIDs = []uint{}
	}
	if c.Posts == nil {
		c.Posts = []ContentPost{}
	}
}

// BeforeSave keeps the list/map columns non-nil.
func (c *ContentCard) BeforeSave(*gorm.DB) error { c.keepNonNil(); return nil }

// AfterFind keeps the list/map columns non-nil.
func (c *ContentCard) AfterFind(*gorm.DB) error { c.keepNonNil(); return nil }

// ContentCardAssignee is one assignee of a card, ordered by ID (the order
// they were added); a user appears once per card.
type ContentCardAssignee struct {
	ID        uint `gorm:"primaryKey"`
	CardID    uint `gorm:"not null;uniqueIndex:idx_content_card_assignee"`
	UserID    uint `gorm:"not null;uniqueIndex:idx_content_card_assignee;index"`
	CreatedAt time.Time
}

func (ContentCardAssignee) TableName() string { return "content_card_assignees" }

// ContentPostStatus is where one channel's post stands.
type ContentPostStatus string

const (
	ContentPostScheduled ContentPostStatus = "scheduled"
	ContentPostPosted    ContentPostStatus = "posted"
	ContentPostFailed    ContentPostStatus = "failed"
	ContentPostCancelled ContentPostStatus = "cancelled"
)

// ValidContentPostStatuses in display order.
var ValidContentPostStatuses = []ContentPostStatus{
	ContentPostScheduled, ContentPostPosted, ContentPostFailed, ContentPostCancelled,
}

// ContentPost is a card's slot on one channel: one row per (card, channel),
// kept (as cancelled) when the schedule is called off.
type ContentPost struct {
	ID      uint          `gorm:"primaryKey" json:"id"`
	CardID  uint          `gorm:"not null;uniqueIndex:idx_content_post_card_channel" json:"card_id"`
	Channel SocialChannel `gorm:"type:varchar(16);not null;uniqueIndex:idx_content_post_card_channel" json:"channel"`
	// PostDate/PostTime are the planned slot in the server's local time.
	PostDate      DateOnly          `gorm:"type:date;not null;index" json:"post_date"`
	PostTime      string            `gorm:"type:varchar(5);not null" json:"post_time"`
	Status        ContentPostStatus `gorm:"type:varchar(16);not null;default:'scheduled';index" json:"status"`
	FailureReason string            `gorm:"type:varchar(300);not null;default:''" json:"failure_reason"`
	PostURL       string            `gorm:"type:varchar(500);not null;default:''" json:"post_url"`
	PostedAt      *time.Time        `json:"posted_at"`
	// RemindedSlot is the "YYYY-MM-DD HH:MM" slot someone was last told to
	// post, so each slot is reminded once and a new one again.
	RemindedSlot string    `gorm:"type:varchar(16);not null;default:''" json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`

	// Filled by the handlers. Results is the SocialPost recorded for this
	// post (nil = none yet); ResultsDue: posted a week ago and still none
	// (marketing.ResultsDueWindow).
	Results    *ContentPostResults `gorm:"-" json:"results"`
	ResultsDue bool                `gorm:"-" json:"results_due"`
}

// ContentPostResults is a posted ContentPost's numbers, kept on its
// SocialPost.
type ContentPostResults struct {
	SocialPostID uint      `json:"social_post_id"`
	Views        int64     `json:"views"`
	Reach        int64     `json:"reach"`
	Likes        int64     `json:"likes"`
	Comments     int64     `json:"comments"`
	Saves        int64     `json:"saves"`
	Shares       int64     `json:"shares"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (ContentPost) TableName() string { return "content_posts" }

// ContentStageDays: calendar days a card gets in each stage; production has
// its own number per format.
type ContentStageDays struct {
	Idea     int `json:"idea"`
	Script   int `json:"script"`
	Reel     int `json:"reel"`
	Video    int `json:"video"`
	Carousel int `json:"carousel"`
	Photo    int `json:"photo"`
	Ready    int `json:"ready"`
}

// ContentChannelSetting is a channel's default in the post scheduler.
type ContentChannelSetting struct {
	Channel SocialChannel `json:"channel"`
	// Enabled: switched on when a card is scheduled.
	Enabled bool `json:"enabled"`
	// DaysAhead and Time are the suggested slot, counted from today.
	DaysAhead int    `json:"days_ahead"`
	Time      string `json:"time"`
	// CaptionEnding closes every caption written for this channel (hashtags,
	// contact line); "{link}" in it stands for the post's tracked link.
	CaptionEnding string `json:"caption_ending"`
}

// Bounds of the marketing settings, mirrored in the rules contract.
const (
	ContentMinStageDays = 1
	ContentMaxStageDays = 60
	ContentMaxDaysAhead = 60
)

// DefaultContentStageDays and DefaultContentChannels are what a new database
// (and a settings row that was never saved) uses.
var DefaultContentStageDays = ContentStageDays{
	Idea: 2, Script: 2, Reel: 3, Video: 5, Carousel: 2, Photo: 1, Ready: 1,
}

var DefaultContentChannels = []ContentChannelSetting{
	{Channel: SocialChannelInstagram, Enabled: true, DaysAhead: 1, Time: "07:30"},
	{Channel: SocialChannelTikTok, Enabled: true, DaysAhead: 1, Time: "19:00"},
	{Channel: SocialChannelYouTube, Enabled: true, DaysAhead: 2, Time: "12:00"},
	{Channel: SocialChannelFacebook, Enabled: false, DaysAhead: 2, Time: "20:00"},
}

// MarketingSettings is the single settings row (id 1) of marketing mode. A
// database without one behaves as DefaultMarketingSettings.
type MarketingSettings struct {
	ID uint `gorm:"primaryKey" json:"-"`
	// VideoMakerID/GraphicsMakerID: who a card goes to when it enters
	// production with nobody but its creator on it (video for Reel/Video,
	// graphics for Carousel/Photo). Nil = no hand-off.
	VideoMakerID    *uint                   `json:"video_maker_id"`
	GraphicsMakerID *uint                   `json:"graphics_maker_id"`
	StageDays       ContentStageDays        `gorm:"type:jsonb;serializer:json;not null" json:"stage_days"`
	Channels        []ContentChannelSetting `gorm:"type:jsonb;serializer:json;not null" json:"channels"`
	// WebsiteURL is the page tracked links open unless another is typed in;
	// "" = not set.
	WebsiteURL string    `gorm:"type:varchar(500);not null;default:''" json:"website_url"`
	UpdatedBy  *uint     `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (MarketingSettings) TableName() string { return "marketing_settings" }

// DefaultMarketingSettings is the settings row before anyone saves one.
func DefaultMarketingSettings() MarketingSettings {
	return MarketingSettings{
		ID: 1, StageDays: DefaultContentStageDays,
		Channels: slices.Clone(DefaultContentChannels),
	}
}
