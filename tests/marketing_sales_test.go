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

const mktPath = "/api/v1/marketing"

type mktLink struct {
	Channel string `json:"channel"`
	URL     string `json:"url"`
}

type mktIdea struct {
	ID    uint      `json:"id"`
	Title string    `json:"title"`
	Stage string    `json:"stage"`
	Links []mktLink `json:"links"`
}

type mktBell struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	RelatedType string `json:"related_type"`
	RelatedID   uint   `json:"related_id"`
	RelatedName string `json:"related_name"`
}

func (e mktEnv) bells(u *models.User, kind string) []mktBell {
	e.t.Helper()
	var all, out []mktBell
	status, _ := e.send(u, http.MethodGet, "/api/v1/notifications?per_page=100", nil, &all)
	require.Equal(e.t, http.StatusOK, status)
	for _, b := range all {
		if b.Kind == kind {
			out = append(out, b)
		}
	}
	return out
}

// post schedules a ready card on channels and marks every post as posted.
func (e mktEnv) post(u *models.User, card mktCard, urls map[string]string) mktCard {
	e.t.Helper()
	posts := []map[string]string{}
	for ch := range urls {
		posts = append(posts, map[string]string{"channel": ch, "post_date": inDays(1), "post_time": "09:00"})
	}
	status, errBody := e.send(u, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, card.ID), map[string]interface{}{"posts": posts}, &card)
	require.Equal(e.t, http.StatusOK, status, "%+v", errBody)
	for ch, url := range urls {
		status, errBody = e.send(u, http.MethodPatch, fmt.Sprintf("%s/posts/%d", mktPath, card.post(ch).ID), map[string]interface{}{"status": "posted", "post_url": url}, &card)
		require.Equal(e.t, http.StatusOK, status, "%+v", errBody)
	}
	return card
}

// aged moves a posted post into the past.
func (e mktEnv) aged(postID uint, days int) {
	e.t.Helper()
	at := time.Now().AddDate(0, 0, -days)
	require.NoError(e.t, e.db.Model(&models.ContentPost{}).Where("id = ?", postID).Update("posted_at", at).Error)
}

func TestMarketingSales_Roles(t *testing.T) {
	e := newMktEnv(t)
	for role, want := range map[models.Role]struct{ sales, marketing int }{
		models.RoleAdmin:        {200, 200},
		models.RoleSalesManager: {200, 200},
		models.RoleMarketing:    {200, 200},
		models.RoleSalesRep:     {200, 403},
		models.RoleOperation:    {403, 403},
	} {
		u := testutil.CreateUser(t, e.db, role)
		for _, p := range []string{"/idea-requests", "/shared-content", "/post-options"} {
			status, _ := e.send(u, http.MethodGet, mktPath+p, nil, nil)
			assert.Equal(t, want.sales, status, "%s %s", role, p)
		}
		for _, p := range []string{"/handover", "/content-leads"} {
			status, _ := e.send(u, http.MethodGet, mktPath+p, nil, nil)
			assert.Equal(t, want.marketing, status, "%s %s", role, p)
		}
	}
}

