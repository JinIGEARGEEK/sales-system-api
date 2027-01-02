// Package rulescontract assembles the business rules the frontend mirrors
// (campaign types, lead scoring metadata, VAT, upload limits, the quote
// lifecycle, role lists...) into one versioned JSON document, read straight
// from the constants the API enforces. It is committed as
// contracts/rules.json (regenerate with `go run ./cmd/rules-contract >
// contracts/rules.json`; a test fails while it is stale) and served at
// GET /api/v1/meta/rules, so the frontend can test its copies against it
// instead of "change both together" by hand.
//
// Every value here is the code's own: add a rule by reading its constant,
// never by retyping it. Bump Version only for a breaking change of shape
// (a key removed or its type changed); adding keys keeps the version.
package rulescontract

import (
	"bytes"
	"encoding/json"

	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Version is the contract's shape version.
const Version = 1

// Rules is the document. Struct fields (not maps) at every level whose key
// order matters, so the JSON is byte-for-byte stable; the maps below are
// keyed by an open set and encoding/json sorts their keys.
type Rules struct {
	Version     int         `json:"version"`
	VATPercent  float64     `json:"vat_percent"`
	Uploads     Uploads     `json:"uploads"`
	Campaigns   Campaigns   `json:"campaigns"`
	Quotes      Quotes      `json:"quotes"`
	Roles       Roles       `json:"roles"`
	LeadScoring LeadScoring `json:"lead_scoring"`
	// LeadDisqualifyReasons: the accepted Lead disqualified_reason values,
	// in display order.
	LeadDisqualifyReasons []models.LeadDisqualifyReason `json:"lead_disqualify_reasons"`
	// Outcomes: the Deal Outcome Factors code lists (models/outcome.go).
	Outcomes Outcomes `json:"outcomes"`
	// TeamBoard: card priorities, recurrences and limits (lanes are
	// configurable: GET /team-board/lanes).
	TeamBoard TeamBoard `json:"team_board"`
	// Marketing: marketing mode's content workflow, limits and result rules.
	Marketing Marketing `json:"marketing"`
	// Scoping: the project brief, estimate, change request and case study
	// lists and limits (models/scoping.go).
	Scoping Scoping `json:"scoping"`
}

// Scoping is the software-project sales flow's fixed vocabulary.
type Scoping struct {
	WorkTypes             []models.WorkType            `json:"work_types"`
	Platforms             []models.BriefPlatform       `json:"platforms"`
	ChangeRequestStatuses []models.ChangeRequestStatus `json:"change_request_statuses"`
	EditableStatuses      []models.ChangeRequestStatus `json:"change_request_editable_statuses"`
	Limits                ScopingLimits                `json:"limits"`
}

// ScopingLimits are the sizes the scoping endpoints accept.
type ScopingLimits struct {
	BriefText          int `json:"brief_text"`
	BriefShort         int `json:"brief_short"`
	EstimateModules    int `json:"estimate_modules"`
	EstimateEfforts    int `json:"estimate_efforts"`
	EstimateName       int `json:"estimate_name"`
	EstimateNotes      int `json:"estimate_notes"`
	EstimateDays       int `json:"estimate_days"`
	EstimateBuffer     int `json:"estimate_buffer"`
	EstimateRoleName   int `json:"estimate_role_name"`
	ChangeRequestTitle int `json:"change_request_title"`
	ChangeRequestText  int `json:"change_request_text"`
	CancelReason       int `json:"cancel_reason"`
	CaseStudyTitle     int `json:"case_study_title"`
	CaseStudySummary   int `json:"case_study_summary"`
	CaseStudyResult    int `json:"case_study_result"`
}

// Marketing is marketing mode's fixed vocabulary (models/content.go,
// models/marketing_research.go) and result rules (internal/marketing).
type Marketing struct {
	Channels []models.SocialChannel `json:"channels"`
	Formats  []models.ContentFormat `json:"formats"`
	Sources  []models.ContentSource `json:"sources"`
	Stages   []models.ContentStage  `json:"stages"`
	// StageMoves: stage -> where a person may move a card (scheduled and
	// posted are entered through the schedule).
	StageMoves     map[models.ContentStage][]models.ContentStage `json:"stage_moves"`
	IdeaStatuses   []models.ContentIdeaStatus                    `json:"idea_statuses"`
	PostStatuses   []models.ContentPostStatus                    `json:"post_statuses"`
	TrendDecisions []models.TrendDecision                        `json:"trend_decisions"`
	Repeats        []models.ContentRepeat                        `json:"repeats"`
	Limits         MarketingLimits                               `json:"limits"`
	Results        MarketingResults                              `json:"results"`
	Links          MarketingLinks                                `json:"links"`
	// Defaults until someone saves PUT /marketing/settings.
	DefaultStageDays models.ContentStageDays        `json:"default_stage_days"`
	DefaultChannels  []models.ContentChannelSetting `json:"default_channels"`
}

// MarketingLimits are the content card and settings limits.
type MarketingLimits struct {
	MaxTitle     int `json:"max_title_length"`
	MaxHotReason int `json:"max_hot_reason_length"`
	MaxNote      int `json:"max_note_length"`
	MaxScript    int `json:"max_script_length"`
	MaxHooks     int `json:"max_hooks"`
	MaxHook      int `json:"max_hook_length"`
	MaxCaption   int `json:"max_caption_length"`
	MaxAssignees int `json:"max_assignees"`
	MinStageDays int `json:"min_stage_days"`
	MaxStageDays int `json:"max_stage_days"`
	MaxDaysAhead int `json:"max_days_ahead"`
	MaxReason    int `json:"max_reason_length"`
	MaxEnding    int `json:"max_caption_ending_length"`
}

// MarketingResults are the constants the results are judged by.
type MarketingResults struct {
	PeriodDays      int     `json:"period_days"`
	PostWindowDays  int     `json:"post_window_days"`
	WinningMultiple float64 `json:"winning_multiple"`
	SilentDays      int     `json:"silent_days"`
	WeeklyPostGoal  int     `json:"weekly_post_goal"`
	// A posted card asks for its numbers from ResultsDueDays after it went
	// out until ResultsDueUntilDays.
	ResultsDueDays      int `json:"results_due_days"`
	ResultsDueUntilDays int `json:"results_due_until_days"`
}

// MarketingLinks is how a content card's tracked link is tagged:
// utm_campaign = CampaignPrefix + card id, utm_medium = Medium.
type MarketingLinks struct {
	CampaignPrefix string `json:"campaign_prefix"`
	Medium         string `json:"medium"`
}

// TeamBoard is the Team Board's fixed vocabulary (models/team_board.go).
type TeamBoard struct {
	Priorities  []models.TeamBoardPriority   `json:"priorities"`
	Recurrences []models.TeamBoardRecurrence `json:"recurrences"`
	Limits      TeamBoardLimits              `json:"limits"`
}

// TeamBoardLimits are the card/lane/comment size limits.
type TeamBoardLimits struct {
	MaxAssignees      int `json:"max_assignees"`
	MaxLabels         int `json:"max_labels"`
	MaxLabelLength    int `json:"max_label_length"`
	MaxChecklistItems int `json:"max_checklist_items"`
	MaxChecklistText  int `json:"max_checklist_text_length"`
	MaxCommentLength  int `json:"max_comment_length"`
	MaxLaneName       int `json:"max_lane_name_length"`
	MaxLaneDesc       int `json:"max_lane_description_length"`
}

// Outcomes is the closure-review vocabulary, every list in display order.
type Outcomes struct {
	Reasons OutcomeReasons `json:"reasons"`
	// LostReasonMap: every lost review reason -> the Deal lost_reason it sets.
	LostReasonMap map[string]models.LostReason `json:"lost_reason_map"`
	// CompetitorReasons: lost reasons that require competitor_name.
	CompetitorReasons []string              `json:"competitor_reasons"`
	PricingReasons    OutcomePricingReasons `json:"pricing_reasons"`
	Factors           []string              `json:"factors"`
	Ratings           []string              `json:"ratings"`
	DecisionCriteria  []string              `json:"decision_criteria"`
	NoteTypes         []string              `json:"note_types"`
	MaxOtherReasons   int                   `json:"max_other_reasons"`
	MaxText           int                   `json:"max_text"`
	MaxName           int                   `json:"max_name"`
}

type OutcomeReasons struct {
	Won          []string `json:"won"`
	Lost         []string `json:"lost"`
	Qualified    []string `json:"qualified"`
	Disqualified []string `json:"disqualified"`
}

type OutcomePricingReasons struct {
	Won  []string `json:"won"`
	Lost []string `json:"lost"`
}

type Uploads struct {
	MaxFileBytes      int `json:"max_file_bytes"`
	MaxFilesPerUpload int `json:"max_files_per_upload"`
}

type Campaigns struct {
	// Types are offered for new campaigns, in display order.
	Types []models.CampaignType `json:"types"`
	// RetiredTypes are still accepted and shown on older campaigns, never
	// offered.
	RetiredTypes []models.CampaignType `json:"retired_types"`
	MaxTargets   IntRange              `json:"max_targets"`
}

type IntRange struct {
	Min     int `json:"min"`
	Max     int `json:"max"`
	Default int `json:"default"`
}

type Quotes struct {
	// Statuses a client may set (not "expired", which is derived).
	Statuses []models.QuoteStatus `json:"statuses"`
	// Transitions: stored status -> the other statuses it may move to
	// (staying put is always allowed).
	Transitions map[models.QuoteStatus][]models.QuoteStatus `json:"transitions"`
	// ExpiredTransitions: where a Sent quote past its validity date may go.
	ExpiredTransitions []models.QuoteStatus `json:"expired_transitions"`
	// LockedStatuses: content is read-only, only the status may change.
	LockedStatuses []models.QuoteStatus `json:"locked_statuses"`
}

type Roles struct {
	All                 []models.Role `json:"all"`
	SalesPipeline       []models.Role `json:"sales_pipeline"`
	TaskAssignee        []models.Role `json:"task_assignee"`
	ProductCatalog      []models.Role `json:"product_catalog"`
	ProjectClose        []models.Role `json:"project_close"`
	ProjectFieldLimited []models.Role `json:"project_field_limited"`
	AdCampaignRead      []models.Role `json:"ad_campaign_read"`
	AdCampaignWrite     []models.Role `json:"ad_campaign_write"`
	AdReport            []models.Role `json:"ad_report"`
	AttachmentUpload    []models.Role `json:"attachment_upload"`
	Marketing           []models.Role `json:"marketing"`
	MarketingContent    []models.Role `json:"marketing_content"`
}

type LeadScoring struct {
	Parts []models.LeadScoreCategory `json:"parts"`
	// Bands per band style, lowest first.
	Bands      BandStyles                             `json:"bands"`
	Defaults   ScoringDefaults                        `json:"defaults"`
	Fields     map[string]FieldSpec                   `json:"fields"`
	EventTypes map[models.LeadEventType]EventTypeSpec `json:"event_types"`
	Tracks     []models.LeadScoreTrack                `json:"tracks"`
}

type BandStyles struct {
	Stages []string `json:"stages"`
	Grades []string `json:"grades"`
}

// ScoringDefaults are the seeded model settings (Admin-editable at
// PUT /admin/lead-scoring-model; GET /leads/scoring-model has the live ones).
type ScoringDefaults struct {
	Weights         map[models.LeadScoreCategory]int `json:"weights"`
	FullPoints      map[models.LeadScoreCategory]int `json:"full_points"`
	RecencyTiers    models.RecencyTiers              `json:"recency_tiers"`
	DecayPercent    int                              `json:"decay_percent"`
	DecayPeriodDays int                              `json:"decay_period_days"`
	BandStyle       string                           `json:"band_style"`
	// Lower bound of each band but the lowest, by band name.
	StageThresholds map[string]int `json:"stage_thresholds"`
	GradeThresholds map[string]int `json:"grade_thresholds"`
}

type FieldSpec struct {
	Categories      []models.LeadScoreCategory `json:"categories"`
	NeedsMatchValue bool                       `json:"needs_match_value"`
	Threshold       models.ThresholdKind       `json:"threshold"`
	MinThreshold    int                        `json:"min_threshold"`
	ActivityType    models.ActivityType        `json:"activity_type"`
	DefaultTrack    models.LeadScoreTrack      `json:"default_track"`
}

type EventTypeSpec struct {
	Track    models.LeadScoreTrack `json:"track"`
	Negative bool                  `json:"negative"`
}

// Build assembles the document from the live constants.
func Build() Rules {
	return Rules{
		Version:    Version,
		VATPercent: utils.VATPercent,
		Uploads: Uploads{
			MaxFileBytes:      utils.MaxUploadSize,
			MaxFilesPerUpload: utils.MaxFilesPerUpload,
		},
		Campaigns: Campaigns{
			Types:        append([]models.CampaignType{}, models.ValidCampaignTypes...),
			RetiredTypes: retiredCampaignTypes(),
			MaxTargets: IntRange{
				Min:     models.MinCampaignTargetsLimit,
				Max:     models.MaxCampaignTargetsLimit,
				Default: models.DefaultAppSettings.CampaignMaxTargets,
			},
		},
		Quotes: quoteRules(),
		Roles: Roles{
			All:                 models.ValidRoles,
			SalesPipeline:       models.SalesPipelineRoles,
			TaskAssignee:        models.TaskAssigneeRoles,
			ProductCatalog:      models.ProductCatalogRoles,
			ProjectClose:        models.ProjectCloseRoles,
			ProjectFieldLimited: models.ProjectFieldLimitedRoles,
			AdCampaignRead:      models.AdCampaignReadRoles,
			AdCampaignWrite:     models.AdCampaignWriteRoles,
			AdReport:            models.AdReportRoles,
			AttachmentUpload:    models.AttachmentUploadRoles,
			Marketing:           models.MarketingRoles,
			MarketingContent:    models.MarketingContentRoles,
		},
		LeadScoring:           leadScoring(),
		LeadDisqualifyReasons: append([]models.LeadDisqualifyReason{}, models.ValidLeadDisqualifyReasons...),
		Outcomes:              outcomeRules(),
		TeamBoard: TeamBoard{
			Priorities:  append([]models.TeamBoardPriority{}, models.ValidTeamBoardPriorities...),
			Recurrences: append([]models.TeamBoardRecurrence{}, models.ValidTeamBoardRecurrences...),
			Limits: TeamBoardLimits{
				MaxAssignees: models.TeamBoardMaxAssignees, MaxLabels: models.TeamBoardMaxLabels, MaxLabelLength: models.TeamBoardMaxLabelLen,
				MaxChecklistItems: models.TeamBoardMaxChecklistItems, MaxChecklistText: models.TeamBoardMaxChecklistText,
				MaxCommentLength: models.TeamBoardMaxCommentLen,
				MaxLaneName:      models.TeamBoardMaxLaneName, MaxLaneDesc: models.TeamBoardMaxLaneDesc,
			},
		},
		Marketing: marketingRules(),
		Scoping: Scoping{
			WorkTypes:             models.ValidWorkTypes,
			Platforms:             models.ValidBriefPlatforms,
			ChangeRequestStatuses: models.ValidChangeRequestStatuses,
			EditableStatuses:      models.ChangeRequestEditableStatuses,
			Limits: ScopingLimits{
				BriefText: models.BriefMaxText, BriefShort: models.BriefMaxShort,
				EstimateModules: models.EstimateMaxModules, EstimateEfforts: models.EstimateMaxEfforts,
				EstimateName: models.EstimateMaxName, EstimateNotes: models.EstimateMaxNotes,
				EstimateDays: models.EstimateMaxDays, EstimateBuffer: models.EstimateMaxBuffer,
				EstimateRoleName:   models.EstimateRoleMaxName,
				ChangeRequestTitle: models.ChangeRequestMaxTitle, ChangeRequestText: models.ChangeRequestMaxText,
				CancelReason:   models.ChangeRequestMaxReason,
				CaseStudyTitle: models.CaseStudyMaxTitle, CaseStudySummary: models.CaseStudyMaxSummary, CaseStudyResult: models.CaseStudyMaxResult,
			},
		},
	}
}

func marketingRules() Marketing {
	return Marketing{
		Channels:       models.ValidSocialChannels,
		Formats:        models.ValidContentFormats,
		Sources:        models.ValidContentSources,
		Stages:         models.ValidContentStages,
		StageMoves:     models.ContentStageMoves,
		IdeaStatuses:   models.ValidContentIdeaStatuses,
		PostStatuses:   models.ValidContentPostStatuses,
		TrendDecisions: models.ValidTrendDecisions,
		Repeats:        models.ValidContentRepeats,
		Limits: MarketingLimits{
			MaxTitle: models.ContentMaxTitle, MaxHotReason: models.ContentMaxHotReason, MaxNote: models.ContentMaxNote,
			MaxScript: models.ContentMaxScript, MaxHooks: models.ContentMaxHooks, MaxHook: models.ContentMaxHook,
			MaxCaption: models.ContentMaxCaption, MaxAssignees: models.ContentMaxAssignees,
			MinStageDays: models.ContentMinStageDays, MaxStageDays: models.ContentMaxStageDays, MaxDaysAhead: models.ContentMaxDaysAhead,
			MaxReason: models.ContentMaxReason, MaxEnding: models.ContentMaxCaptionEnding,
		},
		Results: MarketingResults{
			PeriodDays: marketing.PeriodDays, PostWindowDays: marketing.PostWindowDays,
			WinningMultiple: marketing.WinningMultiple, SilentDays: marketing.SilentDays, WeeklyPostGoal: marketing.WeeklyPostGoal,
			ResultsDueDays: marketing.ResultsDueDays, ResultsDueUntilDays: marketing.ResultsDueUntilDays,
		},
		Links:            MarketingLinks{CampaignPrefix: models.ContentLinkCampaignPrefix, Medium: models.ContentLinkMedium},
		DefaultStageDays: models.DefaultContentStageDays,
		DefaultChannels:  models.DefaultContentChannels,
	}
}

// outcomeRules reads the closure-review lists; the lost-reason map is asked
// of models.LostReasonForOutcome for every lost reason.
func outcomeRules() Outcomes {
	lostMap := make(map[string]models.LostReason, len(models.OutcomeLostReasons))
	for _, r := range models.OutcomeLostReasons {
		lostMap[r] = models.LostReasonForOutcome(r)
	}
	return Outcomes{
		Reasons: OutcomeReasons{
			Won:          models.OutcomeReasonsFor(models.OutcomeResultWon),
			Lost:         models.OutcomeReasonsFor(models.OutcomeResultLost),
			Qualified:    models.OutcomeReasonsFor(models.OutcomeResultQualified),
			Disqualified: models.OutcomeReasonsFor(models.OutcomeResultDisqualified),
		},
		LostReasonMap:     lostMap,
		CompetitorReasons: models.OutcomeCompetitorReasons,
		PricingReasons: OutcomePricingReasons{
			Won:  models.OutcomeWonPricingReasons,
			Lost: models.OutcomeLostPricingReasons,
		},
		Factors:          models.OutcomeFactorKeys,
		Ratings:          models.OutcomeRatings,
		DecisionCriteria: models.OutcomeDecisionCriteria,
		NoteTypes:        models.OutcomeNoteTypes,
		MaxOtherReasons:  models.MaxOutcomeOtherReasons,
		MaxText:          models.MaxOutcomeText,
		MaxName:          models.MaxOutcomeName,
	}
}

// JSON is Build() as indented JSON with a trailing newline: the exact
// bytes of contracts/rules.json.
func JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(Build()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// retiredCampaignTypes: accepted (IsValidCampaignType) but not offered.
func retiredCampaignTypes() []models.CampaignType {
	out := []models.CampaignType{}
	for _, t := range []models.CampaignType{models.CampaignTypeNewChannel} {
		if models.IsValidCampaignType(t) && !containsType(models.ValidCampaignTypes, t) {
			out = append(out, t)
		}
	}
	return out
}

func containsType(list []models.CampaignType, t models.CampaignType) bool {
	for _, v := range list {
		if v == t {
			return true
		}
	}
	return false
}

// quoteRules asks models.CanTransitionQuoteStatus about every pair, so the
// table is the one Update enforces.
func quoteRules() Quotes {
	statuses := models.ValidQuoteStatuses
	q := Quotes{
		Statuses:           append([]models.QuoteStatus{}, statuses...),
		Transitions:        map[models.QuoteStatus][]models.QuoteStatus{},
		ExpiredTransitions: []models.QuoteStatus{},
		LockedStatuses:     []models.QuoteStatus{},
	}
	for _, from := range statuses {
		moves := []models.QuoteStatus{}
		for _, to := range statuses {
			if to != from && models.CanTransitionQuoteStatus(from, from, to) {
				moves = append(moves, to)
			}
		}
		q.Transitions[from] = moves
		if (&models.Quote{Status: from}).IsLocked() {
			q.LockedStatuses = append(q.LockedStatuses, from)
		}
	}
	for _, to := range statuses {
		if to != models.QuoteStatusSent && models.CanTransitionQuoteStatus(models.QuoteStatusSent, models.QuoteStatusExpired, to) {
			q.ExpiredTransitions = append(q.ExpiredTransitions, to)
		}
	}
	return q
}

func leadScoring() LeadScoring {
	s := models.DefaultAppSettings
	m := scoring.ModelFrom(nil, s)

	fields := make(map[string]FieldSpec, len(models.LeadScoringFields))
	for name, f := range models.LeadScoringFields {
		fields[name] = FieldSpec{
			Categories:      f.Categories,
			NeedsMatchValue: f.NeedsMatchValue,
			Threshold:       f.Threshold,
			MinThreshold:    f.MinThreshold,
			ActivityType:    f.ActivityType,
			DefaultTrack:    f.DefaultTrack,
		}
	}
	events := make(map[models.LeadEventType]EventTypeSpec, len(models.LeadEventTypes))
	for name, e := range models.LeadEventTypes {
		events[name] = EventTypeSpec{Track: e.Track, Negative: e.Negative}
	}

	stages, stageThresholds := bandsOf(m, models.BandStyleStages)
	grades, gradeThresholds := bandsOf(m, models.BandStyleGrades)
	return LeadScoring{
		Parts:  []models.LeadScoreCategory{models.LeadScoreFit, models.LeadScoreBehavior, models.LeadScoreIntent, models.LeadScoreRecency},
		Bands:  BandStyles{Stages: stages, Grades: grades},
		Tracks: []models.LeadScoreTrack{models.LeadScoreTrackNone, models.LeadScoreTrackMarketing, models.LeadScoreTrackSales},
		Defaults: ScoringDefaults{
			Weights:         m.Weights,
			FullPoints:      m.FullPoints,
			RecencyTiers:    m.RecencyTiers,
			DecayPercent:    m.DecayPercent,
			DecayPeriodDays: m.DecayPeriodDays,
			BandStyle:       m.BandStyle,
			StageThresholds: stageThresholds,
			GradeThresholds: gradeThresholds,
		},
		Fields:     fields,
		EventTypes: events,
	}
}

// bandsOf walks scores 0–100 through scoring.BandFor under one band style:
// the bands in ascending order and the score each starts at (the lowest
// band, which starts at 0, has no threshold).
func bandsOf(m scoring.Model, style string) ([]string, map[string]int) {
	m.BandStyle = style
	bands := []string{}
	starts := map[string]int{}
	for total := 0; total <= 100; total++ {
		b := scoring.BandFor(m, total)
		if len(bands) == 0 || bands[len(bands)-1] != b {
			bands = append(bands, b)
			if total > 0 {
				starts[b] = total
			}
		}
	}
	return bands, starts
}
