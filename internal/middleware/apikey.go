package middleware

import (
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// apiKeyCacheTTL mirrors authCacheTTL's tradeoff (authcache.go): a revoked
// key or deactivated owner keeps working for up to this long on instances
// that already cached it, in exchange for not hitting Postgres on every
// external call. This cache is per-process (sync.Map below), and revoke
// (InvalidateAPIKeyCache) only clears the calling process's own copy, in a
// horizontally-scaled deployment (more than one API instance behind a load
// balancer), a revoked key can keep authenticating successfully against any
// *other* instance for up to this long, not just the one that served the
// revoke request. A single-instance deployment (this app's only deployment
// target today) never sees this gap at
// all: flagged here for whoever scales this out later, not as a live bug.
const apiKeyCacheTTL = 30 * time.Second

// apiKeyState is the per-key data RequireAPIKey needs, keyed by KeyHash so a
// cache hit never needs the DB at all.
type apiKeyState struct {
	keyID       uint
	ownerUserID uint
	ownerRole   models.Role
	valid       bool // key active AND owner active
	scopes      map[string]bool
	expiresAt   time.Time
}

var apiKeyCache sync.Map // map[string]apiKeyState, keyed by KeyHash

func apiKeyCacheGet(hash string) (apiKeyState, bool) {
	v, ok := apiKeyCache.Load(hash)
	if !ok {
		return apiKeyState{}, false
	}
	entry := v.(apiKeyState)
	if time.Now().After(entry.expiresAt) {
		return apiKeyState{}, false
	}
	return entry, true
}

func apiKeyCacheSet(hash string, state apiKeyState) {
	state.expiresAt = time.Now().Add(apiKeyCacheTTL)
	apiKeyCache.Store(hash, state)
}

// InvalidateAPIKeyCache drops any cached state for a key: call wherever a
// key is revoked/deleted so the next call re-reads the DB instead of a stale
// "still valid" cached entry (same reasoning as InvalidateAuthCache).
func InvalidateAPIKeyCache(hash string) {
	apiKeyCache.Delete(hash)
}

// resetAPIKeyCacheForTests mirrors resetAuthCacheForTests; see ResetForTests
// (pwcache.go) for why the integration suite needs this between tests.
func resetAPIKeyCacheForTests() {
	apiKeyCache.Range(func(key, _ interface{}) bool {
		apiKeyCache.Delete(key)
		return true
	})
}

const apiKeyHeader = "X-API-Key"

// LocalAPIKeyID is the c.Locals key RequireAPIKey stamps with the
// authenticated APIKey's own ID (distinct from LocalUserID, which is the
// key's owner: several keys can share one owner). Used by
// RequireIdempotency to scope idempotency keys per API key, and by
// openLimiter (routes.go) to rate-limit by the validated key rather than the
// raw header value.
const LocalAPIKeyID = "api_key_id"

// CurrentAPIKeyID reads LocalAPIKeyID, returning false if unset (e.g. a
// request that never went through RequireAPIKey).
func CurrentAPIKeyID(c *fiber.Ctx) (uint, bool) {
	id, ok := c.Locals(LocalAPIKeyID).(uint)
	return id, ok
}

// RequireAPIKey authenticates the /open/* integration routes (routes.Setup)
// against models.APIKey instead of the staff Bearer-JWT flow RequireAuth
// enforces: a server-to-server caller has no user session to log in as.
//
// A valid key sets the same c.Locals RequireAuth would (LocalUserID,
// LocalRole), pinned to the key's OwnerUserID/that user's current Role, so
// the reused CompanyHandler/ContactHandler code downstream (created_by/
// updated_by, any future RequireRoles gate) behaves exactly as it would for
// a normal logged-in request from that staff member.
func RequireAPIKey(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		raw := c.Get(apiKeyHeader)
		if raw == "" {
			return utils.Unauthorized(c, "Missing "+apiKeyHeader+" header")
		}
		hash := utils.HashAPIKey(raw)

		state, cached := apiKeyCacheGet(hash)
		if !cached {
			var row struct {
				ID          uint
				OwnerUserID uint
				IsActive    bool
				OwnerActive bool
				OwnerRole   models.Role
				Scopes      pq.StringArray `gorm:"type:text[]"`
			}
			err := db.Table("api_keys").
				Select("api_keys.id, api_keys.owner_user_id, api_keys.is_active, api_keys.scopes, users.is_active as owner_active, users.role as owner_role").
				Joins("JOIN users ON users.id = api_keys.owner_user_id").
				Where("api_keys.key_hash = ?", hash).
				Take(&row).Error
			if utils.LookupFailed(err) {
				return utils.Unavailable(c, err)
			}
			if err != nil {
				return utils.Unauthorized(c, "Invalid API key")
			}
			state = apiKeyState{
				keyID:       row.ID,
				ownerUserID: row.OwnerUserID,
				ownerRole:   row.OwnerRole,
				valid:       row.IsActive && row.OwnerActive,
				scopes:      scopeSet(models.APIKey{Scopes: row.Scopes}.EffectiveScopes()),
			}
			apiKeyCacheSet(hash, state)

			// Stamp last_used_at only on the DB round trip we're already
			// making (a cache miss) rather than on every request: an
			// integration can easily call this hundreds of times a minute, so
			// writing on every single one would be a write for every read
			// with no real benefit: last_used_at is an operational "is this
			// key still in use" signal for the Admin key list, not an
			// exact-to-the-request audit field, so being accurate to within
			// apiKeyCacheTTL is enough. Best-effort: an error here shouldn't
			// fail (or measurably slow down) the caller's actual request.
			if state.valid {
				utils.SafeGo(func() {
					db.Model(&models.APIKey{}).Where("id = ?", row.ID).Update("last_used_at", time.Now())
				})
			}
		}
		if !state.valid {
			return utils.Unauthorized(c, "Invalid API key")
		}

		c.Locals(LocalUserID, state.ownerUserID)
		c.Locals(LocalRole, state.ownerRole)
		c.Locals(LocalAPIKeyID, state.keyID)
		c.Locals(localAPIKeyScopes, state.scopes)
		return c.Next()
	}
}

const localAPIKeyScopes = "api_key_scopes"

func scopeSet(scopes []string) map[string]bool {
	set := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		set[s] = true
	}
	return set
}

// HasScope reports whether the request's API key holds scope. A request that
// didn't come through RequireAPIKey (a staff JWT request) has no scopes and
// gets false; scope checks are only wired on the /open group.
func HasScope(c *fiber.Ctx, scope string) bool {
	set, _ := c.Locals(localAPIKeyScopes).(map[string]bool)
	return set[scope]
}

// CurrentAPIKeyScopes lists the request's API-key scopes, sorted.
func CurrentAPIKeyScopes(c *fiber.Ctx) []string {
	set, _ := c.Locals(localAPIKeyScopes).(map[string]bool)
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	return models.SortedUnique(out)
}

// RequireScope 403s an /open request whose key holds none of scopes. Runs
// after RequireAPIKey and alongside (not instead of) the owner's role gate.
func RequireScope(scopes ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		for _, s := range scopes {
			if HasScope(c, s) {
				return c.Next()
			}
		}
		return utils.Forbidden(c, "This API key lacks the "+strings.Join(scopes, " or ")+" scope")
	}
}