func TestMarketingSales_IdeaFromRepToLive(t *testing.T) {
	e := newMktEnv(t)
	rep, other := testutil.CreateUser(t, e.db, models.RoleSalesRep), testutil.CreateUser(t, e.db, models.RoleSalesRep)
	marketer := testutil.CreateUser(t, e.db, models.RoleMarketing)
	lead := models.Lead{Name: "Khun Mali", Status: "New"}
	require.NoError(t, e.db.Create(&lead).Error)

	var idea mktIdea
	status, errBody := e.send(rep, http.MethodPost, mktPath+"/idea-requests", map[string]interface{}{
		"title": "Can it print tax invoices?", "note": "Third time this week", "related_type": "lead", "related_id": lead.ID,
	}, &idea)
	require.Equal(t, http.StatusCreated, status, "%+v", errBody)
	assert.Equal(t, "idea", idea.Stage)
	assert.NotNil(t, idea.Links)

	for name, body := range map[string]map[string]interface{}{
		"title":        {"title": " "},
		"related_type": {"title": "x", "related_type": "quote", "related_id": 1},
		"related_id":   {"title": "x", "related_type": "lead", "related_id": 999999},
	} {
		status, errBody = e.send(rep, http.MethodPost, mktPath+"/idea-requests", body, nil)
		assert.Equal(t, http.StatusUnprocessableEntity, status, name)
		assert.Contains(t, errBody.Error.Fields, name)
	}

	// Marketing sees who asked and where; nobody is on it until it is approved.
	var card struct {
		mktCard
		RequestedBy *uint  `json:"requested_by"`
		RelatedType string `json:"related_type"`
		RelatedName string `json:"related_name"`
	}
	status, _ = e.send(marketer, http.MethodGet, fmt.Sprintf("%s/%d", contentPath, idea.ID), nil, &card)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "customer_question", card.Source)
	assert.Equal(t, rep.ID, *card.RequestedBy)
	assert.Equal(t, "lead", card.RelatedType)
	assert.Equal(t, "Khun Mali", card.RelatedName)
	assert.Empty(t, card.AssigneeIDs)
	approved := e.patch(marketer, idea.ID, map[string]interface{}{"stage": "script", "script": "Say yes"})
	assert.Equal(t, []uint{marketer.ID}, approved.AssigneeIDs)

	e.patch(marketer, idea.ID, map[string]interface{}{"stage": "production"})
	ready := e.patch(marketer, idea.ID, map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/x", "file_public": true})
	assert.Empty(t, e.bells(rep, "content_request_posted"))
	posted := e.post(marketer, ready, map[string]string{"instagram": "https://instagram.com/p/tax", "facebook": "https://facebook.com/tax"})

	// Told once, although two posts went out.
	bells := e.bells(rep, "content_request_posted")
	require.Len(t, bells, 1)
	assert.Equal(t, "content_card", bells[0].RelatedType)
	assert.Equal(t, idea.ID, bells[0].RelatedID)
	undo := fmt.Sprintf("%s/posts/%d", mktPath, posted.post("instagram").ID)
	e.send(marketer, http.MethodPatch, undo, map[string]interface{}{"status": "scheduled"}, nil)
	e.send(marketer, http.MethodPatch, undo, map[string]interface{}{"status": "posted"}, nil)
	assert.Len(t, e.bells(rep, "content_request_posted"), 1)

	var mine []mktIdea
	e.send(rep, http.MethodGet, mktPath+"/idea-requests", nil, &mine)
	require.Len(t, mine, 1)
	assert.Equal(t, "posted", mine[0].Stage)
	assert.Len(t, mine[0].Links, 2)
	var theirs []mktIdea
	e.send(other, http.MethodGet, mktPath+"/idea-requests", nil, &theirs)
	assert.Empty(t, theirs)
}

