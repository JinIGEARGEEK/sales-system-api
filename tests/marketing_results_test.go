package apitests

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

type mktImport struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Skipped []struct {
		Row    int    `json:"row"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

func TestMarketing_SocialPosts(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	const path = "/api/v1/marketing/social-posts"

	var post models.SocialPost
	status, _ := e.send(u, http.MethodPost, path, map[string]interface{}{"channel": "instagram", "title": "Hello", "posted_on": "2026-12-01", "views": 100}, &post)
	require.Equal(t, http.StatusCreated, status)
	status, errBody := e.send(u, http.MethodPost, path, map[string]interface{}{"channel": "instagram", "title": "hello", "posted_on": "2026-12-01"}, nil)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, []string{"duplicate"}, errBody.Error.Fields["title"])
	status, _ = e.send(u, http.MethodPost, path, map[string]interface{}{"channel": "tiktok", "title": "Hello", "posted_on": "2026-12-01"}, nil)
	assert.Equal(t, http.StatusCreated, status, "the same line on another channel is another post")
	status, errBody = e.send(u, http.MethodPost, path, map[string]interface{}{"views": -1}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	for _, f := range []string{"channel", "title", "posted_on", "views"} {
		assert.Contains(t, errBody.Error.Fields, f)
	}
	one := fmt.Sprintf("%s/%d", path, post.ID)
	status, _ = e.send(u, http.MethodPatch, one, map[string]interface{}{"saves": 7}, &post)
	require.Equal(t, http.StatusOK, status)
	assert.EqualValues(t, 7, post.Saves)
	assert.EqualValues(t, 100, post.Views, "keys not sent are kept")

	// Import: updates what it knows, skips what it can't read.
	rows := []map[string]interface{}{
		{"title": "Hello\nsecond line", "date": "2026-12-01", "views": "1,250", "shares": 3},
		{"title": "With a link", "date": "2026-12-02T08:00:00", "url": "https://www.instagram.com/p/abc/", "format": "Reel", "views": 10},
		{"title": "With a link, renamed", "date": "2026-12-02", "url": "https://www.instagram.com/p/abc", "views": 20},
		{"title": " ", "date": "2026-12-02"},
		{"title": "Bad day", "date": "yesterday"},
		{"title": "Bad number", "date": "2026-12-03", "views": "many"},
	}
	var result mktImport
	status, _ = e.send(u, http.MethodPost, path+"/import", map[string]interface{}{"channel": "instagram", "rows": rows}, &result)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, 1, result.Created)
	assert.Equal(t, 2, result.Updated)
	require.Len(t, result.Skipped, 3)
	assert.Equal(t, "missing_title", result.Skipped[0].Reason)
	assert.Equal(t, 5, result.Skipped[1].Row)
	assert.Equal(t, "invalid_number", result.Skipped[2].Reason)

	var list []models.SocialPost
	_, _ = e.send(u, http.MethodGet, path+"?channel=instagram&sort=-views", nil, &list)
	require.Len(t, list, 2)
	assert.EqualValues(t, 1250, list[0].Views)
	assert.EqualValues(t, 7, list[0].Saves, "a column the export lacks is kept")
	assert.Equal(t, "Hello", list[0].Title)
	assert.Equal(t, "With a link, renamed", list[1].Title)
	assert.Equal(t, models.ContentFormatReel, list[1].Format)

	status, errBody = e.send(u, http.MethodPost, path+"/import", map[string]interface{}{"channel": "line", "rows": []string{}}, nil)
	assert.NotEqual(t, http.StatusOK, status)
	_ = errBody
	status, _ = e.send(u, http.MethodDelete, one, nil, nil)
	assert.Equal(t, http.StatusNoContent, status)
}

func TestMarketing_SocialStats(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	const path = "/api/v1/marketing/social-stats"
	day := inDays(-1)

	var row models.SocialDailyStat
	status, _ := e.send(u, http.MethodPut, path, map[string]interface{}{"channel": "tiktok", "day": day, "views": 50, "followers": 900}, &row)
	require.Equal(t, http.StatusOK, status)
	status, _ = e.send(u, http.MethodPut, path, map[string]interface{}{"channel": "tiktok", "day": day, "reach": 40}, &row)
	require.Equal(t, http.StatusOK, status)
	assert.EqualValues(t, 50, row.Views, "the same day keeps the other numbers")
	require.NotNil(t, row.Followers)
	status, errBody := e.send(u, http.MethodPut, path, map[string]interface{}{"channel": "tiktok", "day": inDays(2)}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"in_future"}, errBody.Error.Fields["day"])

	var result mktImport
	rows := []map[string]interface{}{
		{"date": day, "views": 75, "followers": ""},
		{"date": inDays(-2), "views": 10},
		{"date": inDays(3), "views": 10},
	}
	status, _ = e.send(u, http.MethodPost, path+"/import", map[string]interface{}{"channel": "tiktok", "rows": rows}, &result)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, 1, result.Created)
	assert.Equal(t, 1, result.Updated)
	require.Len(t, result.Skipped, 1)
	var list []models.SocialDailyStat
	_, _ = e.send(u, http.MethodGet, path+"?channel=tiktok", nil, &list)
	require.Len(t, list, 2)
	assert.EqualValues(t, 75, list[0].Views)
	require.NotNil(t, list[0].Followers)
	assert.EqualValues(t, 900, *list[0].Followers, "an empty cell keeps the stored number")
	status, _ = e.send(u, http.MethodDelete, fmt.Sprintf("%s/%d", path, list[0].ID), nil, nil)
	assert.Equal(t, http.StatusNoContent, status)
}

type mktInsights struct {
	Period struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"period"`
	Channel  string `json:"channel"`
	Channels []struct {
		Channel string `json:"channel"`
		Current struct {
			Views *int64 `json:"views"`
		} `json:"current"`
		Previous struct {
			Views *int64 `json:"views"`
		} `json:"previous"`
		Followers   *int64  `json:"followers"`
		Posts30d    int64   `json:"posts_30d"`
		LastPostOn  *string `json:"last_post_on"`
		NormalViews float64 `json:"normal_views"`
	} `json:"channels"`
	Daily []struct {
		Day   string           `json:"day"`
		Views map[string]int64 `json:"views"`
	} `json:"daily"`
	Weekdays    []struct{ AvgReach *float64 } `json:"weekdays"`
	BestWeekday *int                          `json:"best_weekday"`
	Posts       []struct {
		Title       string   `json:"title"`
		TimesNormal *float64 `json:"times_normal"`
	} `json:"posts"`
	Formats []struct {
		Format      string   `json:"format"`
		TimesNormal *float64 `json:"times_normal"`
	} `json:"formats"`
	Action struct {
		Code    string `json:"code"`
		Channel string `json:"channel"`
		Days    int    `json:"days"`
		Post    *struct {
			Title string `json:"title"`
		} `json:"post"`
		PostsThisWeek int64 `json:"posts_this_week"`
	} `json:"action"`
	Work map[string]int64 `json:"work"`
}

