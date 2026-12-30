package main

import (
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
)

// seedDemoMarketing fills marketing mode for a fresh development database:
// content cards in every stage, six weeks of social results, competitors,
// trends and two ad campaigns, plus what it shares with Sales: an idea sent in
// from a Lead, live posts to pass on, and leads handed over. Called by
// seedDemoData, so it runs once, in development only.
func seedDemoMarketing(db *gorm.DB, marketerID, makerID, repID uint) error {
	now := time.Now()
	today := calendar.Today(now)
	date := func(days int) models.DateOnly { return models.DateOnly(today.AddDate(0, 0, days)) }
	datePtr := func(days int) *models.DateOnly { d := date(days); return &d }

	settings := models.DefaultMarketingSettings()
	settings.VideoMakerID, settings.GraphicsMakerID = &makerID, &makerID
	settings.WebsiteURL = "https://www.example.com/contact"
	for i, ending := range []string{"Ask us for a demo: {link}\n#erp #software", "#erp #software", "Talk to us: {link}", "Talk to us: {link}"} {
		settings.Channels[i].CaptionEnding = ending
	}
	if err := db.Create(&settings).Error; err != nil {
		return err
	}

	script := "Hook: Still quoting customers in a spreadsheet?\n0-3s: Say the hook to camera\n3-20s: Tell the problem\n20-40s: Show it step by step\n40-45s: Ask for a comment"
	cards := []struct {
		card     models.ContentCard
		assignee uint
		posts    []models.ContentPost
	}{
		{models.ContentCard{Title: "3 signs your team has outgrown spreadsheets", Format: models.ContentFormatReel, Source: models.ContentSourceCustomerQuestion, Stage: models.ContentStageIdea, HotReason: "Asked in 4 sales calls this month", DueDate: datePtr(1)}, marketerID, nil},
		{models.ContentCard{Title: "What an ERP rollout really costs", Format: models.ContentFormatCarousel, Source: models.ContentSourceMarketGap, Stage: models.ContentStageIdea, DueDate: datePtr(2)}, marketerID, nil},
		{models.ContentCard{Title: "Behind the scenes: our design sprint", Format: models.ContentFormatVideo, Source: models.ContentSourceManual, Stage: models.ContentStageIdea, IdeaStatus: models.ContentIdeaConsidering, DueDate: datePtr(4)}, marketerID, nil},
		{models.ContentCard{Title: "Quote to invoice in 2 minutes", Format: models.ContentFormatReel, Source: models.ContentSourceOwnResults, Stage: models.ContentStageScript, Script: script, HookOptions: []string{"Still quoting customers in a spreadsheet?", "Your quote is late again. Here is why."}, DueDate: datePtr(-1), ApprovedAt: timePtr(now)}, marketerID, nil},
		{models.ContentCard{Title: "Customer story: loyalty app in 60 days", Format: models.ContentFormatVideo, Source: models.ContentSourceManual, Stage: models.ContentStageProduction, Script: script, DueDate: datePtr(3), ApprovedAt: timePtr(now.AddDate(0, 0, -2))}, makerID, nil},
		{models.ContentCard{Title: "5 questions to ask a software vendor", Format: models.ContentFormatCarousel, Source: models.ContentSourceCompetitor, Stage: models.ContentStageReady, Script: script, FileURL: "https://drive.google.com/file/d/demo-carousel", FilePublic: true, DueDate: datePtr(1), ApprovedAt: timePtr(now.AddDate(0, 0, -9))}, marketerID, nil},
		{models.ContentCard{Title: "Meet our support team", Format: models.ContentFormatPhoto, Source: models.ContentSourceManual, Stage: models.ContentStageReady, Script: script, HookOptions: []string{"These three answer before you finish typing."}, FileURL: "https://drive.google.com/file/d/demo-support", FilePublic: true, DueDate: datePtr(1), ApprovedAt: timePtr(now.AddDate(0, 0, -5))}, marketerID, nil},
		// Time to post, and it comes back every week.
		{models.ContentCard{Title: "Tip of the week: one form for every request", Format: models.ContentFormatReel, Source: models.ContentSourceManual, Stage: models.ContentStageScheduled, Script: script, HookOptions: []string{"Still taking requests by chat?"}, FileURL: "https://drive.google.com/file/d/demo-tip", FilePublic: true, DueDate: datePtr(0), Repeat: models.ContentRepeatWeekly,
			Captions: map[models.SocialChannel]string{models.SocialChannelInstagram: "Still taking requests by chat?\nOne form, one place, nothing lost.\n#erp #software", models.SocialChannelTikTok: "Still taking requests by chat? #erp #software"}}, marketerID,
			[]models.ContentPost{
				{Channel: models.SocialChannelInstagram, PostDate: date(0), PostTime: "00:05", Status: models.ContentPostScheduled},
				{Channel: models.SocialChannelTikTok, PostDate: date(0), PostTime: "00:05", Status: models.ContentPostScheduled},
			}},
		{models.ContentCard{Title: "Office tour with the new team", Format: models.ContentFormatReel, Source: models.ContentSourceManual, Stage: models.ContentStageScheduled, Script: script, FileURL: "https://drive.google.com/file/d/demo-tour", FilePublic: true, DueDate: datePtr(1)}, marketerID,
			[]models.ContentPost{
				{Channel: models.SocialChannelInstagram, PostDate: date(1), PostTime: "07:30", Status: models.ContentPostScheduled},
				{Channel: models.SocialChannelFacebook, PostDate: date(2), PostTime: "20:00", Status: models.ContentPostScheduled},
			}},
		{models.ContentCard{Title: "PDPA in plain words", Format: models.ContentFormatPhoto, Source: models.ContentSourceTrend, Stage: models.ContentStagePosted, Script: script, FileURL: "https://drive.google.com/file/d/demo-pdpa", FilePublic: true}, marketerID,
			[]models.ContentPost{
				{Channel: models.SocialChannelFacebook, PostDate: date(-3), PostTime: "20:00", Status: models.ContentPostPosted, PostedAt: timePtr(now.AddDate(0, 0, -3)), PostURL: "https://www.facebook.com/example/posts/pdpa"},
				{Channel: models.SocialChannelInstagram, PostDate: date(-3), PostTime: "07:30", Status: models.ContentPostFailed, FailureReason: "Image size not accepted"},
			}},
		// Out for ten days: Instagram's results are in, TikTok's are due.
		{models.ContentCard{Title: "How long does a website take?", Format: models.ContentFormatReel, Source: models.ContentSourceCustomerQuestion, Stage: models.ContentStagePosted, Script: script, FileURL: "https://drive.google.com/file/d/demo-website", FilePublic: true, RequestedBy: &repID,
			Captions: map[models.SocialChannel]string{models.SocialChannelInstagram: "Three things decide how long a website takes: pages, photos and who says yes."}}, marketerID,
			[]models.ContentPost{
				{Channel: models.SocialChannelInstagram, PostDate: date(-10), PostTime: "07:30", Status: models.ContentPostPosted, PostedAt: timePtr(now.AddDate(0, 0, -10)), PostURL: "https://www.instagram.com/p/demo-website/"},
				{Channel: models.SocialChannelTikTok, PostDate: date(-10), PostTime: "19:00", Status: models.ContentPostPosted, PostedAt: timePtr(now.AddDate(0, 0, -10)), PostURL: "https://www.tiktok.com/@example/video/demo-website"},
			}},
	}
	// The idea Sales sent in, from their newest Lead.
	var asked models.Lead
	if err := db.Where("assigned_to = ?", repID).Order("id").First(&asked).Error; err != nil {
		return err
	}
	request := models.ContentCard{Title: "Do we need an app, or is a website enough?", Format: models.ContentFormatReel, Source: models.ContentSourceCustomerQuestion, Stage: models.ContentStageIdea,
		Note: "They asked twice on the call", DueDate: datePtr(2), StageEnteredAt: now, RequestedBy: &repID, RelatedType: models.RelatedTypeLead, RelatedID: &asked.ID}
	request.CreatedBy = &repID
	if err := db.Create(&request).Error; err != nil {
		return err
	}
	dropped := models.ContentCard{Title: "Can you compare us with three other vendors?", Format: models.ContentFormatCarousel, Source: models.ContentSourceCustomerQuestion, Stage: models.ContentStageDropped,
		DropReason: "We don't name other vendors in posts", StageEnteredAt: now, RequestedBy: &repID}
	dropped.CreatedBy = &repID
	if err := db.Create(&dropped).Error; err != nil {
		return err
	}
	var website struct {
		cardID, postID uint
	}
	for _, c := range cards {
		c.card.CreatedBy = &marketerID
		c.card.StageEnteredAt = now
		if err := db.Create(&c.card).Error; err != nil {
			return err
		}
		if err := db.Create(&models.ContentCardAssignee{CardID: c.card.ID, UserID: c.assignee}).Error; err != nil {
			return err
		}
		for i := range c.posts {
			c.posts[i].CardID = c.card.ID
		}
		if len(c.posts) > 0 {
			if err := db.Create(&c.posts).Error; err != nil {
				return err
			}
		}
		if c.card.RequestedBy != nil {
			website.cardID, website.postID = c.card.ID, c.posts[0].ID
		}
	}

	// Daily totals: a weekly rhythm with slow growth, no randomness.
	shape := []int64{70, 90, 100, 120, 130, 110, 80}
	var stats []models.SocialDailyStat
	for i, ch := range models.ValidSocialChannels {
		base := []int64{520, 210, 60, 380}[i]
		for d := 42; d >= 1; d-- {
			views := base * shape[int(today.AddDate(0, 0, -d).Weekday())] / 100 * int64(100+42-d) / 100
			followers := []int64{4200, 1100, 380, 9600}[i] + int64(42-d)*[]int64{9, 4, 1, 6}[i]
			stats = append(stats, models.SocialDailyStat{
				Channel: ch, Day: date(-d), Views: views, Reach: views * 8 / 10, Engagements: views * 6 / 100,
				Shares: views / 90, NewFollowers: views / 60, Followers: &followers,
			})
		}
	}
	if err := db.Create(&stats).Error; err != nil {
		return err
	}
	type result struct {
		channel models.SocialChannel
		title   string
		format  models.ContentFormat
		days    int
		views   int64
	}
	var posts []models.SocialPost
	for _, r := range []result{
		{models.SocialChannelInstagram, "Your quote is late again. Here is why.", models.ContentFormatReel, 4, 8650},
		{models.SocialChannelInstagram, "One dashboard, five fewer meetings", models.ContentFormatCarousel, 9, 2100},
		{models.SocialChannelInstagram, "Meet the team behind the loyalty app", models.ContentFormatPhoto, 13, 980},
		{models.SocialChannelInstagram, "Stop copying data between two systems", models.ContentFormatReel, 18, 3300},
		{models.SocialChannelInstagram, "Our office dog approves this release", models.ContentFormatPhoto, 25, 1450},
		{models.SocialChannelFacebook, "PDPA in plain words", models.ContentFormatPhoto, 3, 1900},
		{models.SocialChannelFacebook, "What we learned from 12 ERP rollouts", models.ContentFormatVideo, 11, 2600},
		{models.SocialChannelFacebook, "We are hiring a project manager", models.ContentFormatPhoto, 20, 1200},
		{models.SocialChannelTikTok, "POV: the client asks for one small change", models.ContentFormatReel, 38, 15400},
		{models.SocialChannelTikTok, "3 apps we built this year", models.ContentFormatReel, 46, 4100},
		{models.SocialChannelYouTube, "How we plan a two-week sprint", models.ContentFormatVideo, 15, 640},
	} {
		posts = append(posts, models.SocialPost{
			Channel: r.channel, Title: r.title, Format: r.format, PostedOn: date(-r.days), Views: r.views, Reach: r.views * 8 / 10,
			Likes: r.views / 20, Comments: r.views / 200, Saves: r.views / 45, Shares: r.views / 80,
			MatchKey: fmt.Sprintf("%s|demo|%s", r.channel, r.title), CreatedBy: &marketerID,
		})
	}
	posts = append(posts, models.SocialPost{
		Channel: models.SocialChannelInstagram, Title: "How long does a website take?", Format: models.ContentFormatReel, PostedOn: date(-10),
		URL: "https://www.instagram.com/p/demo-website/", Views: 5200, Reach: 4100, Likes: 260, Comments: 31, Saves: 140, Shares: 66,
		MatchKey: "instagram|demo|website", ContentPostID: &website.postID, CreatedBy: &marketerID,
	})
	if err := db.Create(&posts).Error; err != nil {
		return err
	}

	competitors := []models.MarketingCompetitor{
		{Name: "Bright Apps Studio", Channel: models.SocialChannelInstagram, Handle: "@brightapps.demo", Followers: 18400, Note: "Short client stories, twice a week", BestHook: "We rebuilt their app in 30 days", BestHookViews: 96000},
		{Name: "Nimbus Software", Channel: models.SocialChannelFacebook, Handle: "Nimbus Software (demo)", Followers: 31200, Note: "Mostly webinars and hiring posts", BestHook: "5 reasons your ERP project is late", BestHookViews: 41000},
		{Name: "Tidy Data Co.", Channel: models.SocialChannelTikTok, Handle: "@tidydata.demo", Followers: 7300, Note: "Funny office clips", BestHook: "When the boss says just use Excel", BestHookViews: 210000},
	}
	for i := range competitors {
		c := &competitors[i]
		c.CheckedOn, c.CreatedBy = datePtr(0), &marketerID
		if err := db.Create(c).Error; err != nil {
			return err
		}
		if err := db.Create(&[]models.MarketingCompetitorCount{
			{CompetitorID: c.ID, Day: date(-7), Followers: c.Followers - []int64{310, -40, 520}[i]},
			{CompetitorID: c.ID, Day: date(0), Followers: c.Followers},
		}).Error; err != nil {
			return err
		}
	}
	trends := []models.MarketingTrend{
		{Title: "E-tax invoice deadlines for small businesses", Category: "Tax", SourceName: "Sample news", Note: "We can show how the export works", Decision: models.TrendUse, SpottedOn: date(0)},
		{Title: "Short office comedy clips are up again", Category: "Social", SourceName: "Sample news", Decision: models.TrendUndecided, SpottedOn: date(0)},
		{Title: "New smartphone launch", Category: "Gadgets", SourceName: "Sample news", Note: "Not our customers", Decision: models.TrendSkip, SpottedOn: date(-1)},
	}
	if err := db.Create(&trends).Error; err != nil {
		return err
	}

	count := func(v int64) *int64 { return &v }
	month := func(back int) string {
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -back, 0).Format("2006-01")
	}
	ads := []models.AdCampaign{
		{Name: "ERP consult, lead form", Platform: models.AdPlatformFacebook, UTMCampaign: "erp-consult", Status: models.AdCampaignStatusActive},
		{Name: "Brand search", Platform: models.AdPlatformGoogle, UTMCampaign: "brand-search", Status: models.AdCampaignStatusActive},
	}
	if err := db.Create(&ads).Error; err != nil {
		return err
	}
	if err := db.Create(&[]models.AdSpend{
		{AdCampaignID: ads[0].ID, Month: month(1), Amount: 42000, Impressions: count(310000), Reach: count(118000), Clicks: count(2300)},
		{AdCampaignID: ads[0].ID, Month: month(0), Amount: 36000, Impressions: count(284000), Reach: count(96000), Clicks: count(1900)},
		{AdCampaignID: ads[1].ID, Month: month(1), Amount: 9000, Impressions: count(21000), Reach: count(15000), Clicks: count(1650)},
		{AdCampaignID: ads[1].ID, Month: month(0), Amount: 8500, Impressions: count(19800), Reach: count(14100), Clicks: count(1580)},
	}).Error; err != nil {
		return err
	}
	// Give the campaigns something to show for it: the demo's ad prospect,
	// and the won Deal.
	if err := db.Model(&models.Prospect{}).Where("source = ?", "Ads").Update("ad_campaign_id", ads[0].ID).Error; err != nil {
		return err
	}
	if err := db.Model(&models.Deal{}).Where("status = ?", models.DealStatusWon).Update("ad_campaign_id", ads[0].ID).Error; err != nil {
		return err
	}
	if err := seedDemoHandover(db, marketerID, repID, website.cardID); err != nil {
		return err
	}
	log.Printf("Seeded demo marketing data: %d content cards, %d social posts, %d competitors", len(cards), len(posts), len(competitors))
	return nil
}

