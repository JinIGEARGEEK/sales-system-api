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
	// POST /projects/:id/complete, with a closing note and optional evidence
	// (a signed delivery/acceptance document, handover photos, ...) from
	// whoever did the work. Works whether the closer is Production or, in a
	// team with no Production users, Sales. Reopening (any other status)
	// clears CompletedAt/CompletedBy; the last note and files stay as history.
	CompletionNote string `json:"completion_note"`
	// CompletionFiles — the last closure's evidence files (0 to 5), in
	// upload order. completion_file_url/completion_file_name mirror the
	// first one, for clients written when a closure took a single file.
	CompletionFiles    CompletionFiles `gorm:"type:jsonb;not null;default:'[]'" json:"completion_files"`
	CompletionFileURL  *string         `json:"completion_file_url"`
	CompletionFileName *string         `json:"completion_file_name"`
	CompletedAt        *time.Time      `json:"completed_at"`
	CompletedBy        *uint           `json:"completed_by"`
}

func (Project) TableName() string { return "projects" }

// SetCompletionFiles records a closure's evidence: the list, and its first
// file in the legacy single-file fields. Always set them through here so
// the two never disagree.
func (p *Project) SetCompletionFiles(files CompletionFiles) {
	p.CompletionFiles = files
	p.CompletionFileURL, p.CompletionFileName = nil, nil
	if len(files) > 0 {
		first := files[0]
		p.CompletionFileURL, p.CompletionFileName = &first.URL, &first.Name
	}
}

// CompletionFileURLs lists every evidence file URL the Project holds — the
// list plus the legacy single column, which a row from before the list
// existed may hold alone — without duplicates.
func (p *Project) CompletionFileURLs() []string {
	urls := make([]string, 0, len(p.CompletionFiles)+1)
	seen := make(map[string]bool, cap(urls))
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	for _, f := range p.CompletionFiles {
		add(f.URL)
	}
	if p.CompletionFileURL != nil {
		add(*p.CompletionFileURL)
	}
	return urls
}

// EvidenceFileName is the uploaded name of the evidence file at url, and
// whether the Project holds that file.
func (p *Project) EvidenceFileName(url string) (string, bool) {
	for _, f := range p.CompletionFiles {
		if f.URL == url {
			return f.Name, true
		}
	}
	if p.CompletionFileURL != nil && *p.CompletionFileURL == url {
		if p.CompletionFileName != nil {
			return *p.CompletionFileName, true
		}
		return "", true
	}
	return "", false
}
