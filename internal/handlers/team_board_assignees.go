package handlers

import (
	"encoding/json"
	"slices"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
)

// fillTeamBoardAssignees sets AssigneeIDs on cards (the order they were
// added, [] when none) with one query for the whole page.
func fillTeamBoardAssignees(db *gorm.DB, cards []models.TeamBoardCard) {
	if len(cards) == 0 {
		return
	}
	ids := make([]uint, len(cards))
	for i := range cards {
		ids[i] = cards[i].ID
	}
	var rows []models.TeamBoardCardAssignee
	db.Where("card_id IN ?", ids).Order("id").Find(&rows)
	byCard := map[uint][]uint{}
	for _, r := range rows {
		byCard[r.CardID] = append(byCard[r.CardID], r.UserID)
	}
	for i := range cards {
		cards[i].AssigneeIDs = byCard[cards[i].ID]
		if cards[i].AssigneeIDs == nil {
			cards[i].AssigneeIDs = []uint{}
		}
	}
}

// parseTeamBoardAssigneeKeys works out the assignee list a body asks for.
// ok is false when the body names neither assignee_ids nor assigned_to.
// assignee_ids wins over the legacy assigned_to (id = [id], null = []).
// Errors are keyed by the field the client sent. The list is the wanted
// set in request order, not yet validated against users.
func parseTeamBoardAssigneeKeys(keys bodyFields) (list []uint, errs map[string][]string, ok bool) {
	switch {
	case keys.has("assignee_ids"):
		if isJSONNull(keys["assignee_ids"]) {
			return []uint{}, nil, true
		}
		var in []uint
		if err := json.Unmarshal(keys["assignee_ids"], &in); err != nil {
			return nil, map[string][]string{"assignee_ids": {"invalid"}}, true
		}
		codes := map[string]bool{}
		seen := map[uint]bool{}
		out := make([]uint, 0, len(in))
		for _, id := range in {
			switch {
			case id == 0:
				codes["invalid"] = true
			case seen[id]:
				codes["duplicate"] = true
			default:
				seen[id] = true
				out = append(out, id)
			}
		}
		if len(in) > models.TeamBoardMaxAssignees {
			codes["too_many"] = true
		}
		if len(codes) > 0 {
			var list []string
			for _, c := range []string{"invalid", "too_many", "duplicate"} {
				if codes[c] {
					list = append(list, c)
				}
			}
			return nil, map[string][]string{"assignee_ids": list}, true
		}
		return out, nil, true
	case keys.has("assigned_to"):
		var id *uint
		if err := json.Unmarshal(keys["assigned_to"], &id); err != nil {
			return nil, map[string][]string{"assigned_to": {"invalid"}}, true
		}
		if id == nil {
			return []uint{}, nil, true
		}
		return []uint{*id}, nil, true
	}
	return nil, nil, false
}

// teamBoardAssigneeDiff merges the wanted list into the card's current one:
// kept assignees stay in their original order, new ones follow in request
// order. It returns the final list plus who was added and removed.
func teamBoardAssigneeDiff(current, wanted []uint) (final, added, removed []uint) {
	final, added, removed = []uint{}, []uint{}, []uint{}
	for _, id := range current {
		if slices.Contains(wanted, id) {
			final = append(final, id)
		} else {
			removed = append(removed, id)
		}
	}
	for _, id := range wanted {
		if !slices.Contains(current, id) {
			final = append(final, id)
			added = append(added, id)
		}
	}
	return final, added, removed
}

// firstAssignee is the legacy assigned_to mirror of a list.
func firstAssignee(ids []uint) *uint {
	if len(ids) == 0 {
		return nil
	}
	id := ids[0]
	return &id
}

// writeTeamBoardAssignees stores added/removed in the join table.
func writeTeamBoardAssignees(tx *gorm.DB, cardID uint, added, removed []uint) error {
	if len(removed) > 0 {
		if err := tx.Where("card_id = ? AND user_id IN ?", cardID, removed).Delete(&models.TeamBoardCardAssignee{}).Error; err != nil {
			return err
		}
	}
	for _, id := range added {
		if err := tx.Create(&models.TeamBoardCardAssignee{CardID: cardID, UserID: id}).Error; err != nil {
			return err
		}
	}
	return nil
}

// validateTeamBoardAssignees checks that every id is an active user in
// models.TaskAssigneeRoles. It returns false when one is not.
func validateTeamBoardAssignees(db *gorm.DB, ids []uint) (bool, error) {
	if len(ids) == 0 {
		return true, nil
	}
	var n int64
	if err := db.Model(&models.User{}).
		Where("id IN ? AND is_active = ? AND role IN ?", ids, true, models.TaskAssigneeRoles).
		Count(&n).Error; err != nil {
		return false, err
	}
	return int(n) == len(ids), nil
}

// fillTeamBoardAssigneesOne is fillTeamBoardAssignees for a single card.
func fillTeamBoardAssigneesOne(db *gorm.DB, card *models.TeamBoardCard) {
	one := []models.TeamBoardCard{*card}
	fillTeamBoardAssignees(db, one)
	card.AssigneeIDs = one[0].AssigneeIDs
}
