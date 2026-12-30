package marketing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestMedian(t *testing.T) {
	assert.Equal(t, 0.0, Median(nil))
	assert.Equal(t, 7.0, Median([]int64{7}))
	assert.Equal(t, 5.0, Median([]int64{9, 1, 5}))
	assert.Equal(t, 3.5, Median([]int64{4, 100, 3, 1}))
	in := []int64{3, 1, 2}
	Median(in)
	assert.Equal(t, []int64{3, 1, 2}, in, "the input is not reordered")
}

func TestTimesNormal(t *testing.T) {
	assert.Nil(t, TimesNormal(100, 0), "no normal level")
	require.NotNil(t, TimesNormal(460, 100))
	assert.Equal(t, 4.6, *TimesNormal(460, 100))
	assert.Equal(t, 0.33, *TimesNormal(1, 3))
	assert.True(t, IsWinner(TimesNormal(200, 100)))
	assert.False(t, IsWinner(TimesNormal(199, 100)))
	assert.False(t, IsWinner(nil))
}

func TestDueDate(t *testing.T) {
	d := models.DefaultContentStageDays
	today := day("2026-12-30")
	for _, tc := range []struct {
		stage  models.ContentStage
		format models.ContentFormat
		want   string
	}{
		{models.ContentStageIdea, models.ContentFormatReel, "2027-01-01"},
		{models.ContentStageScript, models.ContentFormatPhoto, "2027-01-01"},
		{models.ContentStageProduction, models.ContentFormatReel, "2027-01-02"},
		{models.ContentStageProduction, models.ContentFormatVideo, "2027-01-04"},
		{models.ContentStageProduction, models.ContentFormatCarousel, "2027-01-01"},
		{models.ContentStageProduction, models.ContentFormatPhoto, "2026-12-31"},
		{models.ContentStageReady, models.ContentFormatVideo, "2026-12-31"},
	} {
		got := DueDate(tc.stage, tc.format, d, nil, today)
		require.NotNil(t, got, tc.stage)
		assert.Equal(t, tc.want, got.Time().Format("2006-01-02"), "%s %s", tc.stage, tc.format)
	}
	assert.Nil(t, DueDate(models.ContentStagePosted, models.ContentFormatReel, d, nil, today))
	assert.Nil(t, DueDate(models.ContentStageDropped, models.ContentFormatReel, d, nil, today))

	posts := []models.ContentPost{
		{Status: models.ContentPostPosted, PostDate: models.DateOnly(day("2026-12-28"))},
		{Status: models.ContentPostScheduled, PostDate: models.DateOnly(day("2027-01-05"))},
		{Status: models.ContentPostScheduled, PostDate: models.DateOnly(day("2027-01-03"))},
	}
	got := DueDate(models.ContentStageScheduled, models.ContentFormatReel, d, posts, today)
	require.NotNil(t, got)
	assert.Equal(t, "2027-01-03", got.Time().Format("2006-01-02"), "the first post still to go out")
}

func TestSettledStage(t *testing.T) {
	posts := func(statuses ...models.ContentPostStatus) []models.ContentPost {
		out := make([]models.ContentPost, len(statuses))
		for i, s := range statuses {
			out[i].Status = s
		}
		return out
	}
	const (
		s = models.ContentPostScheduled
		p = models.ContentPostPosted
		f = models.ContentPostFailed
		x = models.ContentPostCancelled
	)
	assert.Equal(t, models.ContentStageReady, SettledStage(nil))
	assert.Equal(t, models.ContentStageReady, SettledStage(posts(x, x)))
	assert.Equal(t, models.ContentStageScheduled, SettledStage(posts(p, s)))
	assert.Equal(t, models.ContentStagePosted, SettledStage(posts(p, x)))
	assert.Equal(t, models.ContentStagePosted, SettledStage(posts(p, f)), "one is out, the other can be retried")
	assert.Equal(t, models.ContentStageScheduled, SettledStage(posts(f)), "nothing is out yet")
}

func TestNextAction(t *testing.T) {
	today := day("2026-12-30")
	times := func(v float64) *float64 { return &v }

	code, _, _ := NextAction(ActionInput{Today: today})
	assert.Equal(t, ActionAddNumbers, code)

	last := map[models.SocialChannel]time.Time{
		models.SocialChannelInstagram: day("2026-12-29"),
		models.SocialChannelTikTok:    day("2026-11-20"),
		models.SocialChannelFacebook:  day("2026-11-01"),
	}
	code, ch, days := NextAction(ActionInput{Today: today, LastPosts: last, HasResults: true, BestTimes: times(9)})
	assert.Equal(t, ActionChannelSilent, code, "a silent channel comes first")
	assert.Equal(t, models.SocialChannelFacebook, ch, "the one silent the longest")
	assert.Equal(t, 59, days)

	last = map[models.SocialChannel]time.Time{models.SocialChannelTikTok: day("2026-11-30")}
	code, _, _ = NextAction(ActionInput{Today: today, LastPosts: last, HasResults: true, BestTimes: times(2)})
	assert.Equal(t, ActionRepeatWinner, code, "exactly 30 days is not silent yet")

	code, _, _ = NextAction(ActionInput{Today: today, LastPosts: last, HasResults: true, BestTimes: times(1.9)})
	assert.Equal(t, ActionPostRegularly, code)
	code, _, _ = NextAction(ActionInput{Today: today, HasResults: true})
	assert.Equal(t, ActionPostRegularly, code)
}

func TestRepeatDue(t *testing.T) {
	d := models.DefaultContentStageDays
	for _, tc := range []struct {
		posted string
		repeat models.ContentRepeat
		format models.ContentFormat
		today  string
		want   string
	}{
		{"2026-12-30", models.ContentRepeatWeekly, models.ContentFormatReel, "2026-12-30", "2027-01-02"},
		{"2026-12-30", models.ContentRepeatBiweekly, models.ContentFormatVideo, "2026-12-30", "2027-01-07"},
		// 31 January + a month is 28 February.
		{"2027-01-31", models.ContentRepeatMonthly, models.ContentFormatPhoto, "2027-01-31", "2027-02-26"},
		// Marked late: still two days for the script.
		{"2026-12-20", models.ContentRepeatWeekly, models.ContentFormatVideo, "2026-12-30", "2027-01-01"},
	} {
		got := RepeatDue(day(tc.posted), tc.repeat, tc.format, d, day(tc.today))
		assert.Equal(t, tc.want, got.Format("2006-01-02"), "%s %s", tc.posted, tc.repeat)
	}
}
