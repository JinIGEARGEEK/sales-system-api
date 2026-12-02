package models

import "time"

// ExternalRef maps a CRM record to its id in another system (the expense
// system, the marketing tool, operations' project tracker, ...), so each
// integration can find "its" record here without keeping its own mapping
// table. One row per (system, resource_type, resource_id): a record has at
// most one id per system, and an external id names at most one record of a
// type per system (both unique indexes below).
type ExternalRef struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	System       string    `gorm:"type:varchar(40);not null;uniqueIndex:idx_external_refs_record,priority:1;uniqueIndex:idx_external_refs_external,priority:1" json:"system"`
	ResourceType string    `gorm:"type:varchar(32);not null;uniqueIndex:idx_external_refs_record,priority:2;uniqueIndex:idx_external_refs_external,priority:2" json:"resource_type"`
	ResourceID   uint      `gorm:"not null;uniqueIndex:idx_external_refs_record,priority:3" json:"resource_id"`
	ExternalID   string    `gorm:"type:varchar(255);not null;uniqueIndex:idx_external_refs_external,priority:3" json:"external_id"`
	// APIKeyID is the key that last wrote the mapping.
	APIKeyID *uint `json:"api_key_id,omitempty"`
}

func (ExternalRef) TableName() string { return "external_refs" }

// ExternalRefResource describes one resource type an ExternalRef may point
// at: the table its id lives in and the scope needed to see it.
type ExternalRefResource struct {
	Table     string
	ReadScope string
	// SoftDelete: the table has deleted_at, so a trashed row doesn't count.
	SoftDelete bool
}

// ExternalRefResources is every resource_type an ExternalRef accepts.
var ExternalRefResources = map[string]ExternalRefResource{
	"company":  {"companies", ScopeCompaniesRead, true},
	"contact":  {"contacts", ScopeContactsRead, true},
	"project":  {"projects", ScopeProjectsRead, true},
	"product":  {"products", ScopeProductsRead, true},
	"prospect": {"prospects", ScopeProspectsRead, true},
	"lead":     {"leads", ScopeLeadsRead, true},
	"deal":     {"deals", ScopeDealsRead, true},
	"quote":    {"quotes", ScopeDealsRead, false},
	"contract": {"contracts", ScopeDealsRead, false},
	"payment":  {"payments", ScopePaymentsRead, true},
	"task":     {"tasks", ScopeTasksRead, false},
	"campaign": {"campaigns", ScopeCampaignsRead, false},
}
