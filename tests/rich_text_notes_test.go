package apitests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// Rich-text notes: Activity.notes, Team Board comment bodies and Outcome
// note content store sanitized HTML (internal/utils/richtext.go).

const dirtyNote = `<p>Hello <strong>world</strong></p><script>alert(1)</script><img src=x onerror=alert(1)>` +
	`<a href="javascript:alert(1)">bad</a> <a href="https://example.com" onclick="x()">ok</a>`
const cleanNote = `<p>Hello <strong>world</strong></p>bad <a href="https://example.com" target="_blank" rel="noopener noreferrer nofollow">ok</a>`

func TestRichText_ActivityCreateAndUpdate(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	mentioned := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)
	var created struct {
		Data models.Activity `json:"data"`
	}

	// Sanitized on create (also through the Open API handler, which is the same one).
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "notes": dirtyNote, "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, cleanNote, created.Data.Notes)
	var stored models.Activity
	require.NoError(t, db.First(&stored, created.Data.ID).Error)
	assert.Equal(t, cleanNote, stored.Notes)

	// Legacy plain text is stored as given, newlines kept.
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "notes": "line1\nline2 & more", "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "line1\nline2 & more", created.Data.Notes)

	// An empty editor body stores as "" on create; the raw cap is 422 too_long.
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "call", "subject": "s", "notes": "<p><br></p>", "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "", created.Data.Notes)
	var errBody map[string]interface{}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "notes": "<p>" + strings.Repeat("a", 20001) + "</p>", "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role), &errBody)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(errBody, "notes"), "too_long")

	// Mention ids derived from data-mention when the client omits them; the
	// notification body is plain text.
	html := `<p><span data-mention="` + itoa(mentioned.ID) + `" class="x">@` + fullName(mentioned) + `</span> please <em>check</em></p><ul><li>one</li></ul>`
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities", map[string]interface{}{
		"type": "note", "subject": "Ping", "notes": html, "related_type": "company", "related_id": company.ID,
	}, author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, []int64{int64(mentioned.ID)}, []int64(created.Data.MentionedUserIDs))
	assert.Contains(t, created.Data.Notes, `<span data-mention="`+itoa(mentioned.ID)+`">`)
	assert.NotContains(t, created.Data.Notes, "class")
	rows, total := getNotifications(t, app, mentioned, "")
	require.EqualValues(t, 1, total)
	assert.Equal(t, "@"+fullName(mentioned)+" please check\n- one", rows[0].Body)

	// Update sanitizes the same way, and blanking is still 422 required.
	path := "/api/v1/activities/" + itoa(created.Data.ID)
	var upd struct {
		Data models.Activity `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{"notes": dirtyNote}, author.ID, author.Role), &upd)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, cleanNote, upd.Data.Notes)
	assert.Empty(t, upd.Data.MentionedUserIDs, "the mention is gone from the new note")
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{"subject": "", "notes": "<p></p>"}, author.ID, author.Role), &errBody)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(errBody, "notes"), "required")
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, map[string]interface{}{"notes": "<script>x</script><p>" + strings.Repeat("a", 20001)}, author.ID, author.Role), &errBody)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(errBody, "notes"), "too_long")

	// Search matches the text, not tag or attribute names.
	list := func(q string) int {
		var out struct {
			Data []models.Activity `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/activities?search="+q, nil, author.ID, author.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return len(out.Data)
	}
	assert.Equal(t, 2, list("world"), "the created and the edited note")
	assert.Equal(t, 0, list("strong"))
	assert.Equal(t, 0, list("noopener"))
}

