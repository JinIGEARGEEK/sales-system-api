package apitests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// createScopedKey issues a key through POST /admin/api-keys with a preset
// and/or explicit scopes.
func createScopedKey(t *testing.T, app *fiber.App, adminID, ownerID uint, preset string, scopes ...string) string {
	t.Helper()
	body := map[string]interface{}{"name": "Scoped key", "owner_user_id": ownerID}
	if preset != "" {
		body["preset"] = preset
	}
	if len(scopes) > 0 {
		body["scopes"] = scopes
	}
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/api-keys", body, adminID, models.RoleAdmin)
	var out struct {
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	resp := doJSON(t, app, req, &out)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	return out.Data.Key
}

func openStatus(t *testing.T, app *fiber.App, method, path string, body interface{}, key string) int {
	t.Helper()
	return doJSON(t, app, openRequest(t, method, path, body, key), nil).StatusCode
}

func TestOpenAPI_Scopes(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)

	// A key issued without scopes gets the legacy set: what the Open API
	// offered before scopes, and nothing new.
	legacy := createAPIKey(t, app, admin.ID, admin.ID)
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/companies", nil, legacy))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/deals/"+itoa(deal.ID)+"/payment-installments", nil, legacy))
	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodGet, "/api/v1/open/deals", nil, legacy))
	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodGet, "/api/v1/open/tasks", nil, legacy))

	// The expense preset reads deals but can't write companies.
	expense := createScopedKey(t, app, admin.ID, admin.ID, "expense")
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/deals", nil, expense))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/deals/"+itoa(deal.ID), nil, expense))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/deals/"+itoa(deal.ID)+"/payments", nil, expense))
	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodPost, "/api/v1/open/companies", map[string]interface{}{"name": "X"}, expense))

	// /open/me reports the key's scopes.
	var me struct {
		Data struct {
			Scopes    []string    `json:"scopes"`
			OwnerRole models.Role `json:"owner_role"`
		} `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/me", nil, expense), &me)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Contains(t, me.Data.Scopes, models.ScopeDealsRead)
	require.NotContains(t, me.Data.Scopes, models.ScopeCompaniesWrite)
	require.Equal(t, models.RoleAdmin, me.Data.OwnerRole)

	// Unknown scope / preset: 422.
	bad := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/api-keys",
		map[string]interface{}{"name": "x", "owner_user_id": admin.ID, "scopes": []string{"deals:delete"}}, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusUnprocessableEntity, doJSON(t, app, bad, nil).StatusCode)
	bad = testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/api-keys",
		map[string]interface{}{"name": "x", "owner_user_id": admin.ID, "preset": "everything"}, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusUnprocessableEntity, doJSON(t, app, bad, nil).StatusCode)

	// Replacing scopes takes effect immediately.
	var keyRow models.APIKey
	require.NoError(t, db.Order("id DESC").First(&keyRow).Error)
	upd := testutil.AuthRequest(t, http.MethodPut, "/api/v1/admin/api-keys/"+itoa(keyRow.ID)+"/scopes",
		map[string]interface{}{"scopes": []string{models.ScopeCompaniesRead}}, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, upd, nil).StatusCode)
	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodGet, "/api/v1/open/deals", nil, expense))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/companies", nil, expense))
}

// A scope never lifts the owner's role gate: a Production-owned operations
// key reaches tasks and projects but not deals.
func TestOpenAPI_ScopeDoesNotBypassRole(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	prod := testutil.CreateUser(t, db, models.RoleOperation)
	key := createScopedKey(t, app, admin.ID, prod.ID, "operations")

	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodGet, "/api/v1/open/deals", nil, key))
	require.Equal(t, fiber.StatusForbidden, openStatus(t, app, http.MethodGet, "/api/v1/open/companies", nil, key))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/projects", nil, key))
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet, "/api/v1/open/tasks", nil, key))
}

func TestOpenAPI_OperationsTasksAndActivities(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	key := createScopedKey(t, app, admin.ID, admin.ID, "operations")

	var task struct {
		Data models.Task `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodPost, "/api/v1/open/tasks", map[string]interface{}{
		"related_type": "company", "related_id": company.ID, "title": "Kick-off call",
		"due_date": time.Now().Add(48 * time.Hour).Format(time.RFC3339), "priority": "high",
	}, key), &task)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)

	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodPatch, "/api/v1/open/tasks/"+itoa(task.Data.ID)+"/toggle", nil, key))
	var got models.Task
	require.NoError(t, db.First(&got, task.Data.ID).Error)
	require.Equal(t, models.TaskStatusDone, got.Status)

	resp = doJSON(t, app, openRequest(t, http.MethodPost, "/api/v1/open/activities", map[string]interface{}{
		"type": "note", "subject": "Installed on site", "related_type": "company", "related_id": company.ID,
	}, key), nil)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodGet,
		"/api/v1/open/activities?related_type=company&related_id="+itoa(company.ID), nil, key))
}

