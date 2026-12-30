package models

import (
	"time"

	"github.com/lib/pq"
)

type ActivityType string

const (
	ActivityTypeCall    ActivityType = "call"
	ActivityTypeEmail   ActivityType = "email"
	ActivityTypeMeeting ActivityType = "meeting"
	// ActivityTypeLine: a LINE chat with the customer (2026-12-30). Before
	// it existed these were logged as notes, which don't count as contact.
	ActivityTypeLine ActivityType = "line"
	// ActivityTypeNote covers both a manually-logged freeform note and a
	// system-generated entry (e.g. a Prospect/Lead/Deal stage change); see
	// utils.LogCompanyActivity.
	ActivityTypeNote ActivityType = "note"
)

// ContactActivityTypes are the activities that mean someone was in touch
// with the customer. They move a new Lead to its next status
// (handlers/lead_first_contact.go) and count as engagement for its score
// (internal/scoring). A note is internal, so it does neither.
var ContactActivityTypes = []ActivityType{ActivityTypeCall, ActivityTypeEmail, ActivityTypeMeeting, ActivityTypeLine}

// ActivityRelatedType is shared by Activity.related_type and Task.related_type.
type ActivityRelatedType string

const (
	RelatedTypeContact  ActivityRelatedType = "contact"
	RelatedTypeCompany  ActivityRelatedType = "company"
	RelatedTypeDeal     ActivityRelatedType = "deal"
	RelatedTypeProspect ActivityRelatedType = "prospect"
	RelatedTypeLead     ActivityRelatedType = "lead"
)

// ValidCampaignTargetTypes lists every ActivityRelatedType a Campaign's Tasks
// may be created against. Deal/Prospect are valid Activity/Task related
// types but not valid Campaign targets: a campaign is outreach aimed at a
// contactable record (Company/Lead/Contact), not a pipeline object.
var ValidCampaignTargetTypes = []ActivityRelatedType{RelatedTypeCompany, RelatedTypeLead, RelatedTypeContact}

func IsValidCampaignTargetType(t ActivityRelatedType) bool {
	for _, v := range ValidCampaignTargetTypes {
		if v == t {
			return true
		}
	}
	return false
}

// ValidReferrerTypes lists every ActivityRelatedType valid as a Lead's
// referred_by_type (Lead.ReferredByType): a referral always traces back to
// a contactable record (Company/Contact), never a pipeline object
// (Deal/Prospect/Lead itself).
var ValidReferrerTypes = []ActivityRelatedType{RelatedTypeCompany, RelatedTypeContact}

func IsValidReferrerType(t ActivityRelatedType) bool {
	for _, v := range ValidReferrerTypes {
		if v == t {
			return true
		}
	}
	return false
}

// Activity: api-system-spec.md §7.2.
type Activity struct {
	HardDeleteModel
	Type    ActivityType `gorm:"type:varchar(16)" json:"type"`
	Subject string       `json:"subject"`
	Notes   string       `json:"notes"`
	// Composite index on (related_type, related_id); every List query filters
	// on both together (see ActivityHandler.List), so this is far more
	// effective than two separate single-column indexes bitmap-AND'd together.
	RelatedType ActivityRelatedType `gorm:"type:varchar(16);index:idx_activities_related,priority:1" json:"related_type"`
	RelatedID   uint                `gorm:"index:idx_activities_related,priority:2" json:"related_id"`
	// CreatedByID: the author: the only user who may edit the activity
	// (ActivityHandler.Update).
	CreatedByID uint   `json:"created_by_id"`
	CreatedBy   string `gorm:"-" json:"created_by"`
	// EditedAt, when the author last edited it (PUT /activities/:id); nil
	// if never. Separate from UpdatedAt, which a backdated create also sets.
	EditedAt *time.Time `json:"edited_at"`
	// MentionedUserIDs: the teammates this note @mentions (FR-CRM-034),
	// as accepted by ActivityHandler.Create (handlers/mentions.go): each was
	// notified in-app. The note itself keeps the readable "@First Last".
	MentionedUserIDs pq.Int64Array `gorm:"type:bigint[]" json:"mentioned_user_ids"`
}

func (Activity) TableName() string { return "activities" }