func TestRichText_TeamBoardComments(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	mentioned := testutil.CreateUser(t, db, models.RoleMarketing)
	card := e.create(author, map[string]interface{}{"title": "Discuss"})
	path := teamBoardPath + "/" + itoa(card.ID) + "/comments"

	resp, out := e.raw(author, http.MethodPost, path, map[string]interface{}{"body": dirtyNote})
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, cleanNote, out["data"].(map[string]interface{})["body"])

	html := `<p>Hi <span data-mention="` + itoa(mentioned.ID) + `">@` + fullName(mentioned) + `</span><br>thanks</p>`
	resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": html})
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	data := out["data"].(map[string]interface{})
	assert.Equal(t, html, data["body"])
	assert.Equal(t, []interface{}{float64(mentioned.ID)}, data["mentioned_user_ids"])
	rows, total := getNotifications(t, app, mentioned, "")
	require.EqualValues(t, 1, total)
	assert.Equal(t, "Hi @"+fullName(mentioned)+"\nthanks", rows[0].Body)

	// Empty and too long (plain text 4000, raw 20000).
	for _, empty := range []string{"<p></p>", "<p><br></p>", "<script>x</script>"} {
		resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": empty})
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, empty)
		assert.Contains(t, errCodes(out, "body"), "required")
	}
	resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": "<p><b>" + strings.Repeat("x", 4001) + "</b></p>"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "body"), "too_long")
	resp, _ = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": "<p><b>" + strings.Repeat("x", 4000) + "</b></p>"})
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "markup doesn't count toward 4000")
	resp, out = e.raw(author, http.MethodPost, path, map[string]interface{}{"body": strings.Repeat("<b></b>", 3000)})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "body"), "too_long", "raw HTML over 20000 bytes")

	// Edit sanitizes too.
	cid := itoa(uint(data["id"].(float64)))
	resp, out = e.raw(author, http.MethodPut, tbCommentsPath+"/"+cid, map[string]interface{}{"body": dirtyNote})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, cleanNote, out["data"].(map[string]interface{})["body"])
	resp, out = e.raw(author, http.MethodPut, tbCommentsPath+"/"+cid, map[string]interface{}{"body": "<p> </p>"})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "body"), "required")
}

func TestRichText_OutcomeNotes(t *testing.T) {
	app, db := testutil.App(t)
	author := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, nil)
	path := "/api/v1/deals/" + itoa(deal.ID) + "/outcome-notes"
	note := func(content string) map[string]interface{} {
		return map[string]interface{}{"note_date": outcomeToday(), "content": content}
	}

	var created struct {
		Data models.OutcomeNote `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path, note(dirtyNote), author.ID, author.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, cleanNote, created.Data.Content)

	code, out := sendOutcome(t, app, http.MethodPost, path, note("<p><br></p>"), author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"required"}, out.Error.Fields["content"])
	code, out = sendOutcome(t, app, http.MethodPost, path, note("<p><em>"+strings.Repeat("x", 2001)+"</em></p>"), author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"too_long"}, out.Error.Fields["content"])
	code, _ = sendOutcome(t, app, http.MethodPost, path, note("<p><em>"+strings.Repeat("x", 2000)+"</em></p>"), author)
	assert.Equal(t, http.StatusCreated, code, "markup doesn't count toward 2000")
	code, out = sendOutcome(t, app, http.MethodPost, path, note(strings.Repeat("<i></i>", 4000)), author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"too_long"}, out.Error.Fields["content"])

	// PUT sanitizes the same way.
	put := "/api/v1/outcome-notes/" + itoa(created.Data.ID)
	var upd struct {
		Data models.OutcomeNote `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, put, note("<h2>T</h2><script>x</script><p>y</p>"), author.ID, author.Role), &upd)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "<h2>T</h2><p>y</p>", upd.Data.Content)
	code, out = sendOutcome(t, app, http.MethodPut, put, note("<p></p>"), author)
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Equal(t, []string{"required"}, out.Error.Fields["content"])
}