func TestOpenAPI_UpdatedSinceOnLists(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	key := createScopedKey(t, app, admin.ID, admin.ID, "", models.ScopeLeadsRead)

	old := seedLead(t, db, nil)
	require.NoError(t, db.Model(old).UpdateColumn("updated_at", time.Now().Add(-72*time.Hour)).Error)
	fresh := seedLead(t, db, nil)
	fresh.Email = "fresh@example.com"
	require.NoError(t, db.Save(fresh).Error)

	since := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	var list struct {
		Data []models.Lead `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/leads?updated_since="+since+"&sort=updated_at", nil, key), &list)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 1)
	require.Equal(t, fresh.ID, list.Data[0].ID)

	require.Equal(t, fiber.StatusUnprocessableEntity, openStatus(t, app, http.MethodGet, "/api/v1/open/leads?updated_since=yesterday", nil, key))
}

func TestOpenAPI_OptionsIncludePipelineValues(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	key := createAPIKey(t, app, admin.ID, admin.ID)

	var out struct {
		Data map[string][]string `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/options", nil, key), &out)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	for _, k := range []string{"lead_sources", "prospect_sources", "prospect_stages", "pipeline_stages", "project_statuses", "task_priorities", "campaign_types", "lead_event_types"} {
		require.NotEmptyf(t, out.Data[k], "options.%s", k)
	}
	require.Contains(t, out.Data["pipeline_stages"], "Won")
	// Prospects share the Lead source list.
	require.Equal(t, out.Data["lead_sources"], out.Data["prospect_sources"])
}

