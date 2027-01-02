package models

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// The software-project sales flow (api-system-spec.md §7.11): what the
// customer needs (ProjectBrief), what it takes to build (EstimateRole,
// Estimate), extra scope after the Deal is Won (ChangeRequest) and earlier
// work to show a customer (CaseStudy).

// WorkType is the kind of work a brief asks for or a case study shows.
type WorkType string

// ValidWorkTypes in display order, mirrored in the rules contract.
var ValidWorkTypes = []WorkType{
	"website", "web_app", "mobile_app", "ecommerce", "integration", "ux_ui", "ai_data", "maintenance", "other",
}

// BriefPlatform is where the product has to run.
type BriefPlatform string

// ValidBriefPlatforms in display order, mirrored in the rules contract.
var ValidBriefPlatforms = []BriefPlatform{"web", "ios", "android", "line", "desktop", "other"}

// Limits, mirrored in the rules contract.
const (
	BriefMaxText            = 5000
	BriefMaxShort           = 200
	EstimateMaxModules      = 50
	EstimateMaxEfforts      = 20
	EstimateMaxName         = 200
	EstimateMaxNotes        = 2000
	EstimateMaxDays         = 1000
	EstimateMaxBuffer       = 100
	EstimateRoleMaxName     = 100
	ChangeRequestMaxTitle   = 200
	ChangeRequestMaxText    = 5000
	ChangeRequestMaxReason  = 500
	CaseStudyMaxTitle       = 200
	CaseStudyMaxSummary     = 1000
	CaseStudyMaxResult      = 500
	CaseStudyMaxURL         = 500
	CaseStudyMaxSuggestions = 5
)

// ProjectBrief is what the customer needs, written down once. A Lead and the
// Deal it became share one row (handlers/project_briefs.go finds it from
// either side), so converting a Lead copies nothing.
type ProjectBrief struct {
	HardDeleteModel
	LeadID        *uint          `gorm:"uniqueIndex" json:"lead_id"`
	DealID        *uint          `gorm:"uniqueIndex" json:"deal_id"`
	Problem       string         `gorm:"type:text;not null;default:''" json:"problem"`
	Features      string         `gorm:"type:text;not null;default:''" json:"features"` // must-haves, one per line
	Users         string         `gorm:"type:text;not null;default:''" json:"users"`
	WorkTypes     pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"work_types"`
	Platforms     pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"platforms"`
	Integrations  string         `gorm:"type:text;not null;default:''" json:"integrations"`
	Budget        string         `gorm:"type:varchar(200);not null;default:''" json:"budget"` // in the customer's words
	Deadline      *DateOnly      `gorm:"type:date" json:"deadline"`
	DecisionMaker string         `gorm:"type:varchar(200);not null;default:''" json:"decision_maker"`
	UpdatedBy     *uint          `json:"updated_by"`
}

func (ProjectBrief) TableName() string { return "project_briefs" }

// EstimateRole is one row of the Admin-managed rate card. DayCost (what a day
// costs the company) is optional and is only ever shown to managers.
type EstimateRole struct {
	HardDeleteModel
	Name     string   `gorm:"type:varchar(100);not null" json:"name"`
	DayRate  float64  `gorm:"not null" json:"day_rate"`
	DayCost  *float64 `json:"day_cost"`
	IsActive bool     `gorm:"not null" json:"is_active"`
}

func (EstimateRole) TableName() string { return "estimate_roles" }

// EstimateEffort is one role's days on a module.
type EstimateEffort struct {
	RoleID uint    `json:"role_id"`
	Days   float64 `json:"days"`
}

// EstimateModule is a part of the product that is estimated and quoted as
// one line.
type EstimateModule struct {
	Name    string           `json:"name"`
	Notes   string           `json:"notes"`
	Efforts []EstimateEffort `json:"efforts"`
}

// EstimateRate is a role's rate as it was when the estimate used it, so a
// later rate-card change doesn't move an estimate by itself.
type EstimateRate struct {
	RoleID  uint     `json:"role_id"`
	Name    string   `json:"name"`
	DayRate float64  `json:"day_rate"`
	DayCost *float64 `json:"day_cost"`
}

// EstimateModules is []EstimateModule stored as a jsonb column.
type EstimateModules []EstimateModule

func (m EstimateModules) Value() (driver.Value, error) {
	if m == nil {
		return "[]", nil
	}
	return json.Marshal(m)
}

func (m *EstimateModules) Scan(value interface{}) error {
	if value == nil {
		*m = EstimateModules{}
		return nil
	}
	return scanJSON(value, m, "EstimateModules")
}