func TestRichText_TaskDescription(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)
	due := time.Now().AddDate(0, 0, 3).Format(time.RFC3339)
	send := func(method, path string, body map[string]interface{}, out interface{}) *http.Response {
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out)
	}
	base := func(desc string) map[string]interface{} {
		return map[string]interface{}{"related_type": "deal", "related_id": deal.ID, "title": "Call", "due_date": due, "description": desc}
	}
	var created struct {
		Data models.Task `json:"data"`
	}
	require.Equal(t, http.StatusCreated, send(http.MethodPost, "/api/v1/tasks", base(dirtyNote), &created).StatusCode)
	assert.Equal(t, cleanNote, created.Data.Description)
	var stored models.Task
	require.NoError(t, db.First(&stored, created.Data.ID).Error)
	assert.Equal(t, cleanNote, stored.Description)

	// Plain text passes through; an empty editor body is "".
	require.Equal(t, http.StatusCreated, send(http.MethodPost, "/api/v1/tasks", base("a\nb & c"), &created).StatusCode)
	assert.Equal(t, "a\nb & c", created.Data.Description)
	require.Equal(t, http.StatusCreated, send(http.MethodPost, "/api/v1/tasks", base("<p><br></p>"), &created).StatusCode)
	assert.Equal(t, "", created.Data.Description)
	var errBody map[string]interface{}
	resp := send(http.MethodPost, "/api/v1/tasks", base("<p>"+strings.Repeat("a", 20001)), &errBody)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(errBody, "description"), "too_long")

	// PATCH sanitizes; omitting description keeps it.
	path := "/api/v1/tasks/" + itoa(stored.ID)
	var upd struct {
		Data models.Task `json:"data"`
	}
	require.Equal(t, http.StatusOK, send(http.MethodPatch, path, map[string]interface{}{"description": "<h2>T</h2><script>x</script><p>find me</p>"}, &upd).StatusCode)
	assert.Equal(t, "<h2>T</h2><p>find me</p>", upd.Data.Description)
	require.Equal(t, http.StatusOK, send(http.MethodPatch, path, map[string]interface{}{"title": "New"}, &upd).StatusCode)
	assert.Equal(t, "<h2>T</h2><p>find me</p>", upd.Data.Description)
	resp = send(http.MethodPatch, path, map[string]interface{}{"description": "<p>" + strings.Repeat("a", 20001)}, &errBody)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

	// Search matches text, not tags.
	count := func(q string) int {
		var out struct {
			Data []models.Task `json:"data"`
		}
		require.Equal(t, http.StatusOK, send(http.MethodGet, "/api/v1/tasks?search="+q, nil, &out).StatusCode)
		return len(out.Data)
	}
	assert.Equal(t, 1, count("find"))
	assert.Equal(t, 0, count("h2"))

	// Campaign bulk tasks sanitize the shared description.
	campaign := models.Campaign{Name: "Win-back"}
	require.NoError(t, db.Create(&campaign).Error)
	company := seedCompany(t, db)
	resp = send(http.MethodPost, "/api/v1/campaigns/"+itoa(campaign.ID)+"/tasks", map[string]interface{}{
		"targets": []map[string]interface{}{{"related_type": "company", "related_id": company.ID}},
		"title":   "Reach out", "due_date": due, "description": dirtyNote,
	}, nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	var bulk models.Task
	require.NoError(t, db.Where("campaign_id = ?", campaign.ID).First(&bulk).Error)
	assert.Equal(t, cleanNote, bulk.Description)
}

func TestRichText_TeamBoardCardDescription(t *testing.T) {
	app, db := testutil.App(t)
	e := tbEnv{t: t, app: app}
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	card := e.create(rep, map[string]interface{}{"title": "T", "description": dirtyNote})
	assert.Equal(t, cleanNote, card.Description)
	plain := e.create(rep, map[string]interface{}{"title": "P", "description": "x\ny"})
	assert.Equal(t, "x\ny", plain.Description)
	empty := e.create(rep, map[string]interface{}{"title": "E", "description": "<p></p>"})
	assert.Equal(t, "", empty.Description)
	resp, out := e.raw(rep, http.MethodPost, teamBoardPath, map[string]interface{}{"title": "L", "description": "<p>" + strings.Repeat("a", 20001)})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "description"), "too_long")

	path := teamBoardPath + "/" + itoa(card.ID)
	resp, out = e.raw(rep, http.MethodPatch, path, map[string]interface{}{"description": "<h3>H</h3><iframe></iframe><p>needle</p>"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "<h3>H</h3><p>needle</p>", out["data"].(map[string]interface{})["description"])
	resp, out = e.raw(rep, http.MethodPatch, path, map[string]interface{}{"description": "<p>" + strings.Repeat("a", 20001)})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, errCodes(out, "description"), "too_long")

	// q matches text, not tags.
	q := func(s string) int {
		_, out := e.raw(rep, http.MethodGet, teamBoardPath+"?q="+s, nil)
		return len(out["data"].([]interface{}))
	}
	assert.Equal(t, 1, q("needle"))
	assert.Equal(t, 0, q("h3"))

	// Recurrence copies the stored (sanitized) description.
	rec := e.create(rep, map[string]interface{}{"title": "R", "description": dirtyNote, "due_date": day(2), "recurrence": "daily"})
	resp, _ = e.raw(rep, http.MethodPatch, teamBoardPath+"/"+itoa(rec.ID)+"/move", map[string]interface{}{"status": "done"})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var next models.TeamBoardCard
	require.NoError(t, db.Where("title = ? AND id <> ?", "R", rec.ID).First(&next).Error)
	assert.Equal(t, cleanNote, next.Description)
}

