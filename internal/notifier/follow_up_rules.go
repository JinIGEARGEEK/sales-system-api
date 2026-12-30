// follow_up_rules.go: the "lead" and "deal_close_date" NotificationRule
// types, the two follow-ups that go wrong quietly: a new Lead nobody calls,
// and a Deal whose close date came and went. Evaluated by checkWorkflowRules
// alongside the others.
package notifier

import (
	"errors"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Lead alert contexts: the owner is told first, the managers later, each
// once per Lead.
const (
	leadContextFirst = "first"
	leadContextLate  = "late"
)

// checkLeadUncontactedRule: Leads still in active work with no Activity
// logged on them (any type, what the Lead page's "first contact" counts)
// between rule.ThresholdDays and models.LeadGraceDays beyond that after they
// were created.
//
//   - "first": a Task for the active owner, like any other rule.
//   - "late", when the rule also goes to managers: a bell notification for
//     every active Sales Manager, models.LeadLateDays after "first", or
//     straight away for a Lead without an active owner.
func checkLeadUncontactedRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var leads []models.Lead
	err := db.Where("created_at <= ? AND created_at > ?",
		now.AddDate(0, 0, -rule.ThresholdDays), now.AddDate(0, 0, -rule.ThresholdDays-models.LeadGraceDays)).
		Where("converted_deal_id IS NULL AND status NOT IN ?", utils.InactiveWorkLeadStages(db)).
		Where("NOT EXISTS (SELECT 1 FROM activities a WHERE a.related_type = ? AND a.related_id = leads.id)", models.RelatedTypeLead).
		Order("id").Find(&leads).Error
	if err != nil {
		log.Printf("notifier: failed to query leads for rule %d: %v", rule.ID, err)
		return
	}

	// The managers have their own, later alert, so "first" goes to the owner
	// alone whatever the rule's recipients.
	ownerRule := rule
	ownerRule.RecipientRole = models.NotificationRecipientOwner

	for _, lead := range leads {
		owner := activeOwner(db, lead.AssignedTo)
		if owner != nil && !alreadyNotified(db, rule.ID, lead.ID, leadContextFirst) {
			fireRule(db, cfg, ownerRule, ruleFiring{
				EntityID: lead.ID, Context: leadContextFirst, OwnerID: &owner.ID,
				Subject: fmt.Sprintf("New lead not contacted: %s", lead.Name),
				Body: fmt.Sprintf(
					"Reminder: nothing has been logged on the following lead since it came in %d+ days ago.\n\nLead: %s\nStatus: %s\n",
					rule.ThresholdDays, lead.Name, lead.Status,
				),
				TaskTitle:    fmt.Sprintf("Contact new lead: %s", lead.Name),
				TaskPriority: models.TaskPriorityHigh,
				RelatedType:  models.RelatedTypeLead, RelatedID: lead.ID,
			}, now)
			continue
		}
		if rule.RecipientRole != models.NotificationRecipientOwnerAndManagers || alreadyNotified(db, rule.ID, lead.ID, leadContextLate) {
			continue
		}
		if owner != nil && !leadAlertIsLate(db, rule.ID, lead.ID, now) {
			continue
		}
		notifyManagersOfLead(db, cfg, rule, lead, owner, now)
	}
}

// leadAlertIsLate reports whether the owner's alert is old enough to bring
// the Lead to the managers.
func leadAlertIsLate(db *gorm.DB, ruleID, leadID uint, now time.Time) bool {
	var first models.NotificationLog
	err := db.Where("rule_id = ? AND entity_id = ? AND context = ?", ruleID, leadID, leadContextFirst).First(&first).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("notifier: failed to query the first alert of lead %d for rule %d: %v", leadID, ruleID, err)
		}
		return false
	}
	return !first.NotifiedAt.After(now.AddDate(0, 0, -models.LeadLateDays))
}

// notifyManagersOfLead writes the "late" firing with one lead_uncontacted
// bell notification per active Sales Manager, in one transaction and at most
// once, as fireRule does. With no active manager nothing is recorded, so it
// still goes out once there is one.
func notifyManagersOfLead(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, lead models.Lead, owner *models.User, now time.Time) {
	var managers []models.User
	if err := db.Where("role = ? AND is_active = ?", models.RoleSalesManager, true).Order("id").Find(&managers).Error; err != nil {
		log.Printf("notifier: failed to query sales managers for rule %d: %v", rule.ID, err)
		return
	}
	if len(managers) == 0 {
		return
	}
	ownerName := ""
	if owner != nil {
		ownerName = owner.FirstName + " " + owner.LastName
	}

	fired := false
	err := db.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.NotificationLog{
			RuleID: rule.ID, EntityID: lead.ID, Context: leadContextLate, NotifiedAt: now, EntityType: rule.EntityType,
		})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		fired = true
		rows := make([]models.Notification, len(managers))
		for i, m := range managers {
			rows[i] = models.Notification{
				UserID: m.ID, Kind: models.NotificationKindLeadUncontacted, LeadID: &lead.ID, Title: lead.Name, Body: ownerName,
			}
		}
		return tx.Create(&rows).Error
	})
	if err != nil {
		log.Printf("notifier: failed to record rule %d firing for lead %d: %v", rule.ID, lead.ID, err)
		return
	}
	if !fired {
		return
	}
	emails := make([]string, len(managers))
	for i, m := range managers {
		emails[i] = m.Email
	}
	ownedBy := ownerName
	if ownedBy == "" {
		ownedBy = "nobody"
	}
	sendRuleNotification(cfg, emails, fmt.Sprintf("Lead still not contacted: %s", lead.Name),
		fmt.Sprintf("Reminder: nothing has been logged on the following lead since it came in.\n\nLead: %s\nOwner: %s\n", lead.Name, ownedBy))
}

// checkDealCloseDateRule: open Deals whose expected_close_date passed
// between rule.ThresholdDays and models.CloseDateGraceDays beyond that ago,
// in server-local calendar days. The context is the date, so a new date that
// passes in turn alerts again.
func checkDealCloseDateRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var deals []models.Deal
	if err := db.Where("status = ? AND expected_close_date IS NOT NULL", models.DealStatusOpen).Order("id").Find(&deals).Error; err != nil {
		log.Printf("notifier: failed to query deals for rule %d: %v", rule.ID, err)
		return
	}
	for _, deal := range deals {
		// A text column (Deal.ExpectedCloseDate), so the window is applied here.
		day, ok := calendar.ParseLocalDay(*deal.ExpectedCloseDate)
		if !ok {
			continue
		}
		daysPast := calendar.DaysUntil(day, calendar.Today(now))
		if daysPast < rule.ThresholdDays || daysPast > rule.ThresholdDays+models.CloseDateGraceDays {
			continue
		}
		context := day.Format("2006-01-02")
		if alreadyNotified(db, rule.ID, deal.ID, context) {
			continue
		}
		fireRule(db, cfg, rule, ruleFiring{
			EntityID: deal.ID, Context: context, OwnerID: deal.AssignedTo,
			Subject: fmt.Sprintf("Close date passed: %s", deal.Title),
			Body: fmt.Sprintf(
				"Reminder: the following deal was expected to close on %s and is still open. Close it or give it a new date.\n\nDeal: %s\nStage: %s\n",
				context, deal.Title, deal.Stage,
			),
			TaskTitle:   fmt.Sprintf("Close date passed %s: %s", context, deal.Title),
			RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID,
		}, now)
	}
}