func TestOpenAPI_ExternalRefs(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)
	other := seedDeal(t, db, nil)
	key := createScopedKey(t, app, admin.ID, admin.ID, "expense")

	put := func(body map[string]interface{}) int {
		return openStatus(t, app, http.MethodPut, "/api/v1/open/external-refs", body, key)
	}
	require.Equal(t, fiber.StatusOK, put(map[string]interface{}{"system": "Expense", "resource_type": "deal", "resource_id": deal.ID, "external_id": "EXP-1"}))
	// Same record, new id: replaced, not duplicated.
	require.Equal(t, fiber.StatusOK, put(map[string]interface{}{"system": "expense", "resource_type": "deal", "resource_id": deal.ID, "external_id": "EXP-2"}))
	// That id on another Deal: conflict.
	require.Equal(t, fiber.StatusConflict, put(map[string]interface{}{"system": "expense", "resource_type": "deal", "resource_id": other.ID, "external_id": "EXP-2"}))
	// Missing record, unknown type, bad system name.
	require.Equal(t, fiber.StatusNotFound, put(map[string]interface{}{"system": "expense", "resource_type": "deal", "resource_id": 9999, "external_id": "EXP-9"}))
	require.Equal(t, fiber.StatusUnprocessableEntity, put(map[string]interface{}{"system": "expense", "resource_type": "user", "resource_id": 1, "external_id": "U-1"}))
	require.Equal(t, fiber.StatusUnprocessableEntity, put(map[string]interface{}{"system": "has space", "resource_type": "deal", "resource_id": deal.ID, "external_id": "X"}))
	// The expense preset has no tasks:read, so it can't map tasks.
	require.Equal(t, fiber.StatusForbidden, put(map[string]interface{}{"system": "expense", "resource_type": "task", "resource_id": 1, "external_id": "T-1"}))

	var list struct {
		Data []models.ExternalRef `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/external-refs?system=expense&resource_type=deal&external_id=EXP-2", nil, key), &list)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 1)
	require.Equal(t, deal.ID, list.Data[0].ResourceID)
	refID := list.Data[0].ID

	// A key that can't read deals doesn't see deal mappings.
	marketing := createScopedKey(t, app, admin.ID, admin.ID, "marketing")
	resp = doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/external-refs?system=expense", nil, marketing), &list)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Empty(t, list.Data)

	require.Equal(t, fiber.StatusNotFound, openStatus(t, app, http.MethodDelete, "/api/v1/open/external-refs/"+itoa(refID), nil, marketing))
	require.Equal(t, fiber.StatusNoContent, openStatus(t, app, http.MethodDelete, "/api/v1/open/external-refs/"+itoa(refID), nil, key))
}

func TestOpenAPI_Consent(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	key := createScopedKey(t, app, admin.ID, admin.ID, "marketing")
	lead := seedLead(t, db, nil)
	other := seedLead(t, db, nil)

	require.Equal(t, fiber.StatusUnprocessableEntity, openStatus(t, app, http.MethodPut, "/api/v1/open/leads/"+itoa(lead.ID)+"/consent", map[string]interface{}{}, key))

	var out struct {
		Data models.Lead `json:"data"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodPut, "/api/v1/open/leads/"+itoa(lead.ID)+"/consent",
		map[string]interface{}{"marketing_consent": false, "source": "unsubscribe_link"}, key), &out)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.NotNil(t, out.Data.MarketingConsent)
	require.False(t, *out.Data.MarketingConsent)
	require.NotNil(t, out.Data.UnsubscribedAt)
	require.Equal(t, "unsubscribe_link", *out.Data.ConsentSource)

	// A later full-replace PUT of the Lead keeps the consent fields.
	require.Equal(t, fiber.StatusOK, openStatus(t, app, http.MethodPut, "/api/v1/open/leads/"+itoa(lead.ID),
		map[string]interface{}{"name": "Jordan Lee", "source": string(models.LeadSourceWebsite), "status": "Qualified"}, key))
	var reloaded models.Lead
	require.NoError(t, db.First(&reloaded, lead.ID).Error)
	require.NotNil(t, reloaded.MarketingConsent)
	require.False(t, *reloaded.MarketingConsent)

	var list struct {
		Data []models.Lead `json:"data"`
	}
	resp = doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/leads?marketing_consent=false", nil, key), &list)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 1)
	require.Equal(t, lead.ID, list.Data[0].ID)
	resp = doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/leads?marketing_consent=unknown", nil, key), &list)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.Len(t, list.Data, 1)
	require.Equal(t, other.ID, list.Data[0].ID)

	// Opting back in clears unsubscribed_at.
	resp = doJSON(t, app, openRequest(t, http.MethodPut, "/api/v1/open/leads/"+itoa(lead.ID)+"/consent",
		map[string]interface{}{"marketing_consent": true}, key), &out)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.True(t, *out.Data.MarketingConsent)
	require.Nil(t, out.Data.UnsubscribedAt)
}

type receivedHook struct {
	event, signature, timestamp string
	body                        []byte
}

func hookReceiver(t *testing.T, status int) (*httptest.Server, func() []receivedHook) {
	t.Helper()
	var mu sync.Mutex
	var got []receivedHook
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, receivedHook{r.Header.Get("X-Webhook-Event"), r.Header.Get("X-Webhook-Signature"), r.Header.Get("X-Webhook-Timestamp"), b})
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []receivedHook {
		mu.Lock()
		defer mu.Unlock()
		return append([]receivedHook(nil), got...)
	}
}

