package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
)

// TeamBoardPriority is a triage hint with no behavior attached.
type TeamBoardPriority string

const (
	TeamBoardPriorityLow    TeamBoardPriority = "low"
	TeamBoardPriorityMedium TeamBoardPriority = "medium"
	TeamBoardPriorityHigh   TeamBoardPriority = "high"
)

// ValidTeamBoardPriorities lists every accepted priority, low to high.
var ValidTeamBoardPriorities = []TeamBoardPriority{
	TeamBoardPriorityLow, TeamBoardPriorityMedium, TeamBoardPriorityHigh,
}

// IsValidTeamBoardPriority reports whether p is one of ValidTeamBoardPriorities.
func IsValidTeamBoardPriority(p TeamBoardPriority) bool {
	for _, v := range ValidTeamBoardPriorities {
		if v == p {
			return true
		}
	}
	return false
}

// DateOnly is a calendar date stored in a `date` column and serialized as
// "YYYY-MM-DD" (no time, no zone), the date-only convention of the frontend.
type DateOnly time.Time

const dateOnlyLayout = "2006-01-02"

// Time returns the date as a UTC-midnight time.Time.
func (d DateOnly) Time() time.Time { return time.Time(d) }

// MarshalJSON writes "YYYY-MM-DD".
func (d DateOnly) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(d).Format(dateOnlyLayout) + `"`), nil
}

// UnmarshalJSON reads "YYYY-MM-DD".
func (d *DateOnly) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(dateOnlyLayout, s)
	if err != nil {
		return err
	}
	*d = DateOnly(t)
	return nil
}

// Value stores the date as its YYYY-MM-DD text.
func (d DateOnly) Value() (driver.Value, error) {
	return time.Time(d).Format(dateOnlyLayout), nil
}

// Scan reads a date column (the driver hands back a time.Time).
func (d *DateOnly) Scan(value interface{}) error {
	switch v := value.(type) {
	case time.Time:
		*d = DateOnly(time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC))
	case string:
		t, err := time.Parse(dateOnlyLayout, v[:min(len(v), 10)])
		if err != nil {
			return err
		}
		*d = DateOnly(t)
	default:
		return fmt.Errorf("DateOnly: unsupported scan type %T", value)
	}
	return nil
}

// TeamBoardRecurrence says how a card repeats once finished.
type TeamBoardRecurrence string

const (
	TeamBoardRecurrenceNone    TeamBoardRecurrence = "none"
	TeamBoardRecurrenceDaily   TeamBoardRecurrence = "daily"
	TeamBoardRecurrenceWeekly  TeamBoardRecurrence = "weekly"
	TeamBoardRecurrenceMonthly TeamBoardRecurrence = "monthly"
)

// ValidTeamBoardRecurrences lists every accepted recurrence.
var ValidTeamBoardRecurrences = []TeamBoardRecurrence{
	TeamBoardRecurrenceNone, TeamBoardRecurrenceDaily, TeamBoardRecurrenceWeekly, TeamBoardRecurrenceMonthly,
}

// IsValidTeamBoardRecurrence reports whether r is one of ValidTeamBoardRecurrences.
func IsValidTeamBoardRecurrence(r TeamBoardRecurrence) bool {
	for _, v := range ValidTeamBoardRecurrences {
		if v == r {
			return true
		}
	}
	return false
}

// Team Board card limits, mirrored in the rules contract.
const (
	TeamBoardMaxLabels         = 5
	TeamBoardMaxAssignees      = 10
	TeamBoardMaxLabelLen       = 30
	TeamBoardMaxChecklistItems = 30
	TeamBoardMaxChecklistText  = 200
	TeamBoardMaxCommentLen     = 4000
	TeamBoardMaxLaneName       = 40
	TeamBoardMaxLaneDesc       = 120
	// TeamBoardDefaultLaneColor is a new lane's colour when none is sent.
	TeamBoardDefaultLaneColor = "#5B5FE9"
)

