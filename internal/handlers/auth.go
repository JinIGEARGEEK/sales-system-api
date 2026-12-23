package handlers

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/googleauth"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

type AuthHandler struct {
	DB  *gorm.DB
	Cfg *config.Config
	// Google verifies "Sign in with Google" ID tokens; nil when
	// GOOGLE_CLIENT_ID isn't set (Google sign-in off).
	Google *googleauth.Verifier
	// ClientIP resolves the caller's address for the sign-in audit: the
	// login rate limiter's resolver (internal/clientip), so a client can't
	// write its own IP into the log. nil falls back to the socket peer.
	ClientIP func(*fiber.Ctx) string
}

func NewAuthHandler(db *gorm.DB, cfg *config.Config) *AuthHandler {
	h := &AuthHandler{DB: db, Cfg: cfg}
	if cfg.GoogleClientID != "" {
		h.Google = googleauth.New(cfg.GoogleClientID, cfg.GoogleHostedDomain, cfg.GoogleCertsURL)
	}
	return h
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// passwordLoginDisabled answers a password route while PASSWORD_LOGIN_ENABLED
// is off. 403 with its own code, not 404, so a login page from before the
// switch can tell the user to use Google instead of showing "not found".
func passwordLoginDisabled(c *fiber.Ctx) error {
	return utils.ErrorResponse(c, fiber.StatusForbidden, "PASSWORD_LOGIN_DISABLED",
		"Password sign-in is turned off. Sign in with Google.")
}

// Login: POST /auth/login, api-system-spec.md §1.2.
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	var req loginRequest
	if !h.Cfg.PasswordLoginEnabled {
		// Still recorded: password attempts against a Google-only
		// deployment are someone guessing, or someone with a stale page.
		_ = c.BodyParser(&req)
		h.auditSignIn(c, signInAttempt{method: signInMethodPassword, email: req.Email, reason: signInFailPasswordDisabled})
		return passwordLoginDisabled(c)
	}
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if err := utils.RequireFields(c,
		utils.Field{Name: "email", Value: req.Email},
		utils.Field{Name: "password", Value: req.Password},
	); err != nil {
		return err
	}

	var user models.User
	attempt := signInAttempt{method: signInMethodPassword, email: req.Email}
	if err := h.DB.Where("email = ?", req.Email).First(&user).Error; err != nil {
		if utils.LookupFailed(err) {
			return utils.Unavailable(c, err)
		}
		attempt.reason = signInFailUnknownEmail
		h.auditSignIn(c, attempt)
		return utils.Unauthorized(c, "Invalid email or password")
	}
	attempt.user = &user
	// Password before IsActive: checking IsActive first told anyone who
	// knew just an email whether that account exists and is deactivated.
	if !utils.CheckPassword(user.PasswordHash, req.Password) {
		attempt.reason = signInFailWrongPassword
		h.auditSignIn(c, attempt)
		return utils.Unauthorized(c, "Invalid email or password")
	}
	if !user.IsActive {
		attempt.reason = signInFailInactive
		h.auditSignIn(c, attempt)
		return utils.Unauthorized(c, "Account is inactive")
	}

	return h.startSession(c, attempt)
}

// startSession issues an access token for a user who just proved who they
// are (password or Google) and records the login: the response both
// sign-in routes share: { access_token, user }.
func (h *AuthHandler) startSession(c *fiber.Ctx, attempt signInAttempt) error {
	user := attempt.user
	token, err := utils.GenerateToken(h.Cfg.JWTSecret, h.Cfg.JWTExpiryHr, user.ID, user.Role, user.TokenVersion)
	if err != nil {
		return utils.Internal(c, "Failed to generate token")
	}

	now := time.Now()
	if err := h.DB.Model(user).Update("latest_login", &now).Error; err != nil {
		// Best-effort: don't fail the login over a bookkeeping write.
		log.Printf("login: failed to record latest_login for user %d: %v", user.ID, err)
	} else {
		user.LatestLogin = &now
	}
	h.auditSignIn(c, attempt)

	return utils.OK(c, fiber.Map{
		"access_token": token,
		"user":         h.present(user),
	})
}

