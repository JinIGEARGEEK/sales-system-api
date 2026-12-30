// Package marketing holds marketing mode's calculations (api-system-spec.md
// §7.10): what a "normal" post is, when a card is due, where a card stands
// once its posts are settled, and the one thing to do next. Pure functions,
// no database, so the rules are tested on their own.
package marketing

import (
	"math"
	"slices"
	"time"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
)

const (
	// PeriodDays: results compare the last N full days with the N before.
	PeriodDays = 7
	// PostWindowDays: how far back a channel's normal level is read from.
	PostWindowDays = 30
	// BestDayWeeks: how many weeks the best weekday is averaged over.
	BestDayWeeks = 4
	// WinningMultiple: a post (or hook) this many times normal is a winner.
	WinningMultiple = 2.0
	// SilentDays: a channel with no post for longer than this is silent.
	SilentDays = 30
	// WeeklyPostGoal: posts a week worth keeping up.
	WeeklyPostGoal = 2
	// ResultsDueDays: a posted card asks for its numbers this many days
	// after it went out, and stops asking after ResultsDueUntilDays.
	ResultsDueDays      = 7
	ResultsDueUntilDays = 60
)

// ResultsDueWindow is when a post must have gone out for its results to be
// asked for now: from <= posted_at <= to.
func ResultsDueWindow(now time.Time) (from, to time.Time) {
	return now.AddDate(0, 0, -ResultsDueUntilDays), now.AddDate(0, 0, -ResultsDueDays)
}

// ResultsDue reports whether p should ask for its numbers.
func ResultsDue(p models.ContentPost, now time.Time) bool {
	if p.Status != models.ContentPostPosted || p.PostedAt == nil || p.Results != nil {
		return false
	}
	from, to := ResultsDueWindow(now)
	return !p.PostedAt.Before(from) && !p.PostedAt.After(to)
}

// Median of values; 0 when there are none.
func Median(values []int64) float64 {
	if len(values) == 0 {
		return 0
	}
	s := slices.Clone(values)
	slices.Sort(s)
	mid := len(s) / 2
	if len(s)%2 == 1 {
		return float64(s[mid])
	}
	return float64(s[mid-1]+s[mid]) / 2
}

// TimesNormal is views as a multiple of normal, to 2 decimals; nil when
// there is no normal level to compare with.
func TimesNormal(views int64, normal float64) *float64 {
	if normal <= 0 {
		return nil
	}
	v := math.Round(float64(views)/normal*100) / 100
	return &v
}

// IsWinner reports whether times reaches WinningMultiple.
func IsWinner(times *float64) bool { return times != nil && *times >= WinningMultiple }

// StageDays is how many days a card gets in stage: production depends on
// the format, and 0 means the stage has no due date of its own.
func StageDays(stage models.ContentStage, format models.ContentFormat, d models.ContentStageDays) int {
	switch stage {
	case models.ContentStageIdea:
		return d.Idea
	case models.ContentStageScript:
		return d.Script
	case models.ContentStageReady:
		return d.Ready
	case models.ContentStageProduction:
		switch format {
		case models.ContentFormatVideo:
			return d.Video
		case models.ContentFormatCarousel:
			return d.Carousel
		case models.ContentFormatPhoto:
			return d.Photo
		}
		return d.Reel
	}
	return 0
}

// DueDate is a card's due date on entering stage: today plus the stage's
// days, or the first scheduled post's date once scheduled. Nil once posted
// or dropped: nothing is left to do.
func DueDate(stage models.ContentStage, format models.ContentFormat, d models.ContentStageDays, posts []models.ContentPost, today time.Time) *models.DateOnly {
	if stage == models.ContentStageScheduled {
		var first *models.DateOnly
		for i := range posts {
			if posts[i].Status == models.ContentPostScheduled && (first == nil || posts[i].PostDate.Time().Before(first.Time())) {
				first = &posts[i].PostDate
			}
		}
		if first == nil {
			return nil
		}
		due := *first
		return &due
	}
	n := StageDays(stage, format, d)
	if n <= 0 {
		return nil
	}
	due := models.DateOnly(today.AddDate(0, 0, n))
	return &due
}

// RepeatDue is when the script of a repeating card's next piece is due. The
// next piece should go out one period after this one did, so its script is due
// that much earlier than production and scheduling need, but never sooner than
// a script normally gets.
func RepeatDue(posted time.Time, repeat models.ContentRepeat, format models.ContentFormat, d models.ContentStageDays, today time.Time) time.Time {
	next := posted
	switch repeat {
	case models.ContentRepeatWeekly:
		next = posted.AddDate(0, 0, 7)
	case models.ContentRepeatBiweekly:
		next = posted.AddDate(0, 0, 14)
	case models.ContentRepeatMonthly:
		next = calendar.AddMonths(posted, 1)
	}
	making := StageDays(models.ContentStageProduction, format, d) + StageDays(models.ContentStageReady, format, d)
	due, soonest := next.AddDate(0, 0, -making), today.AddDate(0, 0, d.Script)
	if due.Before(soonest) {
		return soonest
	}
	return due
}

// SettledStage is where a scheduled or posted card belongs given its posts:
// scheduled while any is still to go out (or all of them failed), posted
// once at least one is out, ready when none is left.
func SettledStage(posts []models.ContentPost) models.ContentStage {
	var scheduled, posted, failed int
	for _, p := range posts {
		switch p.Status {
		case models.ContentPostScheduled:
			scheduled++
		case models.ContentPostPosted:
			posted++
		case models.ContentPostFailed:
			failed++
		}
	}
	switch {
	case scheduled > 0:
		return models.ContentStageScheduled
	case posted > 0:
		return models.ContentStagePosted
	case failed > 0:
		return models.ContentStageScheduled
	}
	return models.ContentStageReady
}

// ActionCode names the one thing to do today.
type ActionCode string

const (
	// ActionAddNumbers: there are no results to read yet.
	ActionAddNumbers ActionCode = "add_numbers"
	// ActionChannelSilent: a channel in use has had no post for a while.
	ActionChannelSilent ActionCode = "channel_silent"
	// ActionRepeatWinner: a post did far better than normal; make another.
	ActionRepeatWinner ActionCode = "repeat_winner"
	// ActionPostRegularly: nothing stands out; keep a steady pace.
	ActionPostRegularly ActionCode = "post_regularly"
)

// ActionInput is what NextAction decides from.
type ActionInput struct {
	Today time.Time
	// LastPosts: the last post date of every channel ever posted to.
	LastPosts map[models.SocialChannel]time.Time
	// HasResults: any social result is recorded.
	HasResults bool
	// BestTimes is the best recent post's multiple of normal.
	BestTimes *float64
}

// NextAction picks the action, first match wins. For ActionChannelSilent it
// also returns the channel silent the longest and for how many days.
func NextAction(in ActionInput) (code ActionCode, channel models.SocialChannel, days int) {
	if !in.HasResults && len(in.LastPosts) == 0 {
		return ActionAddNumbers, "", 0
	}
	// Display order, so a tie always names the same channel.
	for _, ch := range models.ValidSocialChannels {
		last, ok := in.LastPosts[ch]
		if !ok {
			continue
		}
		if n := int(in.Today.Sub(last).Hours() / 24); n > SilentDays && n > days {
			channel, days = ch, n
		}
	}
	if channel != "" {
		return ActionChannelSilent, channel, days
	}
	if IsWinner(in.BestTimes) {
		return ActionRepeatWinner, "", 0
	}
	return ActionPostRegularly, "", 0
}