func TestMarketingSales_SharedContent(t *testing.T) {
	e := newMktEnv(t)
	marketer, rep := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleSalesRep)
	card := e.ready(marketer, "Quote to invoice")
	e.patch(marketer, card.ID, map[string]interface{}{"captions": map[string]string{"instagram": "Fast invoices for shops"}})
	e.post(marketer, card, map[string]string{"instagram": "https://instagram.com/p/abc", "facebook": ""})
	e.ready(marketer, "Not out yet")
	noLink := e.ready(marketer, "Out without an address")
	e.post(marketer, noLink, map[string]string{"tiktok": ""})

	social := func(title, url string) {
		status, errBody := e.send(marketer, http.MethodPost, mktPath+"/social-posts", map[string]interface{}{
			"channel": "instagram", "title": title, "posted_on": inDays(-3), "url": url, "views": 10,
		}, nil)
		require.Equal(t, http.StatusCreated, status, "%+v", errBody)
	}
	social("Same post, from the export", "https://www.instagram.com/p/abc/?igsh=1")
	social("Made before the board", "https://instagram.com/p/old")
	social("No address", "")

	type piece struct {
		Key    string    `json:"key"`
		CardID *uint     `json:"card_id"`
		Title  string    `json:"title"`
		Text   string    `json:"text"`
		Links  []mktLink `json:"links"`
	}
	list := func(query string) []piece {
		var out []piece
		status, _ := e.send(rep, http.MethodGet, mktPath+"/shared-content"+query, nil, &out)
		require.Equal(t, http.StatusOK, status)
		return out
	}
	all := list("")
	require.Len(t, all, 2)
	assert.Equal(t, "Quote to invoice", all[0].Title)
	assert.Equal(t, "Fast invoices for shops", all[0].Text)
	assert.Equal(t, []mktLink{{"instagram", "https://instagram.com/p/abc"}}, all[0].Links)
	assert.Equal(t, "Made before the board", all[1].Title)
	assert.Nil(t, all[1].CardID)
	assert.Len(t, list("?q=invoices+for"), 1)
	assert.Len(t, list(fmt.Sprintf("?card_id=%d", card.ID)), 1)
	assert.Empty(t, list("?q=nothing-like-it"))

	// A deleted card leaves, but its recorded post is still live.
	status, _ := e.send(marketer, http.MethodDelete, fmt.Sprintf("%s/%d", contentPath, card.ID), nil, nil)
	require.Equal(t, http.StatusNoContent, status)
	assert.Equal(t, "Made before the board", list("?q=made")[0].Title)
	assert.Equal(t, "Same post, from the export", list("?q=export")[0].Title)
}

func TestMarketingSales_LeadAssignedAlert(t *testing.T) {
	e := newMktEnv(t)
	marketer := testutil.CreateUser(t, e.db, models.RoleMarketing)
	rep, second := testutil.CreateUser(t, e.db, models.RoleSalesRep), testutil.CreateUser(t, e.db, models.RoleSalesRep)
	prospect := models.Prospect{Name: "Somchai", Status: "New", AssignedTo: &marketer.ID}
	require.NoError(t, e.db.Create(&prospect).Error)

	var converted struct {
		Lead struct {
			ID uint `json:"id"`
		} `json:"lead"`
	}
	status, errBody := e.send(marketer, http.MethodPost, fmt.Sprintf("/api/v1/prospects/%d/convert", prospect.ID),
		map[string]interface{}{"lead": map[string]interface{}{"assigned_to": rep.ID}}, &converted)
	require.Equal(t, http.StatusOK, status, "%+v", errBody)
	bells := e.bells(rep, "lead_assigned")
	require.Len(t, bells, 1)
	assert.Equal(t, mktBell{Kind: "lead_assigned", Title: "Somchai", RelatedType: "lead", RelatedID: converted.Lead.ID, RelatedName: "Somchai"}, bells[0])

	path := fmt.Sprintf("/api/v1/leads/%d", converted.Lead.ID)
	patch := func(u *models.User, body map[string]interface{}) {
		status, errBody := e.send(u, http.MethodPatch, path, body, nil)
		require.Equal(t, http.StatusOK, status, "%+v", errBody)
	}
	patch(rep, map[string]interface{}{"notes": "Called"})
	assert.Len(t, e.bells(rep, "lead_assigned"), 1, "an edit isn't a hand-over")
	patch(rep, map[string]interface{}{"assigned_to": second.ID})
	assert.Len(t, e.bells(second, "lead_assigned"), 1)
	patch(second, map[string]interface{}{"assigned_to": rep.ID})
	assert.Len(t, e.bells(rep, "lead_assigned"), 2)

	// Your own new lead is no news; a deleted lead takes its alert along.
	status, _ = e.send(rep, http.MethodPost, "/api/v1/leads", map[string]interface{}{"name": "Mine", "assigned_to": rep.ID, "source": "Website"}, nil)
	require.Equal(t, http.StatusCreated, status)
	assert.Len(t, e.bells(rep, "lead_assigned"), 2)
	require.NoError(t, e.db.Delete(&models.Lead{}, converted.Lead.ID).Error)
	assert.Empty(t, e.bells(rep, "lead_assigned"))
}