func TestWebhooks_DeliverSignedEvents(t *testing.T) {
	app, db := testutil.AppWithConfig(t, func(c *config.Config) { c.WebhookAllowPrivate = true })
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	srv, received := hookReceiver(t, http.StatusOK)

	var created struct {
		Data struct {
			Webhook models.WebhookSubscription `json:"webhook"`
			Secret  string                     `json:"secret"`
		} `json:"data"`
	}
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/webhooks", map[string]interface{}{
		"name": "Ops tracker", "url": srv.URL, "events": []string{"company.created", "deal.stage_changed"},
	}, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, &created).StatusCode)
	require.True(t, strings.HasPrefix(created.Data.Secret, "whsec_"))

	key := createAPIKey(t, app, admin.ID, admin.ID)
	require.Equal(t, fiber.StatusCreated, openStatus(t, app, http.MethodPost, "/api/v1/open/companies", map[string]interface{}{"name": "Hooked Co"}, key))
	// Not subscribed: contact.created is never queued.
	company := seedCompany(t, db)
	require.Equal(t, fiber.StatusCreated, openStatus(t, app, http.MethodPost, "/api/v1/open/contacts", map[string]interface{}{"company_id": company.ID, "name": "No Hook"}, key))

	deal := seedDeal(t, db, nil)
	stageReq := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/deals/"+itoa(deal.ID)+"/stage",
		map[string]interface{}{"stage": "Qualified"}, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusOK, doJSON(t, app, stageReq, nil).StatusCode)

	n, err := webhooks.DeliverDue(db, webhooks.Options{AllowPrivate: true}, 50)
	require.NoError(t, err)
	require.Equal(t, 2, n)

	hooks := received()
	require.Len(t, hooks, 2)
	events := map[string]receivedHook{}
	for _, h := range hooks {
		events[h.event] = h
		require.Equal(t, webhooks.Sign(created.Data.Secret, h.timestamp, h.body), h.signature)
	}
	var env struct {
		Event string `json:"event"`
		Data  struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(events["company.created"].body, &env))
	require.Equal(t, "Hooked Co", env.Data.Name)
	var stage struct {
		Data struct {
			FromStage string `json:"from_stage"`
			ToStage   string `json:"to_stage"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(events["deal.stage_changed"].body, &stage))
	require.Equal(t, "Lead", stage.Data.FromStage)
	require.Equal(t, "Qualified", stage.Data.ToStage)

	var delivered int64
	db.Model(&models.WebhookDelivery{}).Where("status = ?", models.WebhookDeliveryDelivered).Count(&delivered)
	require.EqualValues(t, 2, delivered)
}

func TestWebhooks_RetryAndPrivateAddressGuard(t *testing.T) {
	app, db := testutil.AppWithConfig(t, func(c *config.Config) { c.WebhookAllowPrivate = true })
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	srv, received := hookReceiver(t, http.StatusInternalServerError)

	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/webhooks", map[string]interface{}{
		"name": "Flaky", "url": srv.URL, "events": []string{"*"},
	}, admin.ID, models.RoleAdmin)
	var created struct {
		Data struct {
			Webhook models.WebhookSubscription `json:"webhook"`
		} `json:"data"`
	}
	require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, &created).StatusCode)
	id := itoa(created.Data.Webhook.ID)

	test := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/webhooks/"+id+"/test", nil, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusAccepted, doJSON(t, app, test, nil).StatusCode)

	// A 500 is retried later, not dropped.
	_, err := webhooks.DeliverDue(db, webhooks.Options{AllowPrivate: true}, 50)
	require.NoError(t, err)
	require.Len(t, received(), 1)
	var d models.WebhookDelivery
	require.NoError(t, db.First(&d).Error)
	require.Equal(t, models.WebhookDeliveryPending, d.Status)
	require.Equal(t, 1, d.Attempts)
	require.NotNil(t, d.LastStatusCode)
	require.Equal(t, 500, *d.LastStatusCode)
	require.True(t, d.NextAttemptAt.After(time.Now()))

	// Without AllowPrivate the loopback receiver is refused at connect time.
	require.NoError(t, db.Model(&d).Update("next_attempt_at", time.Now().Add(-time.Second)).Error)
	_, err = webhooks.DeliverDue(db, webhooks.Options{AllowPrivate: false}, 50)
	require.NoError(t, err)
	require.Len(t, received(), 1, "the private address must not be contacted")
	require.NoError(t, db.First(&d, d.ID).Error)
	require.Contains(t, d.LastError, "private or loopback")

	// Redeliver resets attempts.
	redo := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/webhooks/"+id+"/deliveries/"+itoa(d.ID)+"/redeliver", nil, admin.ID, models.RoleAdmin)
	require.Equal(t, fiber.StatusAccepted, doJSON(t, app, redo, nil).StatusCode)
	require.NoError(t, db.First(&d, d.ID).Error)
	require.Equal(t, 0, d.Attempts)
}

func TestWebhooks_AdminValidation(t *testing.T) {
	app, db := testutil.App(t) // WebhookAllowPrivate off: https only
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	post := func(userID uint, role models.Role, body map[string]interface{}) int {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/webhooks", body, userID, role), nil).StatusCode
	}
	ok := map[string]interface{}{"name": "x", "url": "https://hooks.example.com/crm", "events": []string{"deal.won"}}
	require.Equal(t, fiber.StatusForbidden, post(rep.ID, models.RoleSalesRep, ok))
	require.Equal(t, fiber.StatusCreated, post(admin.ID, models.RoleAdmin, ok))
	require.Equal(t, fiber.StatusUnprocessableEntity, post(admin.ID, models.RoleAdmin, map[string]interface{}{"name": "x", "url": "http://hooks.example.com", "events": []string{"deal.won"}}))
	require.Equal(t, fiber.StatusUnprocessableEntity, post(admin.ID, models.RoleAdmin, map[string]interface{}{"name": "x", "url": "https://hooks.example.com", "events": []string{"deal.exploded"}}))
	require.Equal(t, fiber.StatusUnprocessableEntity, post(admin.ID, models.RoleAdmin, map[string]interface{}{"name": "x", "url": "https://hooks.example.com", "events": []string{}}))
}

func TestWebhooks_PruneKeepsPendingAndRecent(t *testing.T) {
	_, db := testutil.App(t)
	sub := models.WebhookSubscription{Name: "x", URL: "https://hooks.example.com", Secret: "s", Events: []string{"*"}, IsActive: true}
	require.NoError(t, db.Create(&sub).Error)
	now := time.Now()
	mk := func(status models.WebhookDeliveryStatus, age time.Duration) uint {
		d := models.WebhookDelivery{SubscriptionID: sub.ID, EventID: "e", Event: "webhook.ping", Payload: []byte(`{}`), Status: status, NextAttemptAt: now}
		require.NoError(t, db.Create(&d).Error)
		require.NoError(t, db.Model(&d).UpdateColumn("updated_at", now.Add(-age)).Error)
		return d.ID
	}
	oldDelivered := mk(models.WebhookDeliveryDelivered, webhooks.Retention+time.Hour)
	oldFailed := mk(models.WebhookDeliveryFailed, webhooks.Retention+time.Hour)
	oldPending := mk(models.WebhookDeliveryPending, webhooks.Retention+time.Hour)
	recent := mk(models.WebhookDeliveryDelivered, time.Hour)

	n, err := webhooks.Prune(db, now)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	var left []uint
	require.NoError(t, db.Model(&models.WebhookDelivery{}).Order("id").Pluck("id", &left).Error)
	require.Equal(t, []uint{oldPending, recent}, left)
	require.NotContains(t, left, oldDelivered)
	require.NotContains(t, left, oldFailed)
}

func TestOpenAPI_ScopeErrorNamesEveryAcceptedScope(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)
	key := createScopedKey(t, app, admin.ID, admin.ID, "", models.ScopeCompaniesRead)

	var out struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/deals/"+itoa(deal.ID)+"/payment-installments", nil, key), &out)
	require.Equal(t, fiber.StatusForbidden, resp.StatusCode)
	require.Equal(t, "This API key lacks the payments:read or payment_schedules:read scope", out.Error.Message)
}
