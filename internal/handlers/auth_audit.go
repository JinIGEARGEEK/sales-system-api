package handlers

import (
	"log"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Sign-in audit entries: entity_type "user", entity_id the account signed
// in to (0 when the attempt matched no account), and the details in
// `after` — so "was this account used from somewhere odd?" and "is someone
// guessing passwords?" can be answered from Admin → Audit log.
const (
	actionSignedIn     = "signed_in"
	actionSignInFailed = "sign_in_failed"

	signInMethodPassword = "password"
	signInMethodGoogle   = "google"
)

// Why a sign-in failed, as recorded in the entry's after.reason.
const (
	signInFailUnknownEmail     = "unknown_email"
	signInFailWrongPassword    = "wrong_password"
	signInFailInactive         = "inactive"
	signInFailPasswordDisabled = "password_login_disabled"
	signInFailInvalidToken     = "invalid_google_token"
	signInFailDomain           = "domain_not_allowed"
	signInFailEmailNotVerified = "email_not_verified"
	signInFailNotRegistered    = "not_registered"
)

// Caps for caller-supplied text, so a junk request can't bloat the log.
const (
	auditMaxEmail     = 254
	auditMaxUserAgent = 255
)

type signInAttempt struct {
	method string
	email  string // as typed or as Google reported it; "" when unknown
	user   *models.User
	reason string // "" on success
}

// auditSignIn records one sign-in attempt. Best-effort: a failed audit
// write is logged, never turned into a failed (or successful) sign-in.
func (h *AuthHandler) auditSignIn(c *fiber.Ctx, a signInAttempt) {
	details := models.JSONMap{
		"method":     a.method,
		"ip":         h.clientIP(c),
		"user_agent": truncate(c.Get(fiber.HeaderUserAgent), auditMaxUserAgent),
	}
	if a.email != "" {
		details["email"] = truncate(a.email, auditMaxEmail)
	}
	var userID uint
	if a.user != nil {
		userID = a.user.ID
	}
	action, actorID := actionSignedIn, userID
	if a.reason != "" {
		// Nobody is signed in yet, so a failure has no actor.
		action, actorID = actionSignInFailed, 0
		details["reason"] = a.reason
	}
	if err := utils.WriteAuditLog(h.DB, "user", userID, action, nil, details, actorID); err != nil {
		log.Printf("sign-in audit: failed to record %s for %q: %v", action, a.email, err)
	}
}

func (h *AuthHandler) clientIP(c *fiber.Ctx) string {
	if h.ClientIP != nil {
		return h.ClientIP(c)
	}
	return c.IP()
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
