package models

import (
	"sort"
	"time"

	"github.com/lib/pq"
)

// APIKey authenticates external/integration callers on the /open/* group
// (see routes.Setup and middleware.RequireAPIKey) — a separate credential
// from the staff Bearer-JWT login flow, since a server-to-server integration
// has no user to log in as. Every key acts AS an existing staff User
// (OwnerUserID): that user's ID/Role populate the same c.Locals RequireAuth
// would, so Create/Update on Company/Contact still get a real created_by/
// updated_by and any future RequireRoles gate on these routes is honored,
// same as a normal request from that user.
type APIKey struct {
	SimpleModel
	Name string `gorm:"not null" json:"name"`
	// KeyHash is sha256(raw key), hex-encoded — the raw key is shown to the
	// caller exactly once, at creation (utils.GenerateAPIKey), and never
	// stored or logged in recoverable form, same principle as PasswordHash.
	KeyHash string `gorm:"uniqueIndex;not null" json:"-"`
	// KeyPrefix is the raw key's first utils.APIKeyPrefixLen chars (the
	// "sk_live_" marker plus a few bytes of the secret) — stored only so an
	// Admin can tell keys apart in the list UI without the full secret ever
	// touching the DB.
	KeyPrefix   string     `gorm:"not null" json:"key_prefix"`
	OwnerUserID uint       `gorm:"not null;index" json:"owner_user_id"`
	IsActive    bool       `gorm:"default:true;not null" json:"is_active"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	CreatedBy   *uint      `json:"created_by,omitempty"`
	// RevokedAt/RevokedBy record a soft revoke (IsActive=false) — kept
	// instead of deleting the row so a revoked key's audit trail (who made
	// it, when, who killed it) survives for the Admin API-key list.
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	RevokedBy *uint      `json:"revoked_by,omitempty"`
	// Scopes limits what this key may do on /open/* (see APIScope*). The
	// owner's role still applies on top: a scope never grants more than the
	// owner could do in the staff app. NULL (every key issued before scopes
	// existed) means LegacyAPIKeyScopes, so those keys keep exactly the
	// access they had and gain nothing new.
	Scopes pq.StringArray `gorm:"type:text[]" json:"scopes"`
}

func (APIKey) TableName() string { return "api_keys" }

// Open API scopes. "<resource>:read" unlocks list/get, "<resource>:write"
// create/update (and status moves/convert where the Open API has them).
const (
	ScopeCompaniesRead         = "companies:read"
	ScopeCompaniesWrite        = "companies:write"
	ScopeContactsRead          = "contacts:read"
	ScopeContactsWrite         = "contacts:write"
	ScopeProjectsRead          = "projects:read"
	ScopeProjectsWrite         = "projects:write"
	ScopeProductsRead          = "products:read"
	ScopeProductsWrite         = "products:write"
	ScopeProspectsRead         = "prospects:read"
	ScopeProspectsWrite        = "prospects:write"
	ScopeLeadsRead             = "leads:read"
	ScopeLeadsWrite            = "leads:write"
	ScopeDealsRead             = "deals:read" // deals, their quotes and contracts
	ScopePaymentsRead          = "payments:read"
	ScopePaymentSchedulesRead  = "payment_schedules:read" // installments only
	ScopeCampaignsRead         = "campaigns:read"
	ScopeCampaignsWrite        = "campaigns:write"
	ScopeTasksRead             = "tasks:read"
	ScopeTasksWrite            = "tasks:write"
	ScopeActivitiesRead        = "activities:read"
	ScopeActivitiesWrite       = "activities:write"
	ScopeAttachmentsRead       = "attachments:read"
	ScopeCustomerProductsRead  = "customer_products:read"
	ScopeCustomerProductsWrite = "customer_products:write"
	ScopeUsersRead             = "users:read"
	ScopeReportsRead           = "reports:read"
	ScopeExternalRefsRead      = "external_refs:read"
	ScopeExternalRefsWrite     = "external_refs:write"
)

// ValidAPIKeyScopes is every scope an Admin may grant.
var ValidAPIKeyScopes = []string{
	ScopeCompaniesRead, ScopeCompaniesWrite, ScopeContactsRead, ScopeContactsWrite,
	ScopeProjectsRead, ScopeProjectsWrite, ScopeProductsRead, ScopeProductsWrite,
	ScopeProspectsRead, ScopeProspectsWrite, ScopeLeadsRead, ScopeLeadsWrite,
	ScopeDealsRead, ScopePaymentsRead, ScopePaymentSchedulesRead,
	ScopeCampaignsRead, ScopeCampaignsWrite, ScopeTasksRead, ScopeTasksWrite,
	ScopeActivitiesRead, ScopeActivitiesWrite, ScopeAttachmentsRead,
	ScopeCustomerProductsRead, ScopeCustomerProductsWrite,
	ScopeUsersRead, ScopeReportsRead, ScopeExternalRefsRead, ScopeExternalRefsWrite,
}

// IsValidAPIKeyScope reports whether s is in ValidAPIKeyScopes.
func IsValidAPIKeyScope(s string) bool {
	for _, v := range ValidAPIKeyScopes {
		if v == s {
			return true
		}
	}
	return false
}

// LegacyAPIKeyScopes is what a key with NULL scopes may do: the Open API as
// it was before scopes existed.
var LegacyAPIKeyScopes = []string{
	ScopeCompaniesRead, ScopeCompaniesWrite, ScopeContactsRead, ScopeContactsWrite,
	ScopeProjectsRead, ScopeProjectsWrite, ScopeProductsRead, ScopeProductsWrite,
	ScopeProspectsRead, ScopeProspectsWrite, ScopeLeadsRead, ScopeLeadsWrite,
	ScopePaymentSchedulesRead,
}

// APIKeyScopePresets are starting points for the integrations this CRM is
// built to feed (docs/OPEN_API_USE_CASES.md). POST /admin/api-keys takes
// "preset" as a shorthand for its scope list; "scopes" adds to it.
var APIKeyScopePresets = map[string][]string{
	"expense": {
		ScopeCompaniesRead, ScopeContactsRead, ScopeProjectsRead, ScopeProductsRead,
		ScopeDealsRead, ScopePaymentsRead, ScopePaymentSchedulesRead,
		ScopeUsersRead, ScopeReportsRead, ScopeExternalRefsRead, ScopeExternalRefsWrite,
	},
	"marketing": {
		ScopeCompaniesRead, ScopeCompaniesWrite, ScopeContactsRead, ScopeContactsWrite,
		ScopeProspectsRead, ScopeProspectsWrite, ScopeLeadsRead, ScopeLeadsWrite,
		ScopeCampaignsRead, ScopeCampaignsWrite, ScopeProductsRead,
		ScopeUsersRead, ScopeReportsRead, ScopeExternalRefsRead, ScopeExternalRefsWrite,
	},
	"operations": {
		ScopeCompaniesRead, ScopeContactsRead, ScopeProjectsRead, ScopeProjectsWrite,
		ScopeProductsRead, ScopeDealsRead, ScopePaymentSchedulesRead,
		ScopeTasksRead, ScopeTasksWrite, ScopeActivitiesRead, ScopeActivitiesWrite,
		ScopeAttachmentsRead, ScopeCustomerProductsRead, ScopeCustomerProductsWrite,
		ScopeUsersRead, ScopeReportsRead, ScopeExternalRefsRead, ScopeExternalRefsWrite,
	},
	"legacy": LegacyAPIKeyScopes,
}

// EffectiveScopes is the scope list a key actually has (Legacy for NULL).
func (k APIKey) EffectiveScopes() []string {
	if k.Scopes == nil {
		return LegacyAPIKeyScopes
	}
	return k.Scopes
}

// SortedUnique returns in de-duplicated and sorted, as a new slice — the
// stored form of scope and webhook event lists.
func SortedUnique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
