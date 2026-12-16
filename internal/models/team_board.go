package models

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// TeamBoardStatus is a Team Board lane. The lanes are fixed (not Admin
// configurable), in board order.
type TeamBoardStatus string

const (
	TeamBoardStatusTodo       TeamBoardStatus = "todo"
	TeamBoardStatusInProgress TeamBoardStatus = "in_progress"
	TeamBoardStatusReview     TeamBoardStatus = "review"
	TeamBoardStatusDone       TeamBoardStatus = "done"
)

// ValidTeamBoardStatuses lists every lane, left to right.
var ValidTeamBoardStatuses = []TeamBoardStatus{
	TeamBoardStatusTodo, TeamBoardStatusInProgress, TeamBoardStatusReview, TeamBoardStatusDone,
}

// IsValidTeamBoardStatus reports whether s is one of ValidTeamBoardStatuses.
func IsValidTeamBoardStatus(s TeamBoardStatus) bool {
	for _, v := range ValidTeamBoardStatuses {
		if v == s {
			return true
		}
	}
	return false
}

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

// TeamBoardCard is one card on the Team Board: a standalone Kanban of team
// work that is not related to any Prospect/Lead/Deal/Company/Contact
// (api-system-spec.md §8.9). Soft-deleted (AuditedModel).
type TeamBoardCard struct {
	AuditedModel
	Title       string            `gorm:"type:varchar(200);not null" json:"title"`
	Description string            `gorm:"type:text;not null;default:''" json:"description"`
	Status      TeamBoardStatus   `gorm:"type:varchar(16);not null;default:'todo';index" json:"status"`
	Priority    TeamBoardPriority `gorm:"type:varchar(8);not null;default:'medium'" json:"priority"`
	// AssignedTo must be an active user in TaskAssigneeRoles.
	AssignedTo *uint `gorm:"index" json:"assigned_to"`
	// DueDate is a calendar date; nil = none.
	DueDate *DateOnly `gorm:"type:date" json:"due_date"`
	// Position orders the card within its Status lane only, with the same
	// scheme as Deal.Position (handlers/card_position.go).
	Position float64 `gorm:"not null;default:0;index" json:"position"`
	// DoneAt is set when the card enters the done lane and cleared when it
	// leaves; serialized as completed_at.
	DoneAt *time.Time `json:"completed_at"`
}

func (TeamBoardCard) TableName() string { return "team_board_cards" }
