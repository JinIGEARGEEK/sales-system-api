package apitests

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// googleOnlyApp is the production setup: PASSWORD_LOGIN_ENABLED off.
func googleOnlyApp(t *testing.T) (*fiber.App, *gorm.DB) {
	return testutil.AppWithConfig(t, func(cfg *config.Config) { cfg.PasswordLoginEnabled = false })
}

type errorBody struct {
	Error struct {
		Code   string              `json:"code"`
		Fields map[string][]string `json:"fields"`
	} `json:"error"`
}

func TestPasswordLoginDisabled_PasswordRoutesRefused(t *testing.T) {
	app, db := googleOnlyApp(t)
	user := testutil.CreateUser(t, db, models.RoleSalesRep)

	// Even the right password doesn't get a token.
	var login errorBody
	resp := doJSON(t, app, testutil.NewRequest(t, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"email": user.Email, "password": testutil.TestPassword}, ""), &login)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, "PASSWORD_LOGIN_DISABLED", login.Error.Code)

	var change errorBody
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/auth/change-password", map[string]string{
		"current_password": testutil.TestPassword, "new_password": "another-pass-1", "confirm_password": "another-pass-1",
	}, user.ID, user.Role), &change)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, "PASSWORD_LOGIN_DISABLED", change.Error.Code)
}

func TestPasswordLoginDisabled_ReportedToLoginPage(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		// A subtest each: AppWithConfig holds the test DB lock until its
		// test ends, so a second call in the same test would wait forever.
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			app, _ := testutil.AppWithConfig(t, func(cfg *config.Config) { cfg.PasswordLoginEnabled = enabled })
			var body struct {
				Data struct {
					PasswordLoginEnabled bool `json:"password_login_enabled"`
				} `json:"data"`
			}
			resp := doJSON(t, app, testutil.NewRequest(t, http.MethodGet, "/api/v1/auth/google/config", nil, ""), &body)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, enabled, body.Data.PasswordLoginEnabled)
		})
	}
}

// An account an Admin created back when it had a temporary password isn't
// stuck behind a password change it can no longer make.
func TestPasswordLoginDisabled_NoMustChangeGate(t *testing.T) {
	app, db := googleOnlyApp(t)
	forced := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(forced).Update("must_change_password", true).Error)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies", nil, forced.ID, forced.Role), nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var me struct {
		Data models.User `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/auth/me", nil, forced.ID, forced.Role), &me)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.False(t, me.Data.MustChangePassword, "the frontend mustn't send them to a change-password page")
}

func TestPasswordLoginDisabled_AdminCreatesPasswordlessUsers(t *testing.T) {
	app, db := googleOnlyApp(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	var created struct {
		Data models.User `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/users", map[string]string{
		"first_name": "New", "email": "new.hire@igeargeek.com", "role": string(models.RoleSalesRep),
	}, admin.ID, admin.Role), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.False(t, created.Data.MustChangePassword)

	var stored models.User
	require.NoError(t, db.First(&stored, created.Data.ID).Error)
	assert.Empty(t, stored.PasswordHash, "no password exists to leak or guess")

	// Sending one is an error, not silently dropped.
	var withPassword errorBody
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/users", map[string]string{
		"first_name": "Other", "email": "other.hire@igeargeek.com", "role": string(models.RoleSalesRep), "password": "temp-pass-123",
	}, admin.ID, admin.Role), &withPassword)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, withPassword.Error.Fields, "password")

	var update errorBody
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, "/api/v1/users/"+itoa(stored.ID), map[string]string{
		"first_name": "New", "email": stored.Email, "role": string(models.RoleSalesRep), "password": "temp-pass-123",
	}, admin.ID, admin.Role), &update)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Contains(t, update.Error.Fields, "password")
}
