package models

import "github.com/lib/pq"

// Contact — api-system-spec.md §5.
type Contact struct {
	AuditedModel
	ConsentFields
	CompanyID uint   `gorm:"not null;index" json:"company_id"`
	Name      string `gorm:"not null" json:"name"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID — the contact's LINE ID (optional; carried over from the
	// Potential Customer/Lead a conversion created this Contact from).
	LineID    *string        `json:"line_id"`
	RoleTitle string         `json:"role_title"`
	Tags      pq.StringArray `gorm:"type:text[];index:idx_contacts_tags,type:gin" json:"tags"`
	// index — mirrors Company.Status's own index: List/Export both filter on
	// this column (applyContactFilters), same as Company's, so it shouldn't
	// be the one AuditedModel resource among the two left doing a sequential
	// scan for that filter as the table grows.
	Status ActiveArchivedStatus `gorm:"type:varchar(16);default:'active';index" json:"status"`
	// IsPrimary marks the one Contact a Sales rep should reach first for this
	// Company (FR-CRM-012). Enforced as at-most-one-per-company at the handler
	// layer (ContactHandler.Create/Update), not a DB constraint, since GORM has
	// no native "unique where true" partial index helper.
	IsPrimary bool `gorm:"default:false" json:"is_primary"`
	// CustomFields — Admin-defined custom field values; see Deal.CustomFields.
	CustomFields CustomFieldValues `gorm:"type:jsonb;not null;default:'{}'" json:"custom_fields"`
}

func (Contact) TableName() string { return "contacts" }
