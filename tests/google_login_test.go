package apitests

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

const testGoogleClientID = "test-client.apps.googleusercontent.com"

// fakeGoogle stands in for Google: it publishes a signing key as a JWKS (the
// API fetches it like Google's real certs URL) and signs ID tokens with it,
// so the real verification path runs end to end.
type fakeGoogle struct {
	key *rsa.PrivateKey
	srv *httptest.Server
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	g := &fakeGoogle{key: key}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(g.srv.Close)
	return g
}

// token signs an ID token for email; edit tweaks the claims first.
func (g *fakeGoogle) token(t *testing.T, email string, edit func(jwt.MapClaims)) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": testGoogleClientID, "sub": "1234567890",
		"email": email, "email_verified": true, "hd": "igeargeek.com", "name": "Test User",
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
	if edit != nil {
		edit(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(g.key)
	require.NoError(t, err)
	return signed
}

func (g *fakeGoogle) app(t *testing.T) (*fiber.App, *gorm.DB) {
	return testutil.AppWithConfig(t, func(cfg *config.Config) {
		cfg.GoogleClientID = testGoogleClientID
		cfg.GoogleHostedDomain = "igeargeek.com"
		cfg.GoogleCertsURL = g.srv.URL
	})
}

type googleLoginResponse struct {
	Data struct {
		AccessToken string      `json:"access_token"`
		User        models.User `json:"user"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func postGoogle(t *testing.T, app *fiber.App, credential string) (*http.Response, googleLoginResponse) {
	t.Helper()
	var body googleLoginResponse
	req := testutil.NewRequest(t, http.MethodPost, "/api/v1/auth/google", map[string]string{"credential": credential}, "")
	resp := doJSON(t, app, req, &body)
	return resp, body
}

func TestGoogleLogin_SignsInTheMatchingUser(t *testing.T) {
	g := newFakeGoogle(t)
	app, db := g.app(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)

	// Google may report the address in a different case than it was typed in Admin → Users.
	resp, body := postGoogle(t, app, g.token(t, strings.ToUpper(user.Email), nil))
	require.Equal(t, http.StatusOK, resp.StatusCode, body.Error.Message)
	assert.Equal(t, user.ID, body.Data.User.ID)
	assert.Equal(t, models.RoleSalesRep, body.Data.User.Role)
	assert.NotNil(t, body.Data.User.LatestLogin)

	// The token works like a password login's.
	me := doJSON(t, app, testutil.NewRequest(t, http.MethodGet, "/api/v1/auth/me", nil, body.Data.AccessToken), nil)
	assert.Equal(t, http.StatusOK, me.StatusCode)
}

func TestGoogleLogin_Refusals(t *testing.T) {
	g := newFakeGoogle(t)
	app, db := g.app(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)
	inactive := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(inactive).Update("is_active", false).Error)

	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	forged := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": testGoogleClientID, "email": user.Email,
		"email_verified": true, "hd": "igeargeek.com", "exp": time.Now().Add(time.Hour).Unix(),
	})
	forged.Header["kid"] = "k1"
	forgedToken, err := forged.SignedString(otherKey)
	require.NoError(t, err)

	cases := []struct {
		name       string
		credential string
		status     int
		code       string
	}{
		{"no account with that email", g.token(t, "stranger@igeargeek.com", nil), http.StatusForbidden, "GOOGLE_ACCOUNT_NOT_REGISTERED"},
		{"outside the Workspace domain", g.token(t, user.Email, func(c jwt.MapClaims) { delete(c, "hd") }), http.StatusForbidden, "GOOGLE_DOMAIN_NOT_ALLOWED"},
		{"another Workspace", g.token(t, user.Email, func(c jwt.MapClaims) { c["hd"] = "example.com" }), http.StatusForbidden, "GOOGLE_DOMAIN_NOT_ALLOWED"},
		{"email not verified", g.token(t, user.Email, func(c jwt.MapClaims) { c["email_verified"] = false }), http.StatusForbidden, "GOOGLE_EMAIL_NOT_VERIFIED"},
		{"deactivated user", g.token(t, inactive.Email, nil), http.StatusUnauthorized, ""},
		{"issued to another app", g.token(t, user.Email, func(c jwt.MapClaims) { c["aud"] = "someone-else" }), http.StatusUnauthorized, ""},
		{"not from Google", g.token(t, user.Email, func(c jwt.MapClaims) { c["iss"] = "https://evil.example" }), http.StatusUnauthorized, ""},
		{"expired", g.token(t, user.Email, func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }), http.StatusUnauthorized, ""},
		{"signed with another key", forgedToken, http.StatusUnauthorized, ""},
		{"garbage", "not-a-jwt", http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := postGoogle(t, app, tc.credential)
			assert.Equal(t, tc.status, resp.StatusCode)
			if tc.code != "" {
				assert.Equal(t, tc.code, body.Error.Code)
			}
			assert.Empty(t, body.Data.AccessToken)
		})
	}
}

func TestGoogleConfig(t *testing.T) {
	g := newFakeGoogle(t)
	app, _ := g.app(t)
	var body struct {
		Data struct {
			Enabled      bool   `json:"enabled"`
			ClientID     string `json:"client_id"`
			HostedDomain string `json:"hosted_domain"`
		} `json:"data"`
	}
	resp := doJSON(t, app, testutil.NewRequest(t, http.MethodGet, "/api/v1/auth/google/config", nil, ""), &body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, body.Data.Enabled)
	assert.Equal(t, testGoogleClientID, body.Data.ClientID)
	assert.Equal(t, "igeargeek.com", body.Data.HostedDomain)
}

func TestGoogleLogin_OffWithoutClientID(t *testing.T) {
	app, _ := testutil.AppWithConfig(t, func(cfg *config.Config) { cfg.GoogleClientID = "" })
	var cfgBody struct {
		Data struct {
			Enabled bool `json:"enabled"`
		} `json:"data"`
	}
	resp := doJSON(t, app, testutil.NewRequest(t, http.MethodGet, "/api/v1/auth/google/config", nil, ""), &cfgBody)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.False(t, cfgBody.Data.Enabled)

	resp, body := postGoogle(t, app, "anything")
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "GOOGLE_SIGNIN_DISABLED", body.Error.Code)
}

// An outage must not tell a real user that no account uses their email.
func TestGoogleLogin_DatabaseFailureIs503NotUnregistered(t *testing.T) {
	g := newFakeGoogle(t)
	app, db := g.app(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)

	const name = "test:outage"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("connection refused"))
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(name)) })

	req := testutil.NewRequest(t, http.MethodPost, "/api/v1/auth/google", map[string]string{"credential": g.token(t, user.Email, nil)}, "")
	resp, err := app.Test(req, -1)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}
