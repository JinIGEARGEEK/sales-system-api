package apitests

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// uniqueUserAgent tags a test's requests so its audit entries can be told
// apart from other tests' in the shared database.
func uniqueUserAgent(t *testing.T) string {
	return fmt.Sprintf("audit-test/%s/%d", t.Name(), time.Now().UnixNano())
}

func signIn(t *testing.T, app *fiber.App, path, userAgent string, body map[string]string) int {
	t.Helper()
	req := testutil.NewRequest(t, http.MethodPost, path, body, "")
	req.Header.Set(fiber.HeaderUserAgent, userAgent)
	return doJSON(t, app, req, nil).StatusCode
}

// signInEntries are the sign-in audit entries for userAgent's requests, oldest first.
func signInEntries(t *testing.T, db *gorm.DB, userAgent string) []models.AuditLogEntry {
	t.Helper()
	var entries []models.AuditLogEntry
	require.NoError(t, db.Where("entity_type = 'user' AND action IN ('signed_in', 'sign_in_failed') AND after->>'user_agent' = ?", userAgent).
		Order("id").Find(&entries).Error)
	return entries
}

func TestSignInAudit_Password(t *testing.T) {
	app, db := testutil.App(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).Update("is_active", false).Error)
	ua := uniqueUserAgent(t)

	login := func(email, password string) int {
		return signIn(t, app, "/api/v1/auth/login", ua, map[string]string{"email": email, "password": password})
	}
	require.Equal(t, http.StatusOK, login(user.Email, testutil.TestPassword))
	require.Equal(t, http.StatusUnauthorized, login(user.Email, "wrong-password"))
	require.Equal(t, http.StatusUnauthorized, login("nobody@igeargeek.com", "whatever-1"))
	require.Equal(t, http.StatusUnauthorized, login(inactive.Email, testutil.TestPassword))

	entries := signInEntries(t, db, ua)
	require.Len(t, entries, 4)

	ok := entries[0]
	assert.Equal(t, "signed_in", ok.Action)
	assert.Equal(t, user.ID, ok.EntityID)
	assert.Equal(t, user.ID, ok.ActorID)
	assert.Equal(t, "password", ok.After["method"])
	assert.Equal(t, user.Email, ok.After["email"])
	assert.NotEmpty(t, ok.After["ip"])
	assert.NotContains(t, ok.After, "reason")

	for i, want := range []struct {
		entityID uint
		email    string
		reason   string
	}{
		{user.ID, user.Email, "wrong_password"},
		{0, "nobody@igeargeek.com", "unknown_email"},
		{inactive.ID, inactive.Email, "inactive"},
	} {
		e := entries[i+1]
		assert.Equal(t, "sign_in_failed", e.Action, want.reason)
		assert.Equal(t, want.entityID, e.EntityID, want.reason)
		assert.Zero(t, e.ActorID, "nobody is signed in on a failure")
		assert.Equal(t, want.email, e.After["email"], want.reason)
		assert.Equal(t, want.reason, e.After["reason"])
	}
	for _, e := range entries {
		assert.NotContains(t, fmt.Sprint(e.After), testutil.TestPassword, "a password never reaches the log")
		assert.NotContains(t, fmt.Sprint(e.After), "wrong-password")
	}
}

func TestSignInAudit_Google(t *testing.T) {
	g := newFakeGoogle(t)
	app, db := g.app(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	ua := uniqueUserAgent(t)

	google := func(credential string) int {
		return signIn(t, app, "/api/v1/auth/google", ua, map[string]string{"credential": credential})
	}
	require.Equal(t, http.StatusOK, google(g.token(t, user.Email, nil)))
	require.Equal(t, http.StatusForbidden, google(g.token(t, "someone@gmail.com", func(c jwt.MapClaims) { delete(c, "hd") })))
	require.Equal(t, http.StatusForbidden, google(g.token(t, "stranger@igeargeek.com", nil)))
	require.Equal(t, http.StatusUnauthorized, google("not-a-jwt"))

	entries := signInEntries(t, db, ua)
	require.Len(t, entries, 4)

	assert.Equal(t, "signed_in", entries[0].Action)
	assert.Equal(t, user.ID, entries[0].EntityID)
	assert.Equal(t, "google", entries[0].After["method"])

	// The email of a genuine but refused Google account is recorded.
	assert.Equal(t, "domain_not_allowed", entries[1].After["reason"])
	assert.Equal(t, "someone@gmail.com", entries[1].After["email"])
	assert.Equal(t, "not_registered", entries[2].After["reason"])
	assert.Equal(t, "stranger@igeargeek.com", entries[2].After["email"])
	// A token that isn't Google's says nothing trustworthy about who sent it.
	assert.Equal(t, "invalid_google_token", entries[3].After["reason"])
	assert.NotContains(t, entries[3].After, "email")
	for _, e := range entries[1:] {
		assert.Equal(t, "sign_in_failed", e.Action)
		assert.Zero(t, e.ActorID)
	}
}

func TestSignInAudit_PasswordAttemptWhileDisabled(t *testing.T) {
	app, db := googleOnlyApp(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	ua := uniqueUserAgent(t)

	status := signIn(t, app, "/api/v1/auth/login", ua, map[string]string{"email": user.Email, "password": testutil.TestPassword})
	require.Equal(t, http.StatusForbidden, status)

	entries := signInEntries(t, db, ua)
	require.Len(t, entries, 1)
	assert.Equal(t, "sign_in_failed", entries[0].Action)
	assert.Equal(t, "password_login_disabled", entries[0].After["reason"])
	assert.Equal(t, user.Email, entries[0].After["email"])
}
