package apitests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// An idea from Sales reaches the Marketing team at once, and its sender
// hears why it was dropped.
func TestMarketingAlerts_IdeaReceivedAndDropped(t *testing.T) {
	e := newMktEnv(t)
	rep, admin := testutil.CreateUser(t, e.db, models.RoleSalesRep), testutil.CreateUser(t, e.db, models.RoleAdmin)
	send := func(u *models.User, title string) (idea mktIdea) {
		status, errBody := e.send(u, http.MethodPost, mktPath+"/idea-requests", map[string]interface{}{"title": title, "note": "Asked twice"}, &idea)
		require.Equal(t, http.StatusCreated, status, "%+v", errBody)
		return idea
	}
	send(rep, "Nobody in Marketing yet")
	assert.Len(t, e.bells(admin, "content_idea_received"), 1, "the managers, while Marketing has no user")

	ann, ben := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleMarketing)
	idea := send(rep, "Can it print tax invoices?")
	for _, u := range []*models.User{ann, ben} {
		bells := e.bells(u, "content_idea_received")
		require.Len(t, bells, 1)
		assert.Equal(t, idea.ID, bells[0].RelatedID)
		assert.Equal(t, "Asked twice", bells[0].Body)
	}
	assert.Len(t, e.bells(admin, "content_idea_received"), 1)
	send(ann, "My own")
	assert.Len(t, e.bells(ann, "content_idea_received"), 1, "not about their own")
	assert.Len(t, e.bells(ben, "content_idea_received"), 2)

	path := fmt.Sprintf("%s/%d", contentPath, idea.ID)
	status, errBody := e.send(ann, http.MethodPatch, path, map[string]interface{}{"drop_reason": "x"}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"invalid"}, errBody.Error.Fields["drop_reason"], "only with a drop")
	status, errBody = e.send(ann, http.MethodPatch, path, map[string]interface{}{"stage": "dropped", "drop_reason": strings.Repeat("x", 301)}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"too_long"}, errBody.Error.Fields["drop_reason"])

	dropped := e.patch(ann, idea.ID, map[string]interface{}{"stage": "dropped", "drop_reason": "Covered last month"})
	assert.Equal(t, "Covered last month", dropped.DropReason)
	bells := e.bells(rep, "content_request_dropped")
	require.Len(t, bells, 1)
	assert.Equal(t, "Covered last month", bells[0].Body)
	assert.Equal(t, idea.ID, bells[0].RelatedID)
	var mine []struct {
		ID         uint   `json:"id"`
		DropReason string `json:"drop_reason"`
	}
	e.send(rep, http.MethodGet, mktPath+"/idea-requests", nil, &mine)
	require.Len(t, mine, 2)
	assert.Equal(t, "Covered last month", mine[0].DropReason)
	var history []struct {
		Action  string                 `json:"action"`
		Details map[string]interface{} `json:"details"`
	}
	e.send(ann, http.MethodGet, path+"/history", nil, &history)
	assert.Equal(t, "Covered last month", history[0].Details["reason"])

	assert.Empty(t, e.patch(ann, idea.ID, map[string]interface{}{"stage": "idea"}).DropReason, "gone with the drop")
	own := e.card(ann, map[string]interface{}{"title": "Own"})
	e.patch(ben, own.ID, map[string]interface{}{"stage": "dropped"})
	assert.Empty(t, e.bells(ann, "content_request_dropped"), "nobody sent it in")
}

// The maker's hand-in is what the marketer waits for.
func TestMarketingAlerts_CardReady(t *testing.T) {
	e := newMktEnv(t)
	ann, ben, maker := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleOperation)
	card := e.card(ann, map[string]interface{}{"title": "Edit me", "stage": "script", "script": "Say hi"})
	e.patch(ann, card.ID, map[string]interface{}{"stage": "production", "assignee_ids": []uint{maker.ID}})
	handIn := map[string]interface{}{"stage": "ready", "file_url": "https://drive.google.com/x", "file_public": true}
	e.patch(maker, card.ID, handIn)
	bells := e.bells(ann, "content_card_ready")
	require.Len(t, bells, 1)
	assert.Equal(t, card.ID, bells[0].RelatedID)
	assert.Empty(t, e.bells(ben, "content_card_ready"))

	e.patch(ann, card.ID, map[string]interface{}{"stage": "production"})
	e.patch(ben, card.ID, handIn)
	assert.Len(t, e.bells(ann, "content_card_ready"), 1, "a marketer's own move tells nobody")
}