// seedDemoHandover adds three Potential Customers Marketing already gave to
// Sales, one per outcome (won, turned down, still open), two of them from the
// post on cardID.
func seedDemoHandover(db *gorm.DB, marketerID, repID, cardID uint) error {
	var won models.Deal
	if err := db.Where("status = ?", models.DealStatusWon).Order("id").First(&won).Error; err != nil {
		return err
	}
	noBudget := string(models.LeadDisqualifyNoBudget)
	for _, h := range []struct {
		name, email string
		lead        models.Lead
		daysAgo     int
		fromPost    bool
	}{
		{"Araya Thongdee", "araya@example.com", models.Lead{Status: models.LeadStatusQualified, AssignedTo: &repID, CompanyID: &won.CompanyID, ConvertedDealID: &won.ID}, 45, true},
		{"Krit Somboon", "krit@example.com", models.Lead{Status: models.LeadStatusDisqualified, DisqualifiedReason: &noBudget, AssignedTo: &repID}, 20, false},
		{"Malee Rattana", "malee@example.com", models.Lead{Status: models.LeadStatusContacted, AssignedTo: &repID}, 6, true},
	} {
		at := time.Now().AddDate(0, 0, -h.daysAgo)
		var from models.AdAttribution
		if h.fromPost {
			from = models.AdAttribution{UTMSource: "instagram", UTMMedium: models.ContentLinkMedium, UTMCampaign: fmt.Sprintf("%s%d", models.ContentLinkCampaignPrefix, cardID), ContentCardID: &cardID}
		}
		prospect := models.Prospect{Name: h.name, Email: h.email, Source: "Website", Status: models.ProspectStatusConverted, AssignedTo: &marketerID, AdAttribution: from}
		prospect.CreatedAt = at.AddDate(0, 0, -5)
		if err := db.Create(&prospect).Error; err != nil {
			return err
		}
		lead := h.lead
		lead.Name, lead.Email, lead.Source, lead.ProspectID, lead.AdAttribution = h.name, h.email, models.LeadSourceWebsite, &prospect.ID, from
		lead.CreatedAt = at
		if err := db.Create(&lead).Error; err != nil {
			return err
		}
		if err := db.Model(&prospect).Update("converted_lead_id", lead.ID).Error; err != nil {
			return err
		}
		if lead.ConvertedDealID != nil {
			if err := db.Model(&won).Updates(map[string]any{"lead_id": lead.ID, "content_card_id": cardID}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