// EstimateRates is []EstimateRate stored as a jsonb column.
type EstimateRates []EstimateRate

func (r EstimateRates) Value() (driver.Value, error) {
	if r == nil {
		return "[]", nil
	}
	return json.Marshal(r)
}

func (r *EstimateRates) Scan(value interface{}) error {
	if value == nil {
		*r = EstimateRates{}
		return nil
	}
	return scanJSON(value, r, "EstimateRates")
}

// Estimate is a Deal's man-day estimate, one per Deal.
type Estimate struct {
	HardDeleteModel
	DealID        uint            `gorm:"not null;uniqueIndex" json:"deal_id"`
	Modules       EstimateModules `gorm:"type:jsonb;not null;default:'[]'" json:"modules"`
	BufferPercent float64         `gorm:"not null" json:"buffer_percent"`
	Rates         EstimateRates   `gorm:"type:jsonb;not null;default:'[]'" json:"rates"`
	UpdatedBy     *uint           `json:"updated_by"`
}

func (Estimate) TableName() string { return "estimates" }

// ChangeRequestStatus is where a change request stands with the customer.
type ChangeRequestStatus string

const (
	ChangeRequestDraft     ChangeRequestStatus = "draft"
	ChangeRequestSent      ChangeRequestStatus = "sent"
	ChangeRequestApproved  ChangeRequestStatus = "approved"
	ChangeRequestRejected  ChangeRequestStatus = "rejected"
	ChangeRequestCancelled ChangeRequestStatus = "cancelled"
)

// ValidChangeRequestStatuses in display order, mirrored in the rules
// contract. ChangeRequestEditableStatuses are the ones a plain PATCH may set;
// approved and cancelled have endpoints of their own.
var (
	ValidChangeRequestStatuses = []ChangeRequestStatus{
		ChangeRequestDraft, ChangeRequestSent, ChangeRequestApproved, ChangeRequestRejected, ChangeRequestCancelled,
	}
	ChangeRequestEditableStatuses = []ChangeRequestStatus{ChangeRequestDraft, ChangeRequestSent, ChangeRequestRejected}
)

// ChangeRequest is scope added to a Won Deal. Once approved its TotalAmount
// is owed on top of the Deal's receivable, and InstallmentID is the payment
// schedule row it created. The Deal's own value doesn't change.
type ChangeRequest struct {
	HardDeleteModel
	DealID      uint    `gorm:"not null;index" json:"deal_id"`
	Number      int     `gorm:"not null" json:"number"` // 1, 2, 3 within the Deal
	Title       string  `gorm:"type:varchar(200);not null" json:"title"`
	Description string  `gorm:"type:text;not null;default:''" json:"description"`
	Amount      float64 `gorm:"not null" json:"amount"` // before VAT
	VatEnabled  bool    `gorm:"not null" json:"vat_enabled"`
	// TotalAmount is Amount plus VAT when VatEnabled, set on every save.
	TotalAmount float64             `gorm:"not null" json:"total_amount"`
	Status      ChangeRequestStatus `gorm:"type:varchar(16);not null;default:'draft'" json:"status"`
	// Who at the customer approved it, and when.
	ApprovedByName string     `gorm:"type:varchar(200);not null;default:''" json:"approved_by_name"`
	ApprovedOn     *DateOnly  `gorm:"type:date" json:"approved_on"`
	InstallmentID  *uint      `gorm:"index" json:"installment_id"`
	CancelReason   string     `gorm:"type:varchar(500);not null;default:''" json:"cancel_reason"`
	CancelledAt    *time.Time `json:"cancelled_at"`
	CreatedBy      *uint      `json:"created_by"`
	UpdatedBy      *uint      `json:"updated_by"`
}

func (ChangeRequest) TableName() string { return "change_requests" }

// CaseStudy is finished work that can be shown to a customer.
type CaseStudy struct {
	AuditedModel
	Title string `gorm:"type:varchar(200);not null" json:"title"`
	// ClientName is left empty for a client who doesn't want to be named.
	ClientName string         `gorm:"type:varchar(200);not null;default:''" json:"client_name"`
	Industry   string         `gorm:"type:varchar(200);not null;default:''" json:"industry"`
	WorkTypes  pq.StringArray `gorm:"type:text[];not null;default:'{}'" json:"work_types"`
	Summary    string         `gorm:"type:varchar(1000);not null;default:''" json:"summary"`
	Result     string         `gorm:"type:varchar(500);not null;default:''" json:"result"`
	URL        string         `gorm:"type:varchar(500);not null;default:''" json:"url"`
	IsActive   bool           `gorm:"not null" json:"is_active"`
}

func (CaseStudy) TableName() string { return "case_studies" }