func TestMarketing_RepeatingCard(t *testing.T) {
	e := newMktEnv(t)
	ann, ben, maker := testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleMarketing), testutil.CreateUser(t, e.db, models.RoleOperation)
	status, errBody := e.send(ann, http.MethodPost, contentPath, map[string]interface{}{"title": "x", "repeat": "yearly"}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, errBody.Error.Fields, "repeat")
	assert.Equal(t, "none", e.card(ann, map[string]interface{}{"title": "Once"}).Repeat)

	card := e.ready(ann, "Tip of the week")
	e.patch(ann, card.ID, map[string]interface{}{"repeat": "weekly", "note": "Under a minute", "hook_options": []string{"One", "Two"}, "selected_hook": 1, "assignee_ids": []uint{maker.ID}})
	list := func() (cards []mktCard) {
		e.send(ann, http.MethodGet, contentPath+"?stage=script", nil, &cards)
		return cards
	}
	posted := e.post(ben, card, map[string]string{"instagram": "https://instagram.com/p/tip1"})
	assert.Equal(t, "posted", posted.Stage)
	assert.Equal(t, "none", posted.Repeat, "the next one carries it on")

	next := list()
	require.Len(t, next, 1)
	assert.Equal(t, "Tip of the week", next[0].Title)
	assert.Equal(t, "weekly", next[0].Repeat)
	assert.Equal(t, "Say hi", next[0].Script)
	assert.Equal(t, 1, next[0].SelectedHook)
	assert.Empty(t, next[0].FileURL)
	assert.Empty(t, next[0].Posts)
	assert.Equal(t, []uint{ann.ID}, next[0].AssigneeIDs, "back to the marketer, not the maker")
	// A week on, less 3 days to make a reel and 1 to schedule it.
	assert.Equal(t, inDays(3), (*next[0].DueDate)[:10])
	assert.Len(t, e.bells(ann, "content_card_assigned"), 1)

	undo := fmt.Sprintf("%s/posts/%d", mktPath, posted.post("instagram").ID)
	e.send(ann, http.MethodPatch, undo, map[string]interface{}{"status": "scheduled"}, nil)
	e.send(ann, http.MethodPatch, undo, map[string]interface{}{"status": "posted"}, nil)
	assert.Len(t, list(), 1, "never two")
}

func TestMarketing_CaptionEndings(t *testing.T) {
	e := newMktEnv(t)
	ann := testutil.CreateUser(t, e.db, models.RoleMarketing)
	type settings struct {
		StageDays map[string]int           `json:"stage_days"`
		Channels  []map[string]interface{} `json:"channels"`
	}
	var s settings
	e.send(ann, http.MethodGet, mktPath+"/settings", nil, &s)
	assert.Equal(t, "", s.Channels[0]["caption_ending"])
	s.Channels[0]["caption_ending"] = " #erp {link} "
	status, errBody := e.send(ann, http.MethodPut, mktPath+"/settings", s, &s)
	require.Equal(t, http.StatusOK, status, "%+v", errBody)
	assert.Equal(t, "#erp {link}", s.Channels[0]["caption_ending"])

	delete(s.Channels[0], "caption_ending")
	e.send(ann, http.MethodPut, mktPath+"/settings", s, &s)
	assert.Equal(t, "#erp {link}", s.Channels[0]["caption_ending"], "omitted = kept")

	s.Channels[1]["caption_ending"] = strings.Repeat("x", 1001)
	status, errBody = e.send(ann, http.MethodPut, mktPath+"/settings", s, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []string{"too_long"}, errBody.Error.Fields["caption_ending.tiktok"])
}

func TestMarketing_PostsDueCount(t *testing.T) {
	e := newMktEnv(t)
	ann := testutil.CreateUser(t, e.db, models.RoleMarketing)
	card := e.ready(ann, "Tour")
	status, _ := e.send(ann, http.MethodPut, fmt.Sprintf("%s/%d/schedule", contentPath, card.ID), map[string]interface{}{
		"posts": []map[string]string{{"channel": "instagram", "post_date": inDays(1), "post_time": "09:00"}, {"channel": "tiktok", "post_date": inDays(1), "post_time": "09:00"}},
	}, &card)
	require.Equal(t, http.StatusOK, status)
	due := func() int64 {
		var out struct {
			Work struct {
				PostsDue int64 `json:"posts_due"`
			} `json:"work"`
		}
		e.send(ann, http.MethodGet, mktPath+"/insights", nil, &out)
		return out.Work.PostsDue
	}
	assert.Zero(t, due())
	require.NoError(t, e.db.Model(&models.ContentPost{}).Where("id = ?", card.post("tiktok").ID).Update("post_date", time.Now().AddDate(0, 0, -1)).Error)
	assert.EqualValues(t, 1, due())

	// What is still open, however long ago: the failed one on a card that is
	// otherwise out too, and nothing once both are settled.
	open := func() int {
		var list []mktCard
		e.send(ann, http.MethodGet, contentPath+"?open_posts=true", nil, &list)
		return len(list)
	}
	mark := func(channel, status string) {
		code, errBody := e.send(ann, http.MethodPatch, fmt.Sprintf("%s/posts/%d", mktPath, card.post(channel).ID), map[string]interface{}{"status": status}, nil)
		require.Equal(t, http.StatusOK, code, "%+v", errBody)
	}
	e.ready(ann, "Not scheduled")
	assert.Equal(t, 1, open())
	mark("instagram", "posted")
	mark("tiktok", "failed")
	require.NoError(t, e.db.Model(&models.ContentCard{}).Where("id = ?", card.ID).Update("stage_entered_at", time.Now().AddDate(0, 0, -90)).Error)
	assert.Equal(t, 1, open())
	mark("tiktok", "posted")
	assert.Zero(t, open())
}
