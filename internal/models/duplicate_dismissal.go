package models

import "time"

// DuplicateKind names a record type that can appear in a possible-duplicates
// list (GET /leads|contacts|prospects/:id/duplicates).
type DuplicateKind string

const (
	DuplicateKindLead     DuplicateKind = "lead"
	DuplicateKindContact  DuplicateKind = "contact"
	DuplicateKindProspect DuplicateKind = "prospect"
)

// IsValidDuplicateKind reports whether k is one of the three kinds.
func IsValidDuplicateKind(k DuplicateKind) bool {
	switch k {
	case DuplicateKindLead, DuplicateKindContact, DuplicateKindProspect:
		return true
	}
	return false
}

// DuplicateDismissal is a user's "Not a duplicate" for one pair of records:
// neither shows up in the other's possible-duplicates list again. Stored
// once per pair, normalized so (AType, AID) sorts before (BType, BID)
// (NormalizeDuplicatePair), which makes it symmetric and lets the unique
// index catch a repeat. Hard rows: no soft delete, no updates.
type DuplicateDismissal struct {
	ID        uint          `gorm:"primaryKey" json:"id"`
	AType     DuplicateKind `gorm:"type:varchar(16);not null;uniqueIndex:idx_duplicate_dismissal_pair,priority:1;index:idx_duplicate_dismissal_a,priority:1" json:"a_type"`
	AID       uint          `gorm:"not null;uniqueIndex:idx_duplicate_dismissal_pair,priority:2;index:idx_duplicate_dismissal_a,priority:2" json:"a_id"`
	BType     DuplicateKind `gorm:"type:varchar(16);not null;uniqueIndex:idx_duplicate_dismissal_pair,priority:3;index:idx_duplicate_dismissal_b,priority:1" json:"b_type"`
	BID       uint          `gorm:"not null;uniqueIndex:idx_duplicate_dismissal_pair,priority:4;index:idx_duplicate_dismissal_b,priority:2" json:"b_id"`
	CreatedBy uint          `json:"created_by"`
	CreatedAt time.Time     `json:"created_at"`
}

func (DuplicateDismissal) TableName() string { return "duplicate_dismissals" }

// NormalizeDuplicatePair orders a pair so (aType, aID) <= (bType, bID).
func NormalizeDuplicatePair(aType DuplicateKind, aID uint, bType DuplicateKind, bID uint) (DuplicateKind, uint, DuplicateKind, uint) {
	if bType < aType || (bType == aType && bID < aID) {
		return bType, bID, aType, aID
	}
	return aType, aID, bType, bID
}
