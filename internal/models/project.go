package models

import "time"

type ProjectStatus string

const (
	ProjectStatusNotStarted ProjectStatus = "Not Started"
	ProjectStatusInProgress ProjectStatus = "In Progress"
	ProjectStatusOnHold     ProjectStatus = "On Hold"
	ProjectStatusCompleted  ProjectStatus = "Completed"
	ProjectStatusCancelled  ProjectStatus = "Cancelled"
)

// Project — api-system-spec.md §8.3. A summary record only — no
// sub-resources for tasks/sprints/milestones per FR-CRM-071.
type Project struct {
	AuditedModel
	CompanyID uint   `gorm:"not null;index" json:"company_id"`
	DealID    *uint  `gorm:"index" json:"deal_id"`
	Name      string `gorm:"not null" json:"name"`
	// index — List/Export both filter on this column (applyProjectFilters);
	// previously the one status column among Company/Contact/Project left
	// unindexed despite the identical filter shape.
	Status        ProjectStatus `gorm:"type:varchar(16);default:'Not Started';index" json:"status"`
	StartDate     time.Time     `json:"start_date"`
	TargetEndDate *time.Time    `json:"target_end_date"`
	// ExpectedProposalDate/ExpectedStartDate are planning estimates set by
	// Sales before work is confirmed — distinct from StartDate (which is
	// record-creation time, not a schedule) and TargetEndDate (the deadline
	// the projects-at-risk report checks). Both nullable: unknown until
	// estimated.
	ExpectedProposalDate *time.Time `json:"expected_proposal_date"`
	ExpectedStartDate    *time.Time `json:"expected_start_date"`
	ProductionReference  *string    `json:"production_reference"`
	Notes                string     `json:"notes"`
	// Job closure (2026-12-05): a Project becomes Completed only through
	// POST /projects/:id/complete, which needs a note and an evidence file
	// (a signed delivery/acceptance document, handover photos, ...) from
	// whoever did the work. Works whether the closer is Production or, in a
	// team with no Production users, Sales. Reopening (any other status)
	// clears CompletedAt/CompletedBy; the last note and file stay as history.
	CompletionNote     string     `json:"completion_note"`
	CompletionFileURL  *string    `json:"completion_file_url"`
	CompletionFileName *string    `json:"completion_file_name"`
	CompletedAt        *time.Time `json:"completed_at"`
	CompletedBy        *uint      `json:"completed_by"`
}

func (Project) TableName() string { return "projects" }
