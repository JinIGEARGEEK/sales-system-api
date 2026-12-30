package handlers

import (
	"sort"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/contentalert"
	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Marketing mode's results (api-system-spec.md §7.10): one response behind
// the Marketing overview and Analytics pages, so both show the same figures.
// The formulas are in internal/marketing.

type insightsPeriod struct {
	From     models.DateOnly `json:"from"`
	To       models.DateOnly `json:"to"`
	PrevFrom models.DateOnly `json:"prev_from"`
	PrevTo   models.DateOnly `json:"prev_to"`
}

// insightsTotals: null when no day in the period was recorded.
type insightsTotals struct {
	Views        *int64 `json:"views"`
	Reach        *int64 `json:"reach"`
	Engagements  *int64 `json:"engagements"`
	Shares       *int64 `json:"shares"`
	NewFollowers *int64 `json:"new_followers"`
}

type insightsChannel struct {
	Channel  models.SocialChannel `json:"channel"`
	Current  insightsTotals       `json:"current"`
	Previous insightsTotals       `json:"previous"`
	// Followers: the newest recorded total; null when never recorded.
	Followers *int64 `json:"followers"`
	// Posts30d is the larger of the posts with results and the content posts
	// marked as posted, so a post in both isn't counted twice.
	Posts30d    int64            `json:"posts_30d"`
	LastPostOn  *models.DateOnly `json:"last_post_on"`
	NormalViews float64          `json:"normal_views"`
}

type insightsDay struct {
	Day models.DateOnly `json:"day"`
	// Views per channel; a channel with nothing recorded that day is absent.
	Views map[models.SocialChannel]int64 `json:"views"`
}

type insightsWeekday struct {
	// Weekday: 0 Sunday .. 6 Saturday.
	Weekday  int      `json:"weekday"`
	AvgReach *float64 `json:"avg_reach"`
}

type insightsPost struct {
	models.SocialPost
	TimesNormal *float64 `json:"times_normal"`
}

type insightsFormat struct {
	Format      models.ContentFormat `json:"format"`
	Posts       int                  `json:"posts"`
	MedianViews float64              `json:"median_views"`
	TimesNormal *float64             `json:"times_normal"`
}

type insightsAction struct {
	Code marketing.ActionCode `json:"code"`
	// Channel and Days: which channel is silent and for how long.
	Channel models.SocialChannel `json:"channel"`
	Days    int                  `json:"days"`
	// Post: the winner to repeat.
	Post *insightsPost `json:"post"`
	// PostsThisWeek: posts in the last 7 days, every channel.
	PostsThisWeek int64 `json:"posts_this_week"`
}

// insightsWork counts the content cards that need someone.
type insightsWork struct {
	NewIdeas         int64 `json:"new_ideas"`
	ScriptsToApprove int64 `json:"scripts_to_approve"`
	InProduction     int64 `json:"in_production"`
	ReadyToSchedule  int64 `json:"ready_to_schedule"`
	Scheduled        int64 `json:"scheduled"`
	Overdue          int64 `json:"overdue"`
	FailedPosts      int64 `json:"failed_posts"`
	// PostsDue: posts whose planned time has come and nobody has marked.
	PostsDue         int64 `json:"posts_due"`
	ApprovedThisWeek int64 `json:"approved_this_week"`
	// ResultsDue: posts out for a week with no numbers yet.
	ResultsDue int64 `json:"results_due"`
}

type marketingInsights struct {
	Period insightsPeriod `json:"period"`
	// Channel is the one weekdays, formats and the analytics list are about:
	// the requested one, else the one with the most views in 30 days.
	Channel     models.SocialChannel `json:"channel"`
	Channels    []insightsChannel    `json:"channels"`
	Daily       []insightsDay        `json:"daily"`
	Weekdays    []insightsWeekday    `json:"weekdays"`
	BestWeekday *int                 `json:"best_weekday"`
	// Posts of the last 30 days, every channel, most views first.
	Posts   []insightsPost   `json:"posts"`
	Formats []insightsFormat `json:"formats"`
	Action  insightsAction   `json:"action"`
	Work    insightsWork     `json:"work"`
}

func addCount(dst **int64, v int64) {
	if *dst == nil {
		*dst = new(int64)
	}
	**dst += v
}

func (t *insightsTotals) add(s models.SocialDailyStat) {
	addCount(&t.Views, s.Views)
	addCount(&t.Reach, s.Reach)
	addCount(&t.Engagements, s.Engagements)
	addCount(&t.Shares, s.Shares)
	addCount(&t.NewFollowers, s.NewFollowers)
}

// Insights godoc
// @Summary Marketing overview and analytics (Admin/Sales Manager/Marketing)
// @Description Everything the Marketing overview and Analytics pages show. period: the 7 full days before today, against the 7 before. channels: totals for both periods (null when no day was recorded), latest followers, posts in 30 days, last post date and normal_views (the median views of the channel's posts of the last 30 days). daily: views per channel for those 14 days. posts: the last 30 days' posts, most views first, with times_normal (views over their channel's normal). For channel (the query param, else the channel with the most views in 30 days, else instagram): weekdays (average daily reach over the last 4 weeks) with best_weekday, and formats (median views against normal). action: the one thing to do, first match wins: add_numbers (no results yet), channel_silent (a channel with no post for more than 30 days), repeat_winner (a post at least 2 times normal), post_regularly. work: content cards that need someone.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param channel query string false "instagram, tiktok, youtube or facebook"
// @Success 200 {object} handlers.marketingInsights
// @Failure 422 {object} map[string]interface{} "Invalid channel"
// @Router /marketing/insights [get]
func (h *SocialHandler) Insights(c *fiber.Ctx) error {
	channel := models.SocialChannel(c.Query("channel"))
	if channel != "" && !models.IsValidSocialChannel(channel) {
		return utils.ValidationError(c, "channel is invalid", map[string][]string{"channel": {"invalid"}})
	}
	out, err := buildInsights(h.DB, channel, time.Now())
	if err != nil {
		return utils.Internal(c, "Failed to load marketing results")
	}
	return utils.OK(c, out)
}

func buildInsights(db *gorm.DB, channel models.SocialChannel, now time.Time) (marketingInsights, error) {
	today := calendar.Today(now)
	back := func(days int) time.Time { return today.AddDate(0, 0, -days) }
	from, prevFrom := back(marketing.PeriodDays), back(2*marketing.PeriodDays)
	out := marketingInsights{
		Period: insightsPeriod{
			From: models.DateOnly(from), To: models.DateOnly(back(1)),
			PrevFrom: models.DateOnly(prevFrom), PrevTo: models.DateOnly(from.AddDate(0, 0, -1)),
		},
		Daily: []insightsDay{}, Weekdays: []insightsWeekday{}, Posts: []insightsPost{}, Formats: []insightsFormat{},
	}

	posts, normal, err := recentPosts(db, back(marketing.PostWindowDays))
	if err != nil {
		return out, err
	}
	out.Posts = posts
	views := map[models.SocialChannel]int64{}
	for _, p := range posts {
		views[p.Channel] += p.Views
	}
	if channel == "" {
		channel = models.SocialChannelInstagram
		for _, ch := range models.ValidSocialChannels {
			if views[ch] > views[channel] {
				channel = ch
			}
		}
	}
	out.Channel = channel
	out.Formats = formatScores(posts, channel, normal[channel])

	var stats []models.SocialDailyStat
	if err := db.Where("day >= ? AND day < ?", models.DateOnly(back(7*marketing.BestDayWeeks)), models.DateOnly(today)).
		Order("day").Find(&stats).Error; err != nil {
		return out, err
	}
	if out.Channels, err = channelSummaries(db, stats, from, prevFrom, today, normal); err != nil {
		return out, err
	}
	byDay := map[time.Time]map[models.SocialChannel]int64{}
	for _, s := range stats {
		d := s.Day.Time()
		if byDay[d] == nil {
			byDay[d] = map[models.SocialChannel]int64{}
		}
		byDay[d][s.Channel] = s.Views
	}
	for d := prevFrom; d.Before(today); d = d.AddDate(0, 0, 1) {
		day := insightsDay{Day: models.DateOnly(d), Views: byDay[d]}
		if day.Views == nil {
			day.Views = map[models.SocialChannel]int64{}
		}
		out.Daily = append(out.Daily, day)
	}
	out.Weekdays, out.BestWeekday = weekdayReach(stats, channel)

	last, hasResults, err := lastPosts(db)
	if err != nil {
		return out, err
	}
	for i := range out.Channels {
		if d, ok := last[out.Channels[i].Channel]; ok {
			only := models.DateOnly(d)
			out.Channels[i].LastPostOn = &only
		}
	}
	if err := fillAction(db, &out, last, hasResults, from, today); err != nil {
		return out, err
	}
	out.Work, err = contentWork(db, today)
	return out, err
}

// recentPosts loads the posts since a day, most views first, each against
// its own channel's normal (the median of those posts).
func recentPosts(db *gorm.DB, since time.Time) ([]insightsPost, map[models.SocialChannel]float64, error) {
	var rows []models.SocialPost
	if err := db.Where("posted_on >= ?", models.DateOnly(since)).Order("views DESC, id").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	views := map[models.SocialChannel][]int64{}
	for _, p := range rows {
		views[p.Channel] = append(views[p.Channel], p.Views)
	}
	normal := map[models.SocialChannel]float64{}
	for ch, v := range views {
		normal[ch] = marketing.Median(v)
	}
	posts := make([]insightsPost, len(rows))
	for i, p := range rows {
		posts[i] = insightsPost{SocialPost: p, TimesNormal: marketing.TimesNormal(p.Views, normal[p.Channel])}
	}
	return posts, normal, nil
}

// formatScores is each format's median views on channel, best first.
func formatScores(posts []insightsPost, channel models.SocialChannel, normal float64) []insightsFormat {
	views := map[models.ContentFormat][]int64{}
	for _, p := range posts {
		if p.Channel == channel && p.Format != "" {
			views[p.Format] = append(views[p.Format], p.Views)
		}
	}
	out := []insightsFormat{}
	for _, f := range models.ValidContentFormats {
		if len(views[f]) == 0 {
			continue
		}
		median := marketing.Median(views[f])
		out = append(out, insightsFormat{
			Format: f, Posts: len(views[f]), MedianViews: median,
			TimesNormal: marketing.TimesNormal(int64(median), normal),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].MedianViews > out[j].MedianViews })
	return out
}

func channelSummaries(db *gorm.DB, stats []models.SocialDailyStat, from, prevFrom, today time.Time, normal map[models.SocialChannel]float64) ([]insightsChannel, error) {
	type row struct {
		Channel models.SocialChannel
		N       int64
	}
	since := models.DateOnly(today.AddDate(0, 0, -marketing.PostWindowDays))
	var recorded, marked []row
	if err := db.Model(&models.SocialPost{}).Select("channel, COUNT(*) AS n").
		Where("posted_on >= ?", since).Group("channel").Scan(&recorded).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&models.ContentPost{}).Select("content_posts.channel, COUNT(*) AS n").
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ? AND content_posts.post_date >= ?", models.ContentPostPosted, since).
		Group("content_posts.channel").Scan(&marked).Error; err != nil {
		return nil, err
	}
	posts := map[models.SocialChannel]int64{}
	for _, r := range append(recorded, marked...) {
		posts[r.Channel] = max(posts[r.Channel], r.N)
	}
	var latest []models.SocialDailyStat
	if err := db.Raw(`SELECT DISTINCT ON (channel) * FROM social_daily_stats
		WHERE followers IS NOT NULL ORDER BY channel, day DESC`).Scan(&latest).Error; err != nil {
		return nil, err
	}
	followers := map[models.SocialChannel]*int64{}
	for _, s := range latest {
		followers[s.Channel] = s.Followers
	}

	out := make([]insightsChannel, len(models.ValidSocialChannels))
	for i, ch := range models.ValidSocialChannels {
		out[i] = insightsChannel{Channel: ch, Followers: followers[ch], Posts30d: posts[ch], NormalViews: normal[ch]}
		for _, s := range stats {
			d := s.Day.Time()
			switch {
			case s.Channel != ch || d.Before(prevFrom):
			case d.Before(from):
				out[i].Previous.add(s)
			default:
				out[i].Current.add(s)
			}
		}
	}
	return out, nil
}

