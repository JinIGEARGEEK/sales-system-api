package apitests

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

const contentPath = "/api/v1/marketing/contents"

type mktPost struct {
	ID            uint    `json:"id"`
	Channel       string  `json:"channel"`
	PostDate      string  `json:"post_date"`
	PostTime      string  `json:"post_time"`
	Status        string  `json:"status"`
	FailureReason string  `json:"failure_reason"`
	PostURL       string  `json:"post_url"`
	PostedAt      *string `json:"posted_at"`
}

type mktCard struct {
	ID           uint              `json:"id"`
	Title        string            `json:"title"`
	Format       string            `json:"format"`
	Source       string            `json:"source"`
	Stage        string            `json:"stage"`
	IdeaStatus   string            `json:"idea_status"`
	Script       string            `json:"script"`
	HookOptions  []string          `json:"hook_options"`
	SelectedHook int               `json:"selected_hook"`
	Captions     map[string]string `json:"captions"`
	FileURL      string            `json:"file_url"`
	FilePublic   bool              `json:"file_public"`
	DueDate      *string           `json:"due_date"`
	ApprovedAt   *string           `json:"approved_at"`
	Repeat       string            `json:"repeat"`
	DropReason   string            `json:"drop_reason"`
	AssigneeIDs  []uint            `json:"assignee_ids"`
	Posts        []mktPost         `json:"posts"`
}

func (c mktCard) post(channel string) mktPost {
	for _, p := range c.Posts {
		if p.Channel == channel {
			return p
		}
	}
	return mktPost{}
}

type mktErr struct {
	Error struct {
		Code   string              `json:"code"`
		Fields map[string][]string `json:"fields"`
	} `json:"error"`
}

type mktEnv struct {
	t   *testing.T
	app *fiber.App
	db  *gorm.DB
}

// send calls the API and decodes data into out (nil to skip).
func (e mktEnv) send(u *models.User, method, path string, body, out interface{}) (int, mktErr) {
	e.t.Helper()
	resp, err := e.app.Test(testutil.AuthRequest(e.t, method, path, body, u.ID, u.Role), -1)
	require.NoError(e.t, err)
	var errBody mktErr
	switch {
	case resp.StatusCode == http.StatusNoContent:
	case resp.StatusCode >= 400:
		testutil.DecodeJSON(e.t, resp, &errBody)
	case out != nil:
		testutil.DecodeJSON(e.t, resp, &struct {
			Data interface{} `json:"data"`
		}{Data: out})
	}
	return resp.StatusCode, errBody
}

func (e mktEnv) card(u *models.User, body map[string]interface{}) mktCard {
	e.t.Helper()
	var card mktCard
	status, errBody := e.send(u, http.MethodPost, contentPath, body, &card)
	require.Equal(e.t, http.StatusCreated, status, "%+v", errBody)
	return card
}

func (e mktEnv) patch(u *models.User, id uint, body map[string]interface{}) mktCard {
	e.t.Helper()
	var card mktCard
	status, errBody := e.send(u, http.MethodPatch, fmt.Sprintf("%s/%d", contentPath, id), body, &card)
	require.Equal(e.t, http.StatusOK, status, "%+v", errBody)
	return card
}