func TestMarketingSales_Handover(t *testing.T) {
	e := newMktEnv(t)
	marketer, rep := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleSalesRep)
	from := uint(1)
	noBudget, price := "no_budget", models.LostReasonPrice
	add := func(name string, lead models.Lead, deal *models.Deal) models.Lead {
		if deal != nil {
			deal.Title = name
			require.NoError(t, e.db.Create(deal).Error)
			lead.ConvertedDealID = &deal.ID
		}
		lead.Name = name
		require.NoError(t, e.db.Create(&lead).Error)
		return lead
	}
	add("Won one", models.Lead{ProspectID: &from, Status: "Qualified"}, &models.Deal{Stage: "Won", Status: models.DealStatusWon, Value: 120000, AssignedTo: &rep.ID})
	add("Lost one", models.Lead{ProspectID: &from, Status: "Qualified"}, &models.Deal{Stage: "Lost", Status: models.DealStatusLost, LostReason: &price})
	add("Turned down", models.Lead{ProspectID: &from, Status: "Disqualified", DisqualifiedReason: &noBudget}, nil)
	add("Turned down too", models.Lead{ProspectID: &from, Status: "Disqualified", DisqualifiedReason: &noBudget}, nil)
	add("Working on it", models.Lead{ProspectID: &from, Status: "Contacted", AssignedTo: &rep.ID}, nil)
	add("Nobody has it", models.Lead{ProspectID: &from, Status: "New"}, nil)
	add("From Sales itself", models.Lead{Status: "New"}, nil)
	old := add("Long ago", models.Lead{ProspectID: &from, Status: "New"}, nil)
	require.NoError(t, e.db.Model(&old).UpdateColumn("created_at", time.Now().AddDate(0, 0, -200)).Error)

	type summary struct {
		HandedOver int     `json:"handed_over"`
		Open       int     `json:"open"`
		Won        int     `json:"won"`
		TurnedDown int     `json:"turned_down"`
		Unassigned int     `json:"unassigned"`
		WonValue   float64 `json:"won_value"`
		Reasons    []struct {
			Source, Reason string
			Count          int
		} `json:"reasons"`
		Recent []struct {
			Name, Result, Stage, Reason string
			Value                       *float64
		} `json:"recent"`
	}
	var got summary
	status, _ := e.send(marketer, http.MethodGet, mktPath+"/handover", nil, &got)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, []int{6, 2, 1, 3, 1}, []int{got.HandedOver, got.Open, got.Won, got.TurnedDown, got.Unassigned})
	assert.Equal(t, 120000.0, got.WonValue)
	require.Len(t, got.Reasons, 2)
	assert.Equal(t, "no_budget", got.Reasons[0].Reason)
	assert.Equal(t, 2, got.Reasons[0].Count)
	assert.Equal(t, "deal", got.Reasons[1].Source)
	require.Len(t, got.Recent, 6)
	assert.Equal(t, "Nobody has it", got.Recent[0].Name)
	assert.Equal(t, "Won", got.Recent[5].Stage)

	got = summary{}
	e.send(marketer, http.MethodGet, mktPath+"/handover?days=365", nil, &got)
	assert.Equal(t, 7, got.HandedOver)
	status, _ = e.send(marketer, http.MethodGet, mktPath+"/handover?days=0", nil, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
}

type mktResultPost struct {
	ID         uint `json:"id"`
	ResultsDue bool `json:"results_due"`
	Results    *struct {
		SocialPostID uint  `json:"social_post_id"`
		Views        int64 `json:"views"`
		Saves        int64 `json:"saves"`
	} `json:"results"`
}