// Lead, Prospect and Company `notes` are rich text too (create, PUT and PATCH
// all go through the same sanitizer). Contacts, Deals, Quotes and Projects
// keep plain text.
func TestRichText_RecordNotes(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	send := func(method, path string, body map[string]interface{}, out interface{}) *http.Response {
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out)
	}
	var errBody map[string]interface{}

	company := seedCompany(t, db)
	lead := seedLead(t, db, nil)
	prospect := seedProspect(t, db, nil)

	// What each entity needs on a create, besides notes.
	creates := []struct {
		name, path string
		body       map[string]interface{}
		id         uint
		read       func(id uint) string
	}{
		{"company", "/api/v1/companies", map[string]interface{}{"name": "Notes Co"}, company.ID, func(id uint) string {
			var r models.Company
			require.NoError(t, db.First(&r, id).Error)
			return r.Notes
		}},
		{"lead", "/api/v1/leads", map[string]interface{}{"name": "Notes Lead", "source": lead.Source, "status": lead.Status}, lead.ID, func(id uint) string {
			var r models.Lead
			require.NoError(t, db.First(&r, id).Error)
			return r.Notes
		}},
		{"prospect", "/api/v1/prospects", map[string]interface{}{"name": "Notes Prospect", "business_unit": "Project", "source": lead.Source, "status": prospect.Status}, prospect.ID, func(id uint) string {
			var r models.Prospect
			require.NoError(t, db.First(&r, id).Error)
			return r.Notes
		}},
	}
	for _, e := range creates {
		t.Run(e.name, func(t *testing.T) {
			withNotes := func(notes string) map[string]interface{} {
				b := map[string]interface{}{"notes": notes}
				for k, v := range e.body {
					b[k] = v
				}
				return b
			}
			// Create sanitizes; plain text passes through; an empty editor body is "".
			var created struct {
				Data struct {
					ID    uint   `json:"id"`
					Notes string `json:"notes"`
				} `json:"data"`
			}
			resp0 := send(http.MethodPost, e.path, withNotes(dirtyNote), &created)
			require.Equal(t, http.StatusCreated, resp0.StatusCode)
			assert.Equal(t, cleanNote, created.Data.Notes)
			assert.Equal(t, cleanNote, e.read(created.Data.ID))
			e.body["name"] = e.body["name"].(string) + " 2"
			require.Equal(t, http.StatusCreated, send(http.MethodPost, e.path, withNotes("a\nb & c"), &created).StatusCode)
			assert.Equal(t, "a\nb & c", created.Data.Notes)
			e.body["name"] = e.body["name"].(string) + " 3"
			require.Equal(t, http.StatusCreated, send(http.MethodPost, e.path, withNotes("<p><br></p>"), &created).StatusCode)
			assert.Equal(t, "", created.Data.Notes)
			resp := send(http.MethodPost, e.path, withNotes("<p>"+strings.Repeat("a", 20001)), &errBody)
			assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
			assert.Contains(t, errCodes(errBody, "notes"), "too_long")

			// PATCH sanitizes; a PATCH of another key keeps the stored notes.
			path := e.path + "/" + itoa(e.id)
			var upd struct {
				Data struct {
					Notes string `json:"notes"`
				} `json:"data"`
			}
			require.Equal(t, http.StatusOK, send(http.MethodPatch, path, map[string]interface{}{"notes": "<h2>T</h2><script>x</script><p>find me</p>"}, &upd).StatusCode)
			assert.Equal(t, "<h2>T</h2><p>find me</p>", upd.Data.Notes)
			require.Equal(t, http.StatusOK, send(http.MethodPatch, path, map[string]interface{}{"name": "Renamed " + e.name}, &upd).StatusCode)
			assert.Equal(t, "<h2>T</h2><p>find me</p>", upd.Data.Notes)
			resp = send(http.MethodPatch, path, map[string]interface{}{"notes": "<p>" + strings.Repeat("a", 20001)}, &errBody)
			assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
			assert.Equal(t, "<h2>T</h2><p>find me</p>", e.read(e.id))
		})
	}
}