// ready walks a new card to the ready stage.
func (e mktEnv) ready(u *models.User, title string) mktCard {
	e.t.Helper()
	c := e.card(u, map[string]interface{}{"title": title, "stage": "script", "script": "Say hi"})
	e.patch(u, c.ID, map[string]interface{}{"stage": "production"})
	return e.patch(u, c.ID, map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/file/d/1", "file_public": true})
}

func inDays(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }

func newMktEnv(t *testing.T) mktEnv {
	app, db := testutil.App(t)
	return mktEnv{t: t, app: app, db: db}
}

func TestMarketing_Roles(t *testing.T) {
	e := newMktEnv(t)
	marketer := testutil.CreateUser(t, e.db, models.RoleMarketing)
	card := e.card(marketer, map[string]interface{}{"title": "Open to the board"})

	marketingOnly := []string{
		"/marketing/insights", "/marketing/social-posts", "/marketing/social-stats",
		"/marketing/competitors", "/marketing/trends", "/marketing/hooks",
	}
	board := []string{"/marketing/contents", "/marketing/settings", fmt.Sprintf("/marketing/contents/%d", card.ID), fmt.Sprintf("/marketing/contents/%d/history", card.ID)}
	for role, want := range map[models.Role]struct{ board, marketing int }{
		models.RoleAdmin:        {200, 200},
		models.RoleSalesManager: {200, 200},
		models.RoleMarketing:    {200, 200},
		models.RoleOperation:    {200, 403},
		models.RoleSalesRep:     {403, 403},
	} {
		u := testutil.CreateUser(t, e.db, role)
		for _, p := range board {
			status, _ := e.send(u, http.MethodGet, "/api/v1"+p, nil, nil)
			assert.Equal(t, want.board, status, "%s %s", role, p)
		}
		for _, p := range marketingOnly {
			status, _ := e.send(u, http.MethodGet, "/api/v1"+p, nil, nil)
			assert.Equal(t, want.marketing, status, "%s %s", role, p)
		}
	}
	op := testutil.CreateUser(t, e.db, models.RoleOperation)
	for path, method := range map[string]string{
		contentPath: http.MethodPost, "/api/v1/marketing/settings": http.MethodPut,
		fmt.Sprintf("%s/%d", contentPath, card.ID): http.MethodDelete, fmt.Sprintf("%s/%d/schedule", contentPath, card.ID): http.MethodPut,
	} {
		status, _ := e.send(op, method, path, map[string]interface{}{"title": "x"}, nil)
		assert.Equal(t, http.StatusForbidden, status, "%s %s", method, path)
	}
}

func TestMarketing_CreateAndValidation(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	rep := testutil.CreateUser(t, e.db, models.RoleSalesRep)

	c := e.card(u, map[string]interface{}{"title": "  Three mistakes  "})
	assert.Equal(t, "Three mistakes", c.Title)
	assert.Equal(t, []string{"reel", "manual", "idea", "new"}, []string{c.Format, c.Source, c.Stage, c.IdeaStatus})
	assert.Equal(t, []uint{u.ID}, c.AssigneeIDs, "the creator by default")
	require.NotNil(t, c.DueDate)
	assert.Equal(t, inDays(2), *c.DueDate)
	assert.Nil(t, c.ApprovedAt)
	assert.Equal(t, []string{}, c.HookOptions)
	assert.Equal(t, map[string]string{}, c.Captions)
	assert.Equal(t, []mktPost{}, c.Posts)

	full := e.card(u, map[string]interface{}{
		"title": "Straight to script", "stage": "script", "format": "photo", "source": "hook", "due_date": inDays(9),
		"hook_options": []string{" One ", "", "Two"}, "selected_hook": 1, "captions": map[string]string{"facebook": " Hello ", "tiktok": " "},
		"assignee_ids": []uint{},
	})
	assert.Equal(t, "script", full.Stage)
	assert.NotNil(t, full.ApprovedAt, "added at script counts as approved")
	assert.Equal(t, inDays(9), *full.DueDate)
	assert.Equal(t, []string{"One", "Two"}, full.HookOptions, "blank lines are dropped")
	assert.Equal(t, 1, full.SelectedHook)
	assert.Equal(t, map[string]string{"facebook": "Hello"}, full.Captions)
	assert.Equal(t, []uint{}, full.AssigneeIDs)

	for name, tc := range map[string]struct {
		field, code string
		body        map[string]interface{}
	}{
		"no title":         {"title", "required", map[string]interface{}{}},
		"long title":       {"title", "too_long", map[string]interface{}{"title": string(make([]byte, 0, 1)) + longText(201)}},
		"format":           {"format", "invalid", map[string]interface{}{"title": "x", "format": "story"}},
		"stage":            {"stage", "invalid", map[string]interface{}{"title": "x", "stage": "posted"}},
		"too many hooks":   {"hook_options", "too_many", map[string]interface{}{"title": "x", "hook_options": []string{"a", "b", "c", "d"}}},
		"hook index":       {"selected_hook", "invalid", map[string]interface{}{"title": "x", "hook_options": []string{"a"}, "selected_hook": 1}},
		"caption channel":  {"captions", "invalid", map[string]interface{}{"title": "x", "captions": map[string]string{"line": "x"}}},
		"file link":        {"file_url", "invalid", map[string]interface{}{"title": "x", "file_url": "javascript:alert(1)"}},
		"due date":         {"due_date", "invalid", map[string]interface{}{"title": "x", "due_date": "31/12/2026"}},
		"sales rep":        {"assignee_ids", "invalid", map[string]interface{}{"title": "x", "assignee_ids": []uint{rep.ID}}},
		"unknown trend":    {"trend_id", "invalid", map[string]interface{}{"title": "x", "trend_id": 999}},
		"negative numbers": {"selected_hook", "invalid", map[string]interface{}{"title": "x", "selected_hook": -1}},
	} {
		status, errBody := e.send(u, http.MethodPost, contentPath, tc.body, nil)
		assert.Equal(t, http.StatusUnprocessableEntity, status, name)
		assert.Equal(t, []string{tc.code}, errBody.Error.Fields[tc.field], name)
	}
}

func longText(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

func TestMarketing_StageMoves(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	c := e.card(u, map[string]interface{}{"title": "Walk through", "format": "video"})
	path := fmt.Sprintf("%s/%d", contentPath, c.ID)
	move := func(body map[string]interface{}) (int, mktErr) { return e.send(u, http.MethodPatch, path, body, nil) }

	status, errBody := move(map[string]interface{}{"stage": "ready"})
	assert.Equal(t, http.StatusConflict, status, "no skipping")
	assert.Equal(t, "CONFLICT", errBody.Error.Code)
	for _, stage := range []string{"scheduled", "posted"} {
		status, _ = move(map[string]interface{}{"stage": stage})
		assert.Equal(t, http.StatusConflict, status, "%s only through the schedule", stage)
	}

	c = e.patch(u, c.ID, map[string]interface{}{"stage": "script"})
	assert.NotNil(t, c.ApprovedAt)
	assert.Equal(t, inDays(2), *c.DueDate)

	status, errBody = move(map[string]interface{}{"stage": "production"})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"required"}, errBody.Error.Fields["script"])
	c = e.patch(u, c.ID, map[string]interface{}{"stage": "production", "script": "Open with the problem"})
	assert.Equal(t, inDays(5), *c.DueDate, "a video gets 5 days")

	_, errBody = move(map[string]interface{}{"stage": "ready"})
	assert.Equal(t, []string{"required"}, errBody.Error.Fields["file_url"])
	_, errBody = move(map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/x"})
	assert.Equal(t, []string{"required"}, errBody.Error.Fields["file_public"])
	c = e.patch(u, c.ID, map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/x", "file_public": true, "due_date": inDays(4)})
	assert.Equal(t, "ready", c.Stage)
	assert.Equal(t, inDays(4), *c.DueDate, "a date sent with the move wins")

	c = e.patch(u, c.ID, map[string]interface{}{"file_url": ""})
	assert.False(t, c.FilePublic, "no link, nothing to vouch for")

	c = e.patch(u, c.ID, map[string]interface{}{"stage": "dropped"})
	assert.Nil(t, c.DueDate)
	c = e.patch(u, c.ID, map[string]interface{}{"stage": "idea"})
	assert.Equal(t, "new", c.IdeaStatus)
	assert.Nil(t, c.ApprovedAt)

	c = e.patch(u, c.ID, map[string]interface{}{"stage": "idea", "idea_status": "considering"})
	assert.Equal(t, "considering", c.IdeaStatus, "the same stage is not a move")

	var history []struct {
		Action  string                 `json:"action"`
		Details map[string]interface{} `json:"details"`
	}
	status, _ = e.send(u, http.MethodGet, path+"/history?per_page=50", nil, &history)
	require.Equal(t, http.StatusOK, status)
	require.NotEmpty(t, history)
	assert.Equal(t, "updated", history[0].Action)
	assert.Equal(t, []interface{}{"idea_status"}, history[0].Details["fields"])
	assert.Equal(t, "moved", history[1].Action)
	assert.Equal(t, map[string]interface{}{"from": "dropped", "to": "idea"}, history[1].Details)
	assert.Equal(t, "created", history[len(history)-1].Action)
}

func TestMarketing_HandOffAndMakers(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	editor := testutil.CreateUser(t, e.db, models.RoleOperation)
	designer := testutil.CreateUser(t, e.db, models.RoleOperation)

	var settings models.MarketingSettings
	status, _ := e.send(u, http.MethodGet, "/api/v1/marketing/settings", nil, &settings)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, models.DefaultContentStageDays, settings.StageDays)
	assert.Len(t, settings.Channels, 4)

	save := map[string]interface{}{
		"video_maker_id": editor.ID, "graphics_maker_id": designer.ID,
		"stage_days": map[string]int{"idea": 1, "script": 1, "reel": 7, "video": 8, "carousel": 3, "photo": 2, "ready": 1},
		"channels":   settings.Channels,
	}
	status, _ = e.send(u, http.MethodPut, "/api/v1/marketing/settings", save, &settings)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, 7, settings.StageDays.Reel)

	reel := e.card(u, map[string]interface{}{"title": "Reel", "stage": "script", "script": "s"})
	reel = e.patch(u, reel.ID, map[string]interface{}{"stage": "production"})
	assert.Equal(t, []uint{editor.ID}, reel.AssigneeIDs, "a reel goes to the video maker")
	assert.Equal(t, inDays(7), *reel.DueDate)
	photo := e.card(u, map[string]interface{}{"title": "Photo", "format": "photo", "stage": "script", "script": "s"})
	assert.Equal(t, []uint{designer.ID}, e.patch(u, photo.ID, map[string]interface{}{"stage": "production"}).AssigneeIDs)
	kept := e.card(u, map[string]interface{}{"title": "Kept", "stage": "script", "script": "s"})
	assert.Equal(t, []uint{u.ID}, e.patch(u, kept.ID, map[string]interface{}{"stage": "production", "assignee_ids": []uint{u.ID}}).AssigneeIDs, "a list sent with the move wins")

	// The editor is told, and can open it from the bell.
	var alerts []struct {
		Kind        string `json:"kind"`
		RelatedType string `json:"related_type"`
		RelatedID   uint   `json:"related_id"`
		RelatedName string `json:"related_name"`
	}
	_, _ = e.send(editor, http.MethodGet, "/api/v1/notifications", nil, &alerts)
	require.Len(t, alerts, 1)
	assert.Equal(t, "content_card_assigned", alerts[0].Kind)
	assert.Equal(t, "content_card", alerts[0].RelatedType)
	assert.Equal(t, reel.ID, alerts[0].RelatedID)
	assert.Equal(t, "Reel", alerts[0].RelatedName)

	// Operation works only on its own cards, and only on the file.
	reelPath, photoPath := fmt.Sprintf("%s/%d", contentPath, reel.ID), fmt.Sprintf("%s/%d", contentPath, photo.ID)
	status, _ = e.send(editor, http.MethodPatch, photoPath, map[string]interface{}{"note": "x"}, nil)
	assert.Equal(t, http.StatusForbidden, status, "someone else's card")
	for _, body := range []map[string]interface{}{{"title": "New"}, {"stage": "script"}, {"stage": "dropped"}, {"assignee_ids": []uint{}}} {
		status, _ = e.send(editor, http.MethodPatch, reelPath, body, nil)
		assert.Equal(t, http.StatusForbidden, status, "%v", body)
	}
	done := e.patch(editor, reel.ID, map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/r", "file_public": true, "length": "0:45"})
	assert.Equal(t, "ready", done.Stage)

	// Deleting: the creator or a manager.
	other := testutil.CreateUser(t, e.db, models.RoleMarketing)
	manager := testutil.CreateUser(t, e.db, models.RoleSalesManager)
	status, _ = e.send(other, http.MethodDelete, reelPath, nil, nil)
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = e.send(manager, http.MethodDelete, reelPath, nil, nil)
	assert.Equal(t, http.StatusNoContent, status)
	_, _ = e.send(editor, http.MethodGet, "/api/v1/notifications", nil, &alerts)
	assert.Empty(t, alerts, "a deleted card takes its alerts with it")

	// Someone who left is not handed new work.
	require.NoError(t, e.db.Model(editor).Update("is_active", false).Error)
	again := e.card(u, map[string]interface{}{"title": "Again", "stage": "script", "script": "s"})
	assert.Equal(t, []uint{u.ID}, e.patch(u, again.ID, map[string]interface{}{"stage": "production"}).AssigneeIDs)

	for field, body := range map[string]interface{}{
		"stage_days":     map[string]interface{}{"stage_days": map[string]int{"idea": 0}, "channels": settings.Channels},
		"channels":       map[string]interface{}{"stage_days": settings.StageDays, "channels": settings.Channels[:2]},
		"video_maker_id": map[string]interface{}{"stage_days": settings.StageDays, "channels": settings.Channels, "video_maker_id": editor.ID},
	} {
		status, errBody := e.send(u, http.MethodPut, "/api/v1/marketing/settings", body, nil)
		assert.Equal(t, http.StatusUnprocessableEntity, status, field)
		assert.Contains(t, errBody.Error.Fields, field)
	}
}

func TestMarketing_Schedule(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	c := e.ready(u, "To schedule")
	path := fmt.Sprintf("%s/%d/schedule", contentPath, c.ID)
	slot := func(ch, date, clock string) map[string]string {
		return map[string]string{"channel": ch, "post_date": date, "post_time": clock}
	}
	put := func(card *mktCard, slots ...map[string]string) (int, mktErr) {
		return e.send(u, http.MethodPut, path, map[string]interface{}{"posts": slots}, card)
	}

	for field, slots := range map[string][]map[string]string{
		"posts":           {},
		"posts.instagram": {slot("instagram", inDays(-1), "07:30")},
		"posts.tiktok":    {slot("tiktok", inDays(1), "25:00")},
	} {
		status, errBody := put(nil, slots...)
		assert.Equal(t, http.StatusUnprocessableEntity, status, field)
		assert.Contains(t, errBody.Error.Fields, field)
	}
	idea := e.card(u, map[string]interface{}{"title": "Still an idea"})
	status, _ := e.send(u, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, idea.ID),
		map[string]interface{}{"posts": []map[string]string{slot("tiktok", inDays(1), "19:00")}}, nil)
	assert.Equal(t, http.StatusConflict, status)

	status, _ = put(&c, slot("instagram", inDays(2), "07:30"), slot("tiktok", inDays(1), "19:00"), slot("facebook", inDays(3), "20:00"))
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "scheduled", c.Stage)
	assert.Equal(t, inDays(1), *c.DueDate, "due on the first post")
	require.Len(t, c.Posts, 3)

	// Leaving a channel out calls it off.
	status, _ = put(&c, slot("instagram", inDays(2), "08:00"), slot("tiktok", inDays(1), "19:00"))
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "cancelled", c.post("facebook").Status)
	assert.Equal(t, "08:00", c.post("instagram").PostTime)

	mark := func(p mktPost, body map[string]interface{}) int {
		status, _ := e.send(u, http.MethodPatch, fmt.Sprintf("/api/v1/marketing/posts/%d", p.ID), body, &c)
		return status
	}
	require.Equal(t, http.StatusOK, mark(c.post("tiktok"), map[string]interface{}{"status": "posted", "post_url": "https://www.tiktok.com/@x/video/1"}))
	assert.Equal(t, "scheduled", c.Stage, "instagram is still to go out")
	assert.Equal(t, inDays(2), *c.DueDate)
	assert.NotNil(t, c.post("tiktok").PostedAt)

	require.Equal(t, http.StatusOK, mark(c.post("instagram"), map[string]interface{}{"status": "failed", "failure_reason": "Wrong size"}))
	assert.Equal(t, "posted", c.Stage)
	assert.Equal(t, "Wrong size", c.post("instagram").FailureReason)
	assert.Nil(t, c.DueDate)

	// A retry needs a new time.
	require.NoError(t, e.db.Model(&models.ContentPost{}).Where("id = ?", c.post("instagram").ID).Update("post_date", inDays(-1)).Error)
	assert.Equal(t, http.StatusUnprocessableEntity, mark(c.post("instagram"), map[string]interface{}{"status": "scheduled"}))
	require.Equal(t, http.StatusOK, mark(c.post("instagram"), map[string]interface{}{"status": "scheduled", "post_date": inDays(4), "post_time": "09:00"}))
	assert.Equal(t, "scheduled", c.Stage)
	assert.Empty(t, c.post("instagram").FailureReason)
	assert.Equal(t, http.StatusConflict, mark(c.post("facebook"), map[string]interface{}{"status": "posted"}))
	status, errBody := put(nil, slot("tiktok", inDays(2), "10:00"))
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"already_posted"}, errBody.Error.Fields["posts.tiktok"])

	// Calling the rest off leaves the card where its posted channel puts it.
	status, _ = e.send(u, http.MethodDelete, path, nil, &c)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "posted", c.Stage)
	status, _ = e.send(u, http.MethodDelete, path, nil, nil)
	assert.Equal(t, http.StatusConflict, status, "nothing left to call off")

	fresh := e.ready(u, "Called off")
	freshPath := fmt.Sprintf("%s/%d/schedule", contentPath, fresh.ID)
	_, _ = e.send(u, http.MethodPut, freshPath, map[string]interface{}{"posts": []map[string]string{slot("youtube", inDays(1), "12:00")}}, &fresh)
	require.Equal(t, "scheduled", fresh.Stage)
	_, _ = e.send(u, http.MethodDelete, freshPath, nil, &fresh)
	assert.Equal(t, "ready", fresh.Stage)
	assert.Equal(t, inDays(1), *fresh.DueDate)
}