// weekdayReach averages channel's daily reach per weekday over stats, and
// names the best one (nil without any reach).
func weekdayReach(stats []models.SocialDailyStat, channel models.SocialChannel) (days []insightsWeekday, best *int) {
	var sum [7]int64
	var n [7]int
	for _, s := range stats {
		if s.Channel == channel {
			w := int(s.Day.Time().Weekday())
			sum[w] += s.Reach
			n[w]++
		}
	}
	days = make([]insightsWeekday, 7)
	top := 0.0
	for w := range days {
		days[w].Weekday = w
		if n[w] == 0 {
			continue
		}
		avg := float64(sum[w]) / float64(n[w])
		days[w].AvgReach = &avg
		if avg > top {
			day := w
			top, best = avg, &day
		}
	}
	return days, best
}

// lastPosts is each channel's last post date, from the results and from the
// content posts marked as posted; hasResults is whether any result exists.
func lastPosts(db *gorm.DB) (last map[models.SocialChannel]time.Time, hasResults bool, err error) {
	type row struct {
		Channel models.SocialChannel
		Day     models.DateOnly
	}
	var recorded, marked []row
	if err := db.Model(&models.SocialPost{}).Select("channel, MAX(posted_on) AS day").Group("channel").Scan(&recorded).Error; err != nil {
		return nil, false, err
	}
	if err := db.Model(&models.ContentPost{}).Select("content_posts.channel, MAX(content_posts.post_date) AS day").
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ?", models.ContentPostPosted).Group("content_posts.channel").Scan(&marked).Error; err != nil {
		return nil, false, err
	}
	var stats int64
	if err := db.Model(&models.SocialDailyStat{}).Limit(1).Count(&stats).Error; err != nil {
		return nil, false, err
	}
	last = map[models.SocialChannel]time.Time{}
	for _, r := range append(recorded, marked...) {
		if d := r.Day.Time(); d.After(last[r.Channel]) {
			last[r.Channel] = d
		}
	}
	return last, len(recorded) > 0 || stats > 0, nil
}