// present is the user as the sign-in, /me and change-password responses show
// it. With password sign-in off, must_change_password is reported false: the
// gate it drives is off too, and the user has no password to change.
func (h *AuthHandler) present(user *models.User) *models.User {
	if !h.Cfg.PasswordLoginEnabled {
		user.MustChangePassword = false
	}
	return user
}

// GoogleConfig: GET /auth/google/config (no auth). What the login page
// needs to render: whether "Sign in with Google" is on, the OAuth client ID,
// the Workspace domain (a hint for Google's account chooser), and whether to
// show the email + password form (password_login_enabled). Served from here
// so the client ID is configured once, on the API.
func (h *AuthHandler) GoogleConfig(c *fiber.Ctx) error {
	pw := h.Cfg.PasswordLoginEnabled
	if h.Google == nil {
		return utils.OK(c, fiber.Map{"enabled": false, "client_id": "", "hosted_domain": "", "password_login_enabled": pw})
	}
	return utils.OK(c, fiber.Map{"enabled": true, "client_id": h.Google.ClientID, "hosted_domain": h.Google.HostedDomain, "password_login_enabled": pw})
}

type googleLoginRequest struct {
	// Credential is the ID token Google Identity Services gave the browser.
	Credential string `json:"credential"`
}

// GoogleLogin: POST /auth/google. Signs in an existing, active user whose
// email matches a verified Google account in the allowed Workspace domain.
// Never creates a user: accounts and roles stay Admin-managed (Admin → Users).
// Same response as /auth/login.
func (h *AuthHandler) GoogleLogin(c *fiber.Ctx) error {
	if h.Google == nil {
		return utils.ErrorResponse(c, fiber.StatusServiceUnavailable, "GOOGLE_SIGNIN_DISABLED", "Sign in with Google isn't set up")
	}
	var req googleLoginRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if err := utils.RequireFields(c, utils.Field{Name: "credential", Value: req.Credential}); err != nil {
		return err
	}

	identity, err := h.Google.Verify(c.UserContext(), req.Credential)
	attempt := signInAttempt{method: signInMethodGoogle}
	if identity != nil {
		attempt.email = identity.Email
	}
	switch {
	case errors.Is(err, googleauth.ErrDomainNotAllowed):
		attempt.reason = signInFailDomain
		h.auditSignIn(c, attempt)
		return utils.ErrorResponse(c, fiber.StatusForbidden, "GOOGLE_DOMAIN_NOT_ALLOWED",
			fmt.Sprintf("Only %s Google accounts can sign in", h.Google.HostedDomain))
	case errors.Is(err, googleauth.ErrEmailNotVerified):
		attempt.reason = signInFailEmailNotVerified
		h.auditSignIn(c, attempt)
		return utils.ErrorResponse(c, fiber.StatusForbidden, "GOOGLE_EMAIL_NOT_VERIFIED", "This Google account's email isn't verified")
	case err != nil:
		log.Printf("google login: %v", err)
		attempt.reason = signInFailInvalidToken
		h.auditSignIn(c, attempt)
		return utils.Unauthorized(c, "Google sign-in failed. Try again.")
	}

	var user models.User
	if err := h.DB.Where("LOWER(email) = ?", identity.Email).First(&user).Error; err != nil {
		if utils.LookupFailed(err) {
			return utils.Unavailable(c, err)
		}
		attempt.reason = signInFailNotRegistered
		h.auditSignIn(c, attempt)
		return utils.ErrorResponse(c, fiber.StatusForbidden, "GOOGLE_ACCOUNT_NOT_REGISTERED",
			fmt.Sprintf("No account uses %s. Ask an Admin to add you.", identity.Email))
	}
	attempt.user = &user
	if !user.IsActive {
		attempt.reason = signInFailInactive
		h.auditSignIn(c, attempt)
		return utils.Unauthorized(c, "Account is inactive")
	}
	return h.startSession(c, attempt)
}

// bumpTokenVersion revokes every token already issued to user (see
// models.User.TokenVersion) with one atomic increment, reading the new
// version back into user.TokenVersion. tx is the write that made those
// tokens stale; callers InvalidateAuthCache once it commits.
func bumpTokenVersion(tx *gorm.DB, user *models.User) error {
	return tx.Model(user).Where("id = ?", user.ID).
		Clauses(clause.Returning{Columns: []clause.Column{{Name: "token_version"}}}).
		UpdateColumn("token_version", gorm.Expr("token_version + 1")).Error
}