func TestMarketing_ListFilters(t *testing.T) {
	e := newMktEnv(t)
	u := testutil.CreateUser(t, e.db, models.RoleMarketing)
	op := testutil.CreateUser(t, e.db, models.RoleOperation)
	a := e.card(u, map[string]interface{}{"title": "Alpha", "due_date": inDays(5)})
	b := e.card(u, map[string]interface{}{"title": "Beta", "hook_options": []string{"Stop 100% guessing"}, "due_date": inDays(1), "assignee_ids": []uint{op.ID}})
	d := e.card(u, map[string]interface{}{"title": "Old", "assignee_ids": []uint{}})
	require.NoError(t, e.db.Model(&models.ContentCard{}).Where("id = ?", d.ID).
		Updates(map[string]interface{}{"stage": "posted", "due_date": nil, "stage_entered_at": time.Now().AddDate(0, 0, -40)}).Error)
	s := e.ready(u, "Scheduled")
	_, _ = e.send(u, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, s.ID),
		map[string]interface{}{"posts": []map[string]string{{"channel": "tiktok", "post_date": inDays(3), "post_time": "10:00"}}}, nil)

	ids := func(q string) []uint { return listIDs(t, e.app, contentPath+q, u.ID, u.Role) }
	assert.Equal(t, []uint{b.ID, s.ID, a.ID, d.ID}, ids(""), "due first, no date last")
	assert.Equal(t, []uint{b.ID, a.ID}, ids("?stage=idea"))
	assert.Equal(t, []uint{s.ID, d.ID}, ids("?stage=scheduled,posted"))
	assert.Equal(t, []uint{b.ID}, ids(fmt.Sprintf("?assigned_to=%d", op.ID)))
	assert.Equal(t, []uint{b.ID}, ids("?q=100%25"))
	assert.Equal(t, []uint{b.ID, s.ID, a.ID}, ids("?posted_within_days=30"))
	assert.Equal(t, []uint{s.ID}, ids("?post_from="+inDays(2)+"&post_to="+inDays(4)))
	assert.Empty(t, ids("?post_from="+inDays(4)))
	for _, q := range []string{"?stage=nope", "?assigned_to=me", "?posted_within_days=0", "?post_from=soon", "?post_from=2026-12-05&post_to=2026-12-01"} {
		status, _ := e.send(u, http.MethodGet, contentPath+q, nil, nil)
		assert.Equal(t, http.StatusUnprocessableEntity, status, q)
	}
}
