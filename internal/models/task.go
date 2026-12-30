package models

import "time"

type TaskStatus string

const (
	TaskStatusPending TaskStatus = "pending"
	TaskStatusDone    TaskStatus = "done"
)

// TaskPriority: a plain triage hint, no workflow behavior attached (unlike
// Status). Mirrors the LostReason enum pattern: type + const block + a
// Valid*/IsValid* pair used at the handler layer.
type TaskPriority string

const (
	TaskPriorityLow    TaskPriority = "low"
	TaskPriorityMedium TaskPriority = "medium"
	TaskPriorityHigh   TaskPriority = "high"
)

// ValidTaskPriorities lists every accepted TaskPriority value, for handler-layer validation.
var ValidTaskPriorities = []TaskPriority{TaskPriorityLow, TaskPriorityMedium, TaskPriorityHigh}

func IsValidTaskPriority(p TaskPriority) bool {
	if p == "" {
		return true
	}
	for _, v := range ValidTaskPriorities {
		if v == p {
			return true
		}
	}
	return false
}

// TaskOutcome: how a finished follow-up went, picked when the Task is
// marked done (PATCH /tasks/:id/toggle). Optional: nil means "done, outcome
// not recorded". Campaign progress tallies these into a response rate.
type TaskOutcome string

const (
	TaskOutcomeInterested    TaskOutcome = "interested"
	TaskOutcomeNotNow        TaskOutcome = "not_now"
	TaskOutcomeNotInterested TaskOutcome = "not_interested"
	TaskOutcomeNoAnswer      TaskOutcome = "no_answer"
	TaskOutcomeWrongContact  TaskOutcome = "wrong_contact"
)

// ValidTaskOutcomes lists every accepted TaskOutcome value, for handler-layer validation.
var ValidTaskOutcomes = []TaskOutcome{TaskOutcomeInterested, TaskOutcomeNotNow, TaskOutcomeNotInterested, TaskOutcomeNoAnswer, TaskOutcomeWrongContact}

func IsValidTaskOutcome(o TaskOutcome) bool {
	for _, v := range ValidTaskOutcomes {
		if v == o {
			return true
		}
	}
	return false
}

// IsReached reports whether the outcome means the target was actually
// reached (they answered, whatever they said): the response-rate numerator.
func (o TaskOutcome) IsReached() bool {
	return o == TaskOutcomeInterested || o == TaskOutcomeNotNow || o == TaskOutcomeNotInterested
}

// TaskRelatedType = ActivityRelatedType (api-system-spec.md §7.6).
type TaskRelatedType = ActivityRelatedType

// Task: api-system-spec.md §7.6.
type Task struct {
	HardDeleteModel
	// Composite index on (related_type, related_id); every List query filters
	// on both together (see TaskHandler.List), same reasoning as Activity's.
	RelatedType TaskRelatedType `gorm:"type:varchar(16);index:idx_tasks_related,priority:1" json:"related_type"`
	RelatedID   uint            `gorm:"index:idx_tasks_related,priority:2" json:"related_id"`
	Title       string          `json:"title"`
	// Description is a free-text elaboration on Title, optional: kept as a
	// separate field rather than folded into Title so the task list can show
	// a short name with the fuller detail available on demand.
	Description string     `json:"description"`
	DueDate     time.Time  `json:"due_date"`
	Status      TaskStatus `gorm:"type:varchar(16);default:'pending';index" json:"status"`
	// Priority is a plain triage label (Low/Medium/High): display-only, no
	// automated behavior (unlike Status), same spirit as Deal.LostReason.
	Priority TaskPriority `gorm:"type:varchar(16);default:'medium'" json:"priority"`
	// AssignedTo is a TaskHandler.List filter column: indexed for the same
	// reason Deal.AssignedTo/Lead.AssignedTo are.
	AssignedTo *uint `gorm:"index" json:"assigned_to"`
	// NotifiedAt is set once the due-date reminder (in-app notification, plus
	// an email when SMTP is configured) has gone out for this task, so the
	// background checker doesn't re-send it on every tick. Cleared when the
	// due date changes (TaskHandler.Update), so a snoozed task reminds again.
	NotifiedAt *time.Time `gorm:"index" json:"notified_at"`
	// OverdueNotifiedAt is the same claim for the one "still open a day after
	// its due date" in-app reminder (models.NotificationKindTaskOverdue).
	OverdueNotifiedAt *time.Time `gorm:"index" json:"overdue_notified_at"`
	// CampaignID links a task to the Campaign it was bulk-created for (see
	// CampaignHandler.BulkCreateTasks): nullable, since most tasks aren't
	// created as part of a campaign.
	CampaignID *uint `gorm:"index" json:"campaign_id"`
	// Outcome is set only while Status is done (Toggle clears it on reopen).
	Outcome *TaskOutcome `gorm:"type:varchar(16)" json:"outcome"`
	// NotificationLogID is the rule firing that created this alert Task, how
	// internal/alerts finds the reason to check. Nil on every other Task,
	// and once the assignee reopens one that closed itself.
	NotificationLogID *uint `gorm:"index" json:"-"`
	// AutoClosedAt is when internal/alerts closed the Task because its
	// reason was gone; nil when a person completed it.
	AutoClosedAt *time.Time `json:"auto_closed_at"`
}

func (Task) TableName() string { return "tasks" }
