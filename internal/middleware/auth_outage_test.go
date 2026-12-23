package middleware_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// breakReads makes every query on db fail as a lost connection would, until
// the returned func (also run at cleanup) puts it back.
func breakReads(t *testing.T, db *gorm.DB) func() {
	t.Helper()
	const name = "test:outage"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("dial tcp: connection refused"))
	}))
	broken := true
	restore := func() {
		if broken {
			broken = false
			require.NoError(t, db.Callback().Query().Remove(name))
		}
	}
	t.Cleanup(restore)
	return restore
}

func requireStatus(t *testing.T, app *fiber.App, req *http.Request, status int, code string) {
	t.Helper()
	resp, err := app.Test(req, -1)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Error struct{ Code, Message string }
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	require.Equal(t, status, resp.StatusCode, body.Error.Message)
	require.Equal(t, code, body.Error.Code)
	require.NotContains(t, body.Error.Message, "dial tcp")
}

// A 401 signs the user out in every tab, so an outage must not look like one.
func TestRequireAuth_DatabaseFailureIs503AndTheTokenStillWorksAfter(t *testing.T) {
	app, db := testutil.App(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	me := func() *http.Request {
		return testutil.AuthRequest(t, http.MethodGet, "/api/v1/auth/me", nil, user.ID, user.Role)
	}

	restore := breakReads(t, db)
	requireStatus(t, app, me(), http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	restore()
	requireStatus(t, app, me(), http.StatusOK, "")
}

func TestRequireAuth_UnknownUserIsStill401(t *testing.T) {
	app, _ := testutil.App(t)
	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/auth/me", nil, 999999, models.RoleSalesRep)
	requireStatus(t, app, req, http.StatusUnauthorized, "UNAUTHORIZED")
}

// The token check is cached by the first call, so the outage reaches the next
// lookup: the handler's own for /auth/me, the password gate's for /tags.
func TestAuthenticated_DatabaseFailureAfterTheTokenCheckIs503(t *testing.T) {
	app, db := testutil.App(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	get := func(path string) *http.Request {
		return testutil.AuthRequest(t, http.MethodGet, path, nil, user.ID, user.Role)
	}
	requireStatus(t, app, get("/api/v1/auth/me"), http.StatusOK, "")

	breakReads(t, db)
	requireStatus(t, app, get("/api/v1/auth/me"), http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	requireStatus(t, app, get("/api/v1/tags"), http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
}

func TestLogin_DatabaseFailureIs503NotWrongPassword(t *testing.T) {
	app, db := testutil.App(t)
	body := map[string]string{"email": "someone@igeargeek.com", "password": "Whatever123!"}
	login := func() *http.Request { return testutil.NewRequest(t, http.MethodPost, "/api/v1/auth/login", body, "") }

	restore := breakReads(t, db)
	requireStatus(t, app, login(), http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	restore()
	requireStatus(t, app, login(), http.StatusUnauthorized, "UNAUTHORIZED")
}

// 20 refused keys block the caller's IP for 10 minutes; an outage must not.
func TestRequireAPIKey_DatabaseFailureIs503AndNeverBlocksTheCaller(t *testing.T) {
	app, db := testutil.App(t)
	call := func() *http.Request {
		req := testutil.NewRequest(t, http.MethodGet, "/api/v1/open/companies", nil, "")
		req.Header.Set("X-API-Key", "some-key")
		return req
	}

	restore := breakReads(t, db)
	for range 25 {
		requireStatus(t, app, call(), http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
	}
	restore()
	requireStatus(t, app, call(), http.StatusUnauthorized, "UNAUTHORIZED")
}
