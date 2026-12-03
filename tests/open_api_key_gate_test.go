package apitests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/docs"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

var routeParam = regexp.MustCompile(`:[A-Za-z0-9_]+\??`)

// TestOpenAPI_EveryRouteRequiresValidKey walks every route the app actually
// registers under /api/v1/open — not a hand-kept list — and asserts each one
// rejects a request with no key, a bogus key, or a staff Bearer JWT instead
// of a key, with 401 before any handler runs. A new /open route that is
// registered outside the RequireAPIKey group (or ahead of it) fails here.
func TestOpenAPI_EveryRouteRequiresValidKey(t *testing.T) {
	// Sends a bad key to every route from one IP: lift the failed-key guard
	// (tested on its own in TestOpenAPI_FailedKeyGuard).
	app, db := testutil.AppWithConfig(t, func(cfg *config.Config) { cfg.OpenAPIKeyFailureLimit = 0 })
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	staffToken := testutil.Token(t, admin.ID, models.RoleAdmin)

	seen := 0
	for _, r := range app.GetRoutes(true) {
		if !strings.HasPrefix(r.Path, "/api/v1/open") {
			continue
		}
		seen++
		target := routeParam.ReplaceAllString(r.Path, "1")

		cases := map[string]func(*http.Request){
			"no key":         func(*http.Request) {},
			"bogus key":      func(req *http.Request) { req.Header.Set("X-API-Key", "sk_live_doesnotexist") },
			"empty key":      func(req *http.Request) { req.Header.Set("X-API-Key", "") },
			"staff JWT only": func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+staffToken) },
		}
		for name, mutate := range cases {
			req := testutil.NewRequest(t, r.Method, target, map[string]interface{}{}, "")
			mutate(req)
			resp, err := app.Test(req, -1)
			require.NoError(t, err)
			resp.Body.Close()
			require.Equalf(t, fiber.StatusUnauthorized, resp.StatusCode,
				"%s %s with %s must be rejected by the API-key gate", r.Method, r.Path, name)
		}
	}
	require.NotZero(t, seen, "expected /api/v1/open routes to be registered")

	var logged int64
	require.NoError(t, db.Table("open_api_request_logs").Count(&logged).Error)
	require.Zero(t, logged, "rejected requests must not reach the write log")
}

// TestOpenAPI_EveryRouteIsDocumented fails when an /open route is registered
// without a matching operation in docs/swagger.json (add annotations, then
// regenerate — see docs/embed.go).
func TestOpenAPI_EveryRouteIsDocumented(t *testing.T) {
	app, _ := testutil.App(t)
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(docs.JSON, &spec))

	for _, r := range app.GetRoutes(true) {
		if !strings.HasPrefix(r.Path, "/api/v1/open") || r.Method == fiber.MethodHead {
			continue
		}
		path := routeParamName.ReplaceAllString(strings.TrimPrefix(r.Path, "/api/v1"), "{$1}")
		if len(path) > 1 {
			path = strings.TrimSuffix(path, "/") // group roots register as "/open/companies/"
		}
		_, ok := spec.Paths[path][strings.ToLower(r.Method)]
		require.Truef(t, ok, "%s %s is not in docs/swagger.json", r.Method, path)
	}
}

var routeParamName = regexp.MustCompile(`:([A-Za-z0-9_]+)`)

// TestOpenAPI_FailedKeyGuard: after OPEN_API_KEY_FAILURE_LIMIT refused keys
// from one IP, /open answers 429 (Retry-After) without looking keys up —
// even a valid key from that IP waits out the window. Missing headers and a
// valid key's own errors don't count.
func TestOpenAPI_FailedKeyGuard(t *testing.T) {
	app, db := testutil.AppWithConfig(t, func(cfg *config.Config) { cfg.OpenAPIKeyFailureLimit = 3 })
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	good := createAPIKey(t, app, admin.ID, admin.ID)
	status := func(key string, path string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		resp, err := app.Test(req, -1)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Retry-After")
	}

	for i := 0; i < 5; i++ {
		code, _ := status("", "/api/v1/open/me")
		require.Equal(t, http.StatusUnauthorized, code, "a missing header doesn't count")
	}
	for i := 0; i < 5; i++ {
		code, _ := status(good, "/api/v1/open/companies/999999")
		require.Equal(t, http.StatusNotFound, code, "a valid key's 404s don't count")
	}
	for i := 0; i < 3; i++ {
		code, _ := status("sk_live_wrong", "/api/v1/open/me")
		require.Equal(t, http.StatusUnauthorized, code, "refused key %d", i+1)
	}
	code, retry := status("sk_live_wrong", "/api/v1/open/me")
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.NotEmpty(t, retry)
	code, _ = status(good, "/api/v1/open/me")
	assert.Equal(t, http.StatusTooManyRequests, code, "the IP is held off for the window, whatever key")
}