func TestMarketingResults_EnteredOnce(t *testing.T) {
	e := newMktEnv(t)
	marketer := testutil.CreateUser(t, e.db, models.RoleMarketing)
	card := e.post(marketer, e.ready(marketer, "Results please"), map[string]string{"instagram": "https://instagram.com/p/one", "facebook": ""})
	ig, fb := card.post("instagram").ID, card.post("facebook").ID
	due := func() (cards, posts int) {
		var list []mktCard
		e.send(marketer, http.MethodGet, contentPath+"?results_due=true", nil, &list)
		var in struct {
			Work struct {
				ResultsDue int `json:"results_due"`
			} `json:"work"`
		}
		e.send(marketer, http.MethodGet, mktPath+"/insights", nil, &in)
		return len(list), in.Work.ResultsDue
	}
	save := func(id uint, body map[string]interface{}) (int, mktErr, mktResultPost) {
		var out struct {
			Posts []mktResultPost `json:"posts"`
		}
		status, errBody := e.send(marketer, http.MethodPut, fmt.Sprintf("%s/posts/%d/results", mktPath, id), body, &out)
		for _, p := range out.Posts {
			if p.ID == id {
				return status, errBody, p
			}
		}
		return status, errBody, mktResultPost{}
	}
	cards, posts := due()
	assert.Equal(t, []int{0, 0}, []int{cards, posts}, "too early to ask")
	e.aged(ig, 8)
	e.aged(fb, 8)
	cards, posts = due()
	assert.Equal(t, []int{1, 2}, []int{cards, posts})

	status, errBody, _ := save(ig, map[string]interface{}{"saves": 3})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, errBody.Error.Fields, "views")
	status, errBody, saved := save(ig, map[string]interface{}{"views": 900, "saves": 12})
	require.Equal(t, http.StatusOK, status, "%+v", errBody)
	require.NotNil(t, saved.Results)
	assert.Equal(t, int64(900), saved.Results.Views)
	assert.False(t, saved.ResultsDue)
	_, _, again := save(ig, map[string]interface{}{"views": 1500})
	assert.Equal(t, saved.Results.SocialPostID, again.Results.SocialPostID)
	assert.Equal(t, int64(12), again.Results.Saves, "a number left out is kept")
	_, posts = due()
	assert.Equal(t, 1, posts)

	// Importing the platform's export updates the same row, however the
	// address is written, and links one the board has no numbers for.
	require.NoError(t, e.db.Model(&models.ContentPost{}).Where("id = ?", fb).Update("post_url", "https://www.facebook.com/watch/?v=77").Error)
	imported := func(channel, url string) (out struct{ Created, Updated int }) {
		status, errBody := e.send(marketer, http.MethodPost, mktPath+"/social-posts/import", map[string]interface{}{
			"channel": channel, "rows": []map[string]interface{}{{"title": "From the export", "date": inDays(-8), "url": url, "views": 2000}},
		}, &out)
		require.Equal(t, http.StatusOK, status, "%+v", errBody)
		return out
	}
	assert.Equal(t, 1, imported("instagram", "https://www.instagram.com/p/one/?igsh=x").Updated)
	assert.Equal(t, 1, imported("facebook", "https://facebook.com/watch?v=77&ref=share").Created)
	_, posts = due()
	assert.Equal(t, 0, posts)
	var rows []models.SocialPost
	require.NoError(t, e.db.Order("id").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, int64(2000), rows[0].Views)
	assert.Equal(t, fb, *rows[1].ContentPostID)

	// Not before it is posted.
	other := e.ready(marketer, "Still to come")
	e.send(marketer, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, other.ID),
		map[string]interface{}{"posts": []map[string]string{{"channel": "tiktok", "post_date": inDays(1), "post_time": "09:00"}}}, &other)
	status, _, _ = save(other.post("tiktok").ID, map[string]interface{}{"views": 1})
	assert.Equal(t, http.StatusConflict, status)
}