func TestMarketing_Insights(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	get := func(q string) (in mktInsights) {
		status, _ := e.send(u, http.MethodGet, "/api/v1/marketing/insights"+q, nil, &in)
		require.Equal(t, http.StatusOK, status)
		return in
	}
	empty := get("")
	assert.Equal(t, "add_numbers", empty.Action.Code)
	assert.Equal(t, "instagram", empty.Channel)
	require.Len(t, empty.Channels, 4)
	assert.Nil(t, empty.Channels[0].Current.Views, "nothing recorded is null, not 0")
	assert.Len(t, empty.Daily, 14)
	assert.Len(t, empty.Weekdays, 7)
	assert.Nil(t, empty.BestWeekday)
	assert.Equal(t, inDays(-7), empty.Period.From)
	assert.Equal(t, inDays(-1), empty.Period.To)

	date := func(n int) models.DateOnly {
		d, err := time.Parse("2006-01-02", inDays(n))
		require.NoError(t, err)
		return models.DateOnly(d)
	}
	followers := int64(5000)
	require.NoError(t, e.db.Create(&[]models.SocialDailyStat{
		{Channel: "facebook", Day: date(0), Views: 999, Reach: 9999},
		{Channel: "facebook", Day: date(-1), Views: 30, Reach: 300, Followers: &followers},
		{Channel: "facebook", Day: date(-7), Views: 20, Reach: 100},
		{Channel: "facebook", Day: date(-8), Views: 25, Reach: 100},
		{Channel: "facebook", Day: date(-15), Views: 500, Reach: 100},
	}).Error)
	post := func(ch, title, format string, n int, views int64) models.SocialPost {
		return models.SocialPost{Channel: models.SocialChannel(ch), Title: title, Format: models.ContentFormat(format), PostedOn: date(n), Views: views, MatchKey: ch + title}
	}
	require.NoError(t, e.db.Create(&[]models.SocialPost{
		post("facebook", "Winner", "reel", -3, 460), post("facebook", "Usual", "photo", -9, 100),
		post("facebook", "Weak", "photo", -10, 40), post("instagram", "Only one", "reel", -2, 9),
		post("facebook", "Too old to count", "reel", -45, 90000),
	}).Error)

	in := get("")
	assert.Equal(t, "facebook", in.Channel, "the channel with the most views")
	fb := in.Channels[3]
	require.NotNil(t, fb.Current.Views)
	assert.EqualValues(t, 50, *fb.Current.Views, "today is not a full day yet")
	require.NotNil(t, fb.Previous.Views)
	assert.EqualValues(t, 25, *fb.Previous.Views)
	assert.EqualValues(t, 5000, *fb.Followers)
	assert.EqualValues(t, 3, fb.Posts30d)
	assert.Equal(t, 100.0, fb.NormalViews)
	require.NotNil(t, fb.LastPostOn)
	assert.Equal(t, inDays(-3), *fb.LastPostOn)
	require.NotNil(t, in.BestWeekday)
	assert.Equal(t, int(date(-1).Time().Weekday()), *in.BestWeekday)
	require.Len(t, in.Posts, 4)
	assert.Equal(t, "Winner", in.Posts[0].Title)
	assert.Equal(t, 4.6, *in.Posts[0].TimesNormal)
	require.Len(t, in.Formats, 2)
	assert.Equal(t, "reel", in.Formats[0].Format)
	assert.Equal(t, 0.7, *in.Formats[1].TimesNormal)
	assert.Equal(t, "repeat_winner", in.Action.Code)
	require.NotNil(t, in.Action.Post)
	assert.Equal(t, "Winner", in.Action.Post.Title)
	assert.EqualValues(t, 2, in.Action.PostsThisWeek)
	assert.Equal(t, "instagram", get("?channel=instagram").Channel)
	status, _ := e.send(u, http.MethodGet, "/api/v1/marketing/insights?channel=line", nil, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)

	silent := post("tiktok", "Long ago", "reel", -50, 5)
	require.NoError(t, e.db.Create(&silent).Error)
	in = get("")
	assert.Equal(t, "channel_silent", in.Action.Code)
	assert.Equal(t, "tiktok", in.Action.Channel)
	assert.Equal(t, 50, in.Action.Days)

	// Content work and a post marked by hand.
	card := e.ready(u, "Marked")
	_, _ = e.send(u, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, card.ID),
		map[string]interface{}{"posts": []map[string]string{{"channel": "tiktok", "post_date": inDays(1), "post_time": "10:00"}}}, &card)
	_, _ = e.send(u, http.MethodPatch, fmt.Sprintf("/api/v1/marketing/posts/%d", card.post("tiktok").ID), map[string]interface{}{"status": "posted"}, nil)
	late := e.card(u, map[string]interface{}{"title": "Late", "due_date": inDays(-1)})
	assert.NotZero(t, late.ID)
	in = get("")
	assert.EqualValues(t, 1, in.Channels[1].Posts30d, "marked as posted counts before its results are in")
	assert.Equal(t, "repeat_winner", in.Action.Code, "tiktok is no longer silent")
	assert.EqualValues(t, 1, in.Work["new_ideas"])
	assert.EqualValues(t, 1, in.Work["overdue"])
	assert.EqualValues(t, 1, in.Work["approved_this_week"])
	assert.EqualValues(t, 0, in.Work["failed_posts"])
}