// TeamBoardChecklistItem is one line of a card's checklist.
type TeamBoardChecklistItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// TeamBoardChecklist is a card's checklist, stored as jsonb and never null.
type TeamBoardChecklist []TeamBoardChecklistItem

// Value stores the checklist as jsonb ('[]' when empty).
func (c TeamBoardChecklist) Value() (driver.Value, error) {
	if c == nil {
		c = TeamBoardChecklist{}
	}
	b, err := json.Marshal(c)
	return string(b), err
}

// Scan reads the jsonb column.
func (c *TeamBoardChecklist) Scan(value interface{}) error {
	var raw []byte
	switch v := value.(type) {
	case nil:
		*c = TeamBoardChecklist{}
		return nil
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("TeamBoardChecklist: unsupported scan type %T", value)
	}
	out := TeamBoardChecklist{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*c = out
	return nil
}

// TeamBoardLane is one configurable Team Board lane (Admin CRUD at
// /admin/team-board-lanes). Cards store the lane's Key in their status, so a
// rename never touches cards. IsDone marks a finished lane: entering it sets
// a card's completed_at and triggers recurrence. Changing IsDone on a lane
// that already holds cards re-derives nothing retroactively (completed_at
// stays as it was).
type TeamBoardLane struct {
	ID uint `gorm:"primaryKey" json:"id"`
	// Key is immutable and unique: a slug of the name at creation, or
	// lane_<id> when the name has no usable slug.
	Key         string `gorm:"type:varchar(32);not null;uniqueIndex" json:"key"`
	Name        string `gorm:"type:varchar(40);not null" json:"name"`
	Description string `gorm:"type:varchar(120);not null;default:''" json:"description"`
	Color       string `gorm:"type:varchar(7);not null;default:'#5B5FE9'" json:"color"`
	SortOrder   int    `gorm:"not null;default:0" json:"sort_order"`
	IsDone      bool   `gorm:"not null;default:false" json:"is_done"`
	IsActive    bool   `gorm:"not null;default:true" json:"is_active"`
	// CardCount is the live cards in the lane (list responses only).
	CardCount int64     `gorm:"-" json:"card_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (TeamBoardLane) TableName() string { return "team_board_lanes" }

// DefaultTeamBoardLanes are seeded when the table is empty.
var DefaultTeamBoardLanes = []TeamBoardLane{
	{Key: "todo", Name: "To do", Description: "Waiting to be picked up", Color: "#5B5FE9", SortOrder: 1, IsActive: true},
	{Key: "in_progress", Name: "In progress", Description: "Someone is on it", Color: "#4A9FE8", SortOrder: 2, IsActive: true},
	{Key: "review", Name: "In review", Description: "Ready for a second look", Color: "#F5A623", SortOrder: 3, IsActive: true},
	{Key: "done", Name: "Done", Description: "Finished", Color: "#00C875", SortOrder: 4, IsDone: true, IsActive: true},
}

// TeamBoardCard is one card on the Team Board: a standalone Kanban of team
// work that is not related to any Prospect/Lead/Deal/Company/Contact
// (api-system-spec.md §8.9). Soft-deleted (AuditedModel).
type TeamBoardCard struct {
	AuditedModel
	Title       string `gorm:"type:varchar(200);not null" json:"title"`
	Description string `gorm:"type:text;not null;default:''" json:"description"`
	// Status is a TeamBoardLane.Key.
	Status   string            `gorm:"type:varchar(32);not null;default:'todo';index" json:"status"`
	Priority TeamBoardPriority `gorm:"type:varchar(8);not null;default:'medium'" json:"priority"`
	// AssignedTo is the legacy single-assignee mirror: the first of
	// AssigneeIDs, or nil. Kept in step on every write.
	AssignedTo *uint `gorm:"index" json:"assigned_to"`
	// AssigneeIDs are the card's assignees, all equal, in the order they were
	// added (team_board_card_assignees); never null. Each new one must be an
	// active user in TaskAssigneeRoles. Filled by the handlers, not stored here.
	AssigneeIDs []uint `gorm:"-" json:"assignee_ids"`
	// DueDate is a calendar date; nil = none.
	DueDate *DateOnly `gorm:"type:date" json:"due_date"`
	// Position orders the card within its Status lane only, with the same
	// scheme as Deal.Position (handlers/card_position.go).
	Position float64 `gorm:"not null;default:0;index" json:"position"`
	// DoneAt is set when the card enters a done lane and cleared when it
	// leaves; serialized as completed_at.
	DoneAt *time.Time `json:"completed_at"`
	// Labels: up to 5 short tags, unique case-insensitively; [] when none.
	Labels    pq.StringArray     `gorm:"type:text[];not null;default:'{}'" json:"labels"`
	Checklist TeamBoardChecklist `gorm:"type:jsonb;not null;default:'[]'" json:"checklist"`
	// Recurrence: when a card with anything but none enters a done lane the
	// next occurrence is created and this one reverts to none.
	Recurrence TeamBoardRecurrence `gorm:"type:varchar(8);not null;default:'none'" json:"recurrence"`
	// CommentCount/AttachmentCount are filled by the handlers, not stored.
	CommentCount    int64 `gorm:"-" json:"comment_count"`
	AttachmentCount int64 `gorm:"-" json:"attachment_count"`
}

func (TeamBoardCard) TableName() string { return "team_board_cards" }

// keepNonNil makes labels/checklist marshal as [] rather than null.
func (c *TeamBoardCard) keepNonNil() {
	if c.Labels == nil {
		c.Labels = pq.StringArray{}
	}
	if c.Checklist == nil {
		c.Checklist = TeamBoardChecklist{}
	}
	if c.Recurrence == "" {
		c.Recurrence = TeamBoardRecurrenceNone
	}
	if c.AssigneeIDs == nil {
		c.AssigneeIDs = []uint{}
	}
}

// TeamBoardCardAssignee is one assignee of a card. Rows are ordered by ID
// (the order they were added); a user appears once per card.
type TeamBoardCardAssignee struct {
	ID        uint `gorm:"primaryKey"`
	CardID    uint `gorm:"not null;uniqueIndex:idx_team_board_card_assignee"`
	UserID    uint `gorm:"not null;uniqueIndex:idx_team_board_card_assignee;index"`
	CreatedAt time.Time
}

func (TeamBoardCardAssignee) TableName() string { return "team_board_card_assignees" }

// BeforeSave keeps Labels/Checklist non-nil.
func (c *TeamBoardCard) BeforeSave(*gorm.DB) error { c.keepNonNil(); return nil }

// AfterFind keeps Labels/Checklist non-nil.
func (c *TeamBoardCard) AfterFind(*gorm.DB) error { c.keepNonNil(); return nil }

// TeamBoardComment is a comment on a Team Board card (soft-deleted).
type TeamBoardComment struct {
	AuditedModel
	CardID           uint          `gorm:"not null;index" json:"card_id"`
	Body             string        `gorm:"type:text;not null" json:"body"`
	AuthorID         uint          `gorm:"not null" json:"author_id"`
	MentionedUserIDs pq.Int64Array `gorm:"type:bigint[];not null;default:'{}'" json:"mentioned_user_ids"`
}

func (TeamBoardComment) TableName() string { return "team_board_comments" }

// BeforeSave keeps MentionedUserIDs non-nil.
func (c *TeamBoardComment) BeforeSave(*gorm.DB) error {
	if c.MentionedUserIDs == nil {
		c.MentionedUserIDs = pq.Int64Array{}
	}
	return nil
}

// AfterFind keeps MentionedUserIDs non-nil.
func (c *TeamBoardComment) AfterFind(*gorm.DB) error { return c.BeforeSave(nil) }
