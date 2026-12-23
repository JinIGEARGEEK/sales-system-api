package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	LocalUserID = "user_id"
	LocalRole   = "role"
)

// RequireAuth enforces the Bearer JWT convention in api-system-spec.md §1.2:
// exactly a 401 on missing/expired/invalid token, matching the frontend's
// axios interceptor redirect-to-/login behavior. A database that can't answer
// is a 503, never a 401: the token may be fine, and a 401 signs the user out.
//
// Beyond the signature/expiry check, it also rejects a structurally-valid
// token whose holder has since been deactivated or logged out: it compares
// the token's embedded TokenVersion against the DB's current value (bumped by
// Logout, deactivation, role change and password change/reset; see
// models.User.TokenVersion) and checks IsActive. The caller's role is also
// read from the DB rather than trusted from the token's claim.
// Without this, a JWT stays fully valid for its whole lifetime (default 24
// hours, JWT_EXPIRY_HOURS) no matter what happens to the account afterward.
func RequireAuth(cfg *config.Config, db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		header := c.Get("Authorization")
		if header == "" || !strings.HasPrefix(header, "Bearer ") {
			return utils.Unauthorized(c, "Missing or invalid Authorization header")
		}
		tokenString := strings.TrimPrefix(header, "Bearer ")

		claims, err := utils.ParseToken(cfg.JWTSecret, tokenString)
		if err != nil || claims == nil {
			return utils.Unauthorized(c, "Invalid or expired token")
		}

		state, cached := authCacheGet(claims.UserID)
		if !cached {
			var row struct {
				IsActive     bool
				TokenVersion int
				Role         models.Role
			}
			if err := db.Model(&models.User{}).
				Select("is_active, token_version, role").
				Where("id = ?", claims.UserID).
				Take(&row).Error; err != nil {
				if utils.LookupFailed(err) {
					return utils.Unavailable(c, err)
				}
				return utils.Unauthorized(c, "Invalid or expired token")
			}
			state = authState{isActive: row.IsActive, tokenVersion: row.TokenVersion, role: row.Role}
			authCacheSet(claims.UserID, state)
		}
		if !state.isActive || state.tokenVersion != claims.TokenVersion {
			return utils.Unauthorized(c, "Invalid or expired token")
		}

		c.Locals(LocalUserID, claims.UserID)
		// The DB's role, not claims.Role: the claim is only a snapshot from
		// login time. Role changes also bump token_version (UserHandler.Update),
		// so this is belt-and-braces; it keeps RequireRoles correct even if
		// some future write path changes role without bumping the version.
		c.Locals(LocalRole, state.role)
		return c.Next()
	}
}

// passwordChangeExemptPaths lists the only routes a MustChangePassword account
// may reach: enough to view its own profile, change its password, and log out.
var passwordChangeExemptPaths = map[string]bool{
	"/api/v1/auth/logout":          true,
	"/api/v1/auth/me":              true,
	"/api/v1/auth/change-password": true,
}

// RequirePasswordChanged blocks every route except passwordChangeExemptPaths
// for an account still on an Admin-assigned password, so "must change on first
// login" is an actual server-side gate rather than a frontend redirect the
// caller could just skip by hitting the API directly.
//
// A no-op when password sign-in is off (passwordLogin false): those users
// sign in with Google and have no password they could change.
func RequirePasswordChanged(db *gorm.DB, passwordLogin bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !passwordLogin {
			return c.Next()
		}
		if passwordChangeExemptPaths[c.Path()] {
			return c.Next()
		}

		userID := CurrentUserID(c)
		mustChange, cached := mustChangeCacheGet(userID)
		if !cached {
			if err := db.Model(&models.User{}).Where("id = ?", userID).Pluck("must_change_password", &mustChange).Error; err != nil {
				return utils.Unavailable(c, err)
			}
			mustChangeCacheSet(userID, mustChange)
		}
		if mustChange {
			return utils.ErrorResponse(c, fiber.StatusForbidden, "PASSWORD_CHANGE_REQUIRED", "You must change your password before continuing")
		}
		return c.Next()
	}
}

// RequireRoles enforces §1.7 role checks server-side. Returns 403 (not 401) per
// the spec's table: authenticated but not authorized for this resource/action.
func RequireRoles(roles ...models.Role) fiber.Handler {
	allowed := make(map[models.Role]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(c *fiber.Ctx) error {
		role, _ := c.Locals(LocalRole).(models.Role)
		if !allowed[role] {
			return utils.Forbidden(c, "You are not authorized to perform this action")
		}
		return c.Next()
	}
}

func CurrentUserID(c *fiber.Ctx) uint {
	id, _ := c.Locals(LocalUserID).(uint)
	return id
}

func CurrentRole(c *fiber.Ctx) models.Role {
	role, _ := c.Locals(LocalRole).(models.Role)
	return role
}

// IsManager reports whether the current caller can read/manage every rep's
// records: Admin and Sales Manager per §1.7.
func IsManager(c *fiber.Ctx) bool {
	role := CurrentRole(c)
	return role == models.RoleAdmin || role == models.RoleSalesManager
}