func TestMarketing_Research(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	const competitors, trends, hooks = "/api/v1/marketing/competitors", "/api/v1/marketing/trends", "/api/v1/marketing/hooks"

	var rival models.MarketingCompetitor
	status, _ := e.send(u, http.MethodPost, competitors, map[string]interface{}{"name": "Rival", "channel": "instagram", "followers": 1000, "checked_on": inDays(-9)}, &rival)
	require.Equal(t, http.StatusCreated, status)
	assert.Nil(t, rival.FollowersChange, "nothing to compare with yet")
	one := fmt.Sprintf("%s/%d", competitors, rival.ID)
	status, _ = e.send(u, http.MethodPatch, one, map[string]interface{}{"followers": 1100, "checked_on": inDays(-4)}, &rival)
	require.Equal(t, http.StatusOK, status)
	assert.Nil(t, rival.FollowersChange, "5 days apart is not a week")
	status, _ = e.send(u, http.MethodPatch, one, map[string]interface{}{"followers": 1250}, &rival)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, rival.CheckedOn)
	assert.Equal(t, inDays(0), rival.CheckedOn.Time().Format("2006-01-02"), "a new count is dated today")
	require.NotNil(t, rival.FollowersChange)
	assert.EqualValues(t, 250, *rival.FollowersChange)
	status, errBody := e.send(u, http.MethodPost, competitors, map[string]interface{}{"url": "ftp://x"}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	for _, f := range []string{"name", "channel", "url"} {
		assert.Contains(t, errBody.Error.Fields, f)
	}

	var trend models.MarketingTrend
	status, _ = e.send(u, http.MethodPost, trends, map[string]interface{}{"title": "New tax rule", "category": "Tax"}, &trend)
	require.Equal(t, http.StatusCreated, status)
	assert.Equal(t, models.TrendUndecided, trend.Decision)
	card := e.card(u, map[string]interface{}{"title": "Explain the tax rule", "source": "trend", "trend_id": trend.ID})
	var list []models.MarketingTrend
	_, _ = e.send(u, http.MethodGet, trends+"?decision=use", nil, &list)
	require.Len(t, list, 1, "making an idea from it uses it")
	require.NotNil(t, list[0].ContentCardID)
	assert.Equal(t, card.ID, *list[0].ContentCardID)
	_, _ = e.send(u, http.MethodGet, trends+"?q=nothing", nil, &list)
	assert.Empty(t, list)
	status, _ = e.send(u, http.MethodDelete, fmt.Sprintf("%s/%d", trends, trend.ID), nil, nil)
	assert.Equal(t, http.StatusNoContent, status)

	var hook models.MarketingHook
	status, _ = e.send(u, http.MethodPost, hooks, map[string]interface{}{"text": "Stop doing this", "channel": "instagram", "views": 90, "competitor_id": rival.ID}, &hook)
	require.Equal(t, http.StatusCreated, status)
	status, errBody = e.send(u, http.MethodPost, hooks, map[string]interface{}{"text": "stop DOING this"}, nil)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, []string{"duplicate"}, errBody.Error.Fields["text"])
	for i, views := range []int64{100, 100, 250} {
		_, _ = e.send(u, http.MethodPost, "/api/v1/marketing/social-posts", map[string]interface{}{"channel": "tiktok", "title": fmt.Sprintf("Line %d", i), "posted_on": inDays(-100 - i), "views": views}, nil)
	}
	var lib struct {
		Own []struct {
			Text        string   `json:"text"`
			TimesNormal *float64 `json:"times_normal"`
		} `json:"own"`
		OwnTotal int                    `json:"own_total"`
		Saved    []models.MarketingHook `json:"saved"`
		Winners  int                    `json:"winners"`
	}
	_, _ = e.send(u, http.MethodGet, hooks+"?limit=1", nil, &lib)
	require.Len(t, lib.Own, 1)
	assert.Equal(t, "Line 2", lib.Own[0].Text)
	assert.Equal(t, 2.5, *lib.Own[0].TimesNormal)
	assert.Equal(t, 3, lib.OwnTotal)
	assert.Equal(t, 1, lib.Winners)
	assert.Len(t, lib.Saved, 1)
	_, _ = e.send(u, http.MethodGet, hooks+"?q=stop", nil, &lib)
	assert.Empty(t, lib.Own)
	assert.Len(t, lib.Saved, 1)
	status, _ = e.send(u, http.MethodDelete, fmt.Sprintf("%s/%d", hooks, hook.ID), nil, nil)
	assert.Equal(t, http.StatusNoContent, status)
	status, _ = e.send(u, http.MethodDelete, one, nil, nil)
	assert.Equal(t, http.StatusNoContent, status)
}

