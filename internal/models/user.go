package models

import (
	"slices"
	"time"
)

// Role reconciles the spec's flagged mismatch (api-system-spec.md §2.1 note): the RBAC
// rules in §1.7 are defined against Admin/Sales Rep/Sales Manager/Production, so those
// are the roles actually enforced and stored here rather than the frontend's placeholder
// Admin/Editor/Viewer enum. Revisit if the product owner reconciles the naming.
type Role string

const (
	RoleAdmin        Role = "Admin"
	RoleSalesRep     Role = "Sales Rep"
	RoleSalesManager Role = "Sales Manager"
	// RoleProduction is retired (2026-12-05): merged into RoleOperation,
	// which can do everything it could plus Tasks. Kept only so the boot
	// migration (database.MergeProductionIntoOperation) can name it; it is
	// not in ValidRoles, so no user can be given it.
	RoleProduction Role = "Production"
	// RoleMarketing owns the Prospect funnel (pre-Lead Company/Contact
	// outreach); see biz_spec/feature-spec.md's Prospect Management section
	// (it isn't in spec §1.7's RBAC table).
	RoleMarketing Role = "Marketing"
	// RoleOperation (2026-12-05) is the company's own delivery/operations
	// staff: a Project's status and reference, closing jobs with evidence,
	// attaching files to Projects, and being assigned Tasks. No Leads/Deals/
	// Prospects/Companies of its own. Absorbed the old Production role.
	RoleOperation Role = "Operation"
)

// ValidRoles is every Role: the set RequireRoles gates are written against.
var ValidRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing, RoleOperation}

func IsValidRole(r Role) bool {
	return slices.Contains(ValidRoles, r)
}

// SalesPipelineRoles may work Leads, Deals and Prospects (and their
// attachments); every role but Production.
var SalesPipelineRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing}

// ProjectFieldLimitedRoles may update only a Project's status and
// production_reference (projects.go's Update).
var ProjectFieldLimitedRoles = []Role{RoleOperation}

// ProjectCloseRoles may close a job (POST /projects/:id/complete): the Sales
// roles, so a team with no operations staff isn't stuck, and the people who
// deliver the work.
// ProductCatalogRoles may add and edit catalog Products (2026-12-05; was
// Admin only): not Sales Rep, Operation or Production.
var ProductCatalogRoles = []Role{RoleAdmin, RoleSalesManager, RoleMarketing}

// AdCampaignReadRoles may list and read Ad campaigns (record forms' pickers
// need them); AdCampaignWriteRoles may create/edit/delete them and record or
// import their spend (2026-12-05). Production/Operation have neither.
var AdCampaignReadRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing}
var AdCampaignWriteRoles = []Role{RoleAdmin, RoleSalesManager, RoleMarketing}

// AdReportRoles may read the ad performance report.
var AdReportRoles = []Role{RoleAdmin, RoleSalesManager, RoleMarketing}

// MarketingRoles run marketing mode: content, research, social results and
// settings (api-system-spec.md §7.10). MarketingContentRoles may also open
// the content board and be assigned a card: Operation (the people who edit
// the video or draw the graphics) works only on its own cards, in production.
var MarketingRoles = []Role{RoleAdmin, RoleSalesManager, RoleMarketing}
var MarketingContentRoles = []Role{RoleAdmin, RoleSalesManager, RoleMarketing, RoleOperation}

var ProjectCloseRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing, RoleOperation}

// TaskAssigneeRoles may be assigned a Task: the Sales roles plus Operation
// (follow-ups on a delivery). Deals/Leads/Prospects stay SalesPipelineRoles.
var TaskAssigneeRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing, RoleOperation}

// AttachmentUploadRoles may upload attachments; Operation only onto a
// Project (attachments.go's Create checks related_type).
var AttachmentUploadRoles = []Role{RoleAdmin, RoleSalesRep, RoleSalesManager, RoleMarketing, RoleOperation}

// User is the staff account model: api-system-spec.md §2.1.
type User struct {
	AuditedModel
	FirstName         string `gorm:"not null" json:"first_name"`
	LastName          string `gorm:"not null" json:"last_name"`
	Tel               string `json:"tel"`
	Email             string `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash      string `gorm:"not null" json:"-"`
	Role              Role   `gorm:"type:varchar(32);not null" json:"role"`
	Notes             string `json:"notes"`
	AcceptedConsentID *uint  `json:"accepted_consent_id"`
	IsActive          bool   `gorm:"default:true" json:"is_active"`
	// MustChangePassword is set whenever an Admin assigns this account's password
	// (creation or reset) and cleared once the holder sets their own via
	// POST /auth/change-password; see middleware.RequirePasswordChanged.
	MustChangePassword bool       `gorm:"default:false;not null" json:"must_change_password"`
	LatestLogin        *time.Time `json:"latest_login"`
	// TokenVersion is embedded in every JWT issued to this user (see
	// utils.GenerateToken/Claims) and compared against the DB value on every
	// request (middleware.RequireAuth). Bumping it, on logout, or an Admin
	// forcing one: instantly invalidates every previously-issued token for
	// this user without needing a server-side token blocklist.
	TokenVersion int `gorm:"default:0;not null" json:"-"`
}

func (User) TableName() string { return "users" }
