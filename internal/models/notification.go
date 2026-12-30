package models

import "time"

// NotificationKind: what an in-app Notification is about (api-system-spec.md §7.8).
type NotificationKind string

const (
	// NotificationKindTaskDue: a pending Task the recipient is assigned to
	// reached its due date (internal/notifier/task_reminders.go), or a
	// workflow rule just created a Task for them, due today.
	NotificationKindTaskDue NotificationKind = "task_due"
	// NotificationKindTaskOverdue: the same Task is still pending a day
	// after its due date (one reminder per due date, never repeated).
	NotificationKindTaskOverdue NotificationKind = "task_overdue"
	// NotificationKindMention: someone @mentioned the recipient in an
	// Activity's notes (POST /activities with mentioned_user_ids).
	NotificationKindMention NotificationKind = "mention"
	// NotificationKindTeamCardAssigned: a Team Board card was assigned to
	// the recipient (create or reassign by someone else, or a recurring
	// card created for them).
	NotificationKindTeamCardAssigned NotificationKind = "team_card_assigned"
	// NotificationKindTeamCardMention: someone @mentioned the recipient in
	// a Team Board card comment.
	NotificationKindTeamCardMention NotificationKind = "team_card_mention"
	// NotificationKindContentCardAssigned: a marketing content card was
	// assigned to the recipient (by someone else, or handed to them when it
	// entered production).
	NotificationKindContentCardAssigned NotificationKind = "content_card_assigned"
	// NotificationKindContentRequestPosted: an idea the recipient sent to
	// Marketing went live (once per card, on its first post).
	NotificationKindContentRequestPosted NotificationKind = "content_request_posted"
	// NotificationKindContentIdeaReceived: Sales sent an idea in; goes to the
	// Marketing team (contentalert.Team).
	NotificationKindContentIdeaReceived NotificationKind = "content_idea_received"
	// NotificationKindContentRequestDropped: Marketing dropped an idea the
	// recipient sent in; Body is the reason.
	NotificationKindContentRequestDropped NotificationKind = "content_request_dropped"
	// NotificationKindContentCardReady: the maker handed in the finished
	// file, so the card can be scheduled.
	NotificationKindContentCardReady NotificationKind = "content_card_ready"
	// NotificationKindContentPostDue: a post's planned time has come and
	// someone has to post it by hand; Body lists the channels and times.
	NotificationKindContentPostDue NotificationKind = "content_post_due"
	// NotificationKindContentCardOverdue: a card is still in the same stage
	// the day after its due date (one reminder per due date).
	NotificationKindContentCardOverdue NotificationKind = "content_card_overdue"
	// NotificationKindContentResultsDue: the weekly reminder of posts that
	// have been out for a week without results; about the oldest one, Body
	// lists the titles.
	NotificationKindContentResultsDue NotificationKind = "content_results_due"
	// NotificationKindLeadAssigned: someone else gave the recipient a Lead:
	// a converted Potential Customer, a new Lead or a changed owner (not
	// bulk reassigns).
	NotificationKindLeadAssigned NotificationKind = "lead_assigned"
	// NotificationKindLeadUncontacted: a new Lead nobody has contacted yet,
	// brought to the Sales Managers by a "lead" notification rule.
	NotificationKindLeadUncontacted NotificationKind = "lead_uncontacted"
	// NotificationKindWeeklyDigest: last week's pipeline in numbers, to every
	// active Admin and Sales Manager on Monday morning (internal/digest).
	// About no single record; Data holds the week and its figures.
	NotificationKindWeeklyDigest NotificationKind = "weekly_digest"
)

// Notification is one in-app alert for one user: the bell in the top bar.
// Unlike NotificationLog (which records that a workflow rule fired for an
// entity, with no recipient), each row here belongs to exactly one
// recipient and carries its own read state.
//
// Exactly one of TaskID/ActivityID/TeamCardID/ContentCardID/LeadID is set: the record the alert is about
// (none for weekly_digest, which is about a week, not a record).
// The CRM record to open (related_type/related_id) and its display name are
// resolved from that source when listing, not copied here, so a Company/
// Contact merge that re-points the Task or Activity is followed, and a
// deleted source simply hides the notification (see liveNotifications).
type Notification struct {
	ID uint `gorm:"primaryKey" json:"id"`
	// (user_id, read_at) serves both the list (newest first per user) and
	// the unread count (read_at IS NULL per user).
	UserID     uint             `gorm:"not null;index:idx_notifications_user_read,priority:1" json:"user_id"`
	Kind       NotificationKind `gorm:"type:varchar(32);not null" json:"kind"`
	TaskID     *uint            `gorm:"index" json:"task_id"`
	ActivityID *uint            `gorm:"index" json:"activity_id"`
	// TeamCardID: the Team Board card the alert is about (team_card_*
	// kinds); listed as related_type "team_card" / related_id.
	TeamCardID *uint `gorm:"index" json:"team_card_id"`
	// ContentCardID: the marketing content card the alert is about; listed
	// as related_type "content_card" / related_id.
	ContentCardID *uint `gorm:"index" json:"content_card_id"`
	// LeadID: the Lead of a lead_assigned or lead_uncontacted alert.
	LeadID *uint `gorm:"index" json:"lead_id"`
	// ActorID, who caused it: the mentioning user. Nil for task reminders.
	ActorID *uint `json:"actor_id"`
	// Title: the Task title or the Activity subject at the time of the
	// alert, so the list reads the way it did when it fired.
	Title string `json:"title"`
	// Body: the start of the Activity notes for a mention, the Lead owner's
	// name for lead_uncontacted ("" when nobody owns it); "" otherwise.
	Body string `json:"body"`
	// Data: figures the app words in the reader's language, for a kind that
	// is about numbers rather than one record (weekly_digest:
	// digest.Highlights). Nil for the other kinds.
	Data      JSONMap    `gorm:"type:jsonb" json:"data,omitempty"`
	ReadAt    *time.Time `gorm:"index:idx_notifications_user_read,priority:2" json:"read_at"`
	CreatedAt time.Time  `gorm:"index" json:"created_at"`
}

func (Notification) TableName() string { return "notifications" }