func TestMarketingLinks_WhichPostBroughtThem(t *testing.T) {
	e := newMktEnv(t)
	marketer, rep := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleSalesRep)
	card := e.post(marketer, e.ready(marketer, "Brings people"), map[string]string{"instagram": "https://instagram.com/p/x"})
	type person struct {
		ID            uint  `json:"id"`
		ContentCardID *uint `json:"content_card_id"`
	}
	create := func(path string, body map[string]interface{}) (int, mktErr, person) {
		var out person
		status, errBody := e.send(rep, http.MethodPost, "/api/v1"+path, body, &out)
		return status, errBody, out
	}
	// The website form passes the link's tags on.
	_, errBody, tagged := create("/prospects", map[string]interface{}{"name": "Tagged", "source": "Website", "utm_source": "instagram", "utm_campaign": fmt.Sprintf("POST-%d", card.ID)})
	require.NotNil(t, tagged.ContentCardID, "%+v", errBody)
	assert.Equal(t, card.ID, *tagged.ContentCardID)
	_, _, unknown := create("/leads", map[string]interface{}{"name": "Unknown", "source": "Website", "utm_campaign": "post-999999"})
	assert.Nil(t, unknown.ContentCardID)
	// Or someone picks the post by hand.
	_, _, picked := create("/leads", map[string]interface{}{"name": "Picked", "source": "Website", "content_card_id": card.ID})
	require.NotNil(t, picked.ContentCardID)
	status, errBody, _ := create("/leads", map[string]interface{}{"name": "Bad", "source": "Website", "content_card_id": 999999})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, errBody.Error.Fields, "content_card_id")

	// It follows a conversion, and nobody counts twice.
	var converted struct {
		Lead person `json:"lead"`
	}
	status, errBody = e.send(marketer, http.MethodPost, fmt.Sprintf("/api/v1/prospects/%d/convert", tagged.ID), map[string]interface{}{"lead": map[string]interface{}{"assigned_to": rep.ID}}, &converted)
	require.Equal(t, http.StatusOK, status, "%+v", errBody)
	require.NotNil(t, converted.Lead.ContentCardID)
	deal := models.Deal{Title: "Won", Stage: "Won", Status: models.DealStatusWon, Value: 50000}
	deal.ContentCardID = &card.ID
	require.NoError(t, e.db.Create(&deal).Error)
	var rows []struct {
		CardID   uint    `json:"card_id"`
		Leads    int     `json:"leads"`
		WonDeals int     `json:"won_deals"`
		WonValue float64 `json:"won_value"`
	}
	e.send(marketer, http.MethodGet, mktPath+"/content-leads", nil, &rows)
	require.Len(t, rows, 1)
	assert.Equal(t, 2, rows[0].Leads)
	assert.Equal(t, 1, rows[0].WonDeals)
	assert.Equal(t, 50000.0, rows[0].WonValue)

	var options []struct {
		ID    uint   `json:"id"`
		Title string `json:"title"`
	}
	idea := e.card(marketer, map[string]interface{}{"title": "Only an idea"})
	e.send(rep, http.MethodGet, mktPath+"/post-options", nil, &options)
	require.Len(t, options, 1)
	assert.Equal(t, "Brings people", options[0].Title)
	e.send(rep, http.MethodGet, fmt.Sprintf("%s/post-options?q=zzz&include=%d", mktPath, idea.ID), nil, &options)
	require.Len(t, options, 1)
	assert.Equal(t, idea.ID, options[0].ID)

	// The page tracked links open is a marketing setting.
	var settings map[string]interface{}
	e.send(marketer, http.MethodGet, mktPath+"/settings", nil, &settings)
	assert.Equal(t, "", settings["website_url"])
	settings["website_url"] = "ftp://nope"
	status, errBody = e.send(marketer, http.MethodPut, mktPath+"/settings", settings, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, errBody.Error.Fields, "website_url")
	settings["website_url"] = "https://example.com/contact"
	e.send(marketer, http.MethodPut, mktPath+"/settings", settings, nil)
	delete(settings, "website_url")
	status, _ = e.send(marketer, http.MethodPut, mktPath+"/settings", settings, &settings)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "https://example.com/contact", settings["website_url"], "left out = kept")
}