func fillAction(db *gorm.DB, out *marketingInsights, last map[models.SocialChannel]time.Time, hasResults bool, from, today time.Time) error {
	var best *insightsPost
	for i := range out.Posts {
		p := &out.Posts[i]
		if p.TimesNormal != nil && (best == nil || *p.TimesNormal > *best.TimesNormal) {
			best = p
		}
	}
	in := marketing.ActionInput{Today: today, LastPosts: last, HasResults: hasResults}
	if best != nil {
		in.BestTimes = best.TimesNormal
	}
	a := &out.Action
	a.Code, a.Channel, a.Days = marketing.NextAction(in)
	if a.Code == marketing.ActionRepeatWinner {
		a.Post = best
	}
	var recorded, marked int64
	if err := db.Model(&models.SocialPost{}).Where("posted_on >= ?", models.DateOnly(from)).Count(&recorded).Error; err != nil {
		return err
	}
	if err := db.Model(&models.ContentPost{}).
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ? AND content_posts.post_date >= ?", models.ContentPostPosted, models.DateOnly(from)).
		Count(&marked).Error; err != nil {
		return err
	}
	a.PostsThisWeek = max(recorded, marked)
	return nil
}

func contentWork(db *gorm.DB, today time.Time) (insightsWork, error) {
	var w insightsWork
	open := []models.ContentStage{
		models.ContentStageIdea, models.ContentStageScript, models.ContentStageProduction,
		models.ContentStageReady, models.ContentStageScheduled,
	}
	err := db.Model(&models.ContentCard{}).Select(`
		COUNT(*) FILTER (WHERE stage = 'idea' AND idea_status = 'new') AS new_ideas,
		COUNT(*) FILTER (WHERE stage = 'script') AS scripts_to_approve,
		COUNT(*) FILTER (WHERE stage = 'production') AS in_production,
		COUNT(*) FILTER (WHERE stage = 'ready') AS ready_to_schedule,
		COUNT(*) FILTER (WHERE stage = 'scheduled') AS scheduled,
		COUNT(*) FILTER (WHERE stage IN ? AND due_date < ?) AS overdue,
		COUNT(*) FILTER (WHERE approved_at >= ?) AS approved_this_week`,
		open, models.DateOnly(today), time.Now().AddDate(0, 0, -marketing.PeriodDays)).Scan(&w).Error
	if err != nil {
		return w, err
	}
	err = db.Model(&models.ContentPost{}).
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ?", models.ContentPostFailed).Count(&w.FailedPosts).Error
	if err != nil {
		return w, err
	}
	now := time.Now()
	err = db.Model(&models.ContentPost{}).
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ? AND "+contentalert.SlotSQL+" <= ?", models.ContentPostScheduled, now.In(time.Local).Format(contentalert.SlotLayout)).
		Count(&w.PostsDue).Error
	if err != nil {
		return w, err
	}
	err = contentalert.ResultsDuePosts(db, now).Count(&w.ResultsDue).Error
	return w, err
}