func TestAdPerformance_Delivery(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	var campaign models.AdCampaign
	status, _ := e.send(u, http.MethodPost, "/api/v1/ad-campaigns", map[string]interface{}{"name": "Launch", "platform": "facebook"}, &campaign)
	require.Equal(t, http.StatusCreated, status)
	month, last := time.Now().Format("2006-01"), time.Now().AddDate(0, 0, -time.Now().Day()).Format("2006-01")
	spend := fmt.Sprintf("/api/v1/ad-campaigns/%d/spend", campaign.ID)
	status, _ = e.send(u, http.MethodPut, spend, map[string]interface{}{"month": month, "amount": 1000, "impressions": 50000, "reach": 20000, "clicks": 400}, nil)
	require.Equal(t, http.StatusOK, status)
	status, _ = e.send(u, http.MethodPut, spend, map[string]interface{}{"month": last, "amount": 9000}, nil)
	require.Equal(t, http.StatusOK, status, "delivery numbers are optional")
	status, _ = e.send(u, http.MethodPut, spend, map[string]interface{}{"month": month, "amount": 1000, "clicks": -1}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	status, _ = e.send(u, http.MethodPut, spend, map[string]interface{}{"month": month, "amount": 2000}, &campaign)
	require.Equal(t, http.StatusOK, status)
	require.NotNil(t, campaign.Spend[0].Clicks)
	assert.EqualValues(t, 400, *campaign.Spend[0].Clicks, "an omitted number is kept")

	type totals struct {
		Spend       float64  `json:"spend"`
		Impressions int64    `json:"impressions"`
		CTR         *float64 `json:"ctr"`
		CPC         *float64 `json:"cpc"`
		CPM         *float64 `json:"cpm"`
		Frequency   *float64 `json:"frequency"`
	}
	var report struct {
		Totals totals `json:"totals"`
	}
	_, _ = e.send(u, http.MethodGet, "/api/v1/reports/ad-performance", nil, &report)
	assert.Equal(t, 11000.0, report.Totals.Spend)
	assert.EqualValues(t, 50000, report.Totals.Impressions)
	require.NotNil(t, report.Totals.CTR)
	assert.Equal(t, 0.8, *report.Totals.CTR)
	assert.Equal(t, 5.0, *report.Totals.CPC, "only the month that recorded clicks")
	assert.Equal(t, 40.0, *report.Totals.CPM)
	assert.Equal(t, 2.5, *report.Totals.Frequency)

	var imported struct {
		RowsUsed int `json:"rows_used"`
		Skipped  []struct {
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	_, _ = e.send(u, http.MethodPost, "/api/v1/ad-campaigns/spend/import", map[string]interface{}{"rows": []map[string]interface{}{
		{"campaign": "Launch", "date": last, "amount": 100, "impressions": "1,000", "clicks": 5},
		{"campaign": "Launch", "date": last, "amount": 100, "impressions": 500},
		{"campaign": "Launch", "date": month, "amount": 50, "clicks": "lots"},
	}}, &imported)
	assert.Equal(t, 2, imported.RowsUsed)
	require.Len(t, imported.Skipped, 1)
	assert.Equal(t, "invalid_number", imported.Skipped[0].Reason)
	var row models.AdSpend
	require.NoError(t, e.db.Where("month = ?", last).First(&row).Error)
	assert.Equal(t, 200.0, row.Amount)
	assert.EqualValues(t, 1500, *row.Impressions)
	assert.EqualValues(t, 5, *row.Clicks)
	assert.Nil(t, row.Reach)

	var months []struct {
		Month string  `json:"month"`
		Spend float64 `json:"spend"`
	}
	status, _ = e.send(u, http.MethodGet, "/api/v1/reports/ad-performance/monthly?months=2", nil, &months)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, months, 2)
	assert.Equal(t, last, months[0].Month)
	assert.Equal(t, 200.0, months[0].Spend)
	assert.Equal(t, 2000.0, months[1].Spend)
	rep := testutil.CreateUser(t, e.db, models.RoleSalesRep)
	status, _ = e.send(rep, http.MethodGet, "/api/v1/reports/ad-performance/monthly", nil, nil)
	assert.Equal(t, http.StatusForbidden, status)
}