// Logout: POST /auth/logout. Bumps the caller's token_version so every
// still-valid token issued to them (a leaked one, another device) fails
// RequireAuth from now on: revocation without a token blocklist. The
// frontend also clears its stored token per §1.2.
func (h *AuthHandler) Logout(c *fiber.Ctx) error {
	var user models.User
	user.ID = middleware.CurrentUserID(c)
	if err := bumpTokenVersion(h.DB, &user); err != nil {
		return utils.Internal(c, "Failed to log out")
	}
	middleware.InvalidateAuthCache(user.ID)
	return c.SendStatus(fiber.StatusNoContent)
}

// Me: GET /auth/me.
func (h *AuthHandler) Me(c *fiber.Ctx) error {
	var user models.User
	if err := h.DB.First(&user, middleware.CurrentUserID(c)).Error; err != nil {
		if utils.LookupFailed(err) {
			return utils.Unavailable(c, err)
		}
		return utils.NotFound(c, "User not found")
	}
	return utils.OK(c, h.present(&user))
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
	ConfirmPassword string `json:"confirm_password"`
}

// ChangePassword: POST /auth/change-password. Any authenticated user calls this
// to set their own password, clearing MustChangePassword: the one route
// middleware.RequirePasswordChanged always lets through so a forced-change
// account isn't locked out of the only way to satisfy the requirement.
// Revokes every token issued before the change, including the caller's own,
// and returns a replacement as data.access_token next to the user fields.
func (h *AuthHandler) ChangePassword(c *fiber.Ctx) error {
	if !h.Cfg.PasswordLoginEnabled {
		return passwordLoginDisabled(c)
	}
	var req changePasswordRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if err := utils.RequireFields(c,
		utils.Field{Name: "current_password", Value: req.CurrentPassword},
		utils.Field{Name: "new_password", Value: req.NewPassword},
		utils.Field{Name: "confirm_password", Value: req.ConfirmPassword},
	); err != nil {
		return err
	}
	if req.NewPassword != req.ConfirmPassword {
		return utils.ValidationError(c, "new_password and confirm_password must match", map[string][]string{
			"confirm_password": {"must match new_password"},
		})
	}
	if len(req.NewPassword) < utils.MinPasswordLength {
		msg := fmt.Sprintf("new_password must be at least %d characters", utils.MinPasswordLength)
		return utils.ValidationError(c, msg, map[string][]string{"new_password": {msg}})
	}

	var user models.User
	if err := h.DB.First(&user, middleware.CurrentUserID(c)).Error; err != nil {
		if utils.LookupFailed(err) {
			return utils.Unavailable(c, err)
		}
		return utils.NotFound(c, "User not found")
	}
	if !utils.CheckPassword(user.PasswordHash, req.CurrentPassword) {
		return utils.Unauthorized(c, "Current password is incorrect")
	}
	if req.NewPassword == req.CurrentPassword {
		return utils.ValidationError(c, "new_password must be different from current password", map[string][]string{
			"new_password": {"must be different from current password"},
		})
	}

	hash, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		return utils.Internal(c, "Failed to hash password")
	}
	user.PasswordHash = hash
	user.MustChangePassword = false
	// Bumping token_version signs out every other session still holding a
	// token issued under the old password (a leaked token, another device);
	// the caller keeps working via the fresh token in the response.
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&user).Error; err != nil {
			return err
		}
		return bumpTokenVersion(tx, &user)
	}); err != nil {
		return utils.Internal(c, "Failed to update password")
	}
	middleware.InvalidateMustChangePassword(user.ID)
	middleware.InvalidateAuthCache(user.ID)

	token, err := utils.GenerateToken(h.Cfg.JWTSecret, h.Cfg.JWTExpiryHr, user.ID, user.Role, user.TokenVersion)
	if err != nil {
		return utils.Internal(c, "Failed to generate token")
	}
	return utils.OK(c, changePasswordResponse{User: user, AccessToken: token})
}

// changePasswordResponse keeps the user fields at the top level of `data`
// (what the frontend already reads as the updated User) and adds the
// replacement token alongside them: the caller's current token stops
// working once the password changes.
type changePasswordResponse struct {
	models.User
	AccessToken string `json:"access_token"`
}
