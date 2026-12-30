// workflow_rules.go: the background checker for Admin-configurable
// NotificationRule rows (FR-CRM-100/101/102). Runs on its own ticker (same
// interval as task_reminders.go's due-task checker, kept as a separate
// goroutine/ticker rather than folded into checkDueTasks so a bug in one
// checker can't stall the other).
package notifier

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const workflowRuleInterval = 15 * time.Minute

// StartWorkflowRuleReminders launches a background goroutine that
// periodically evaluates every active NotificationRule and, for any entity
// that newly matches, creates an in-app Task for its owner (rule.CreateTask)
// and emails the resolved recipients. The Task is the alert that always
// arrives: this company runs without SMTP, where utils.SendMail no-ops. Each
// pass ends by closing the alert Tasks whose reason is gone (alerts.Sweep).
// Stops when ctx is cancelled (see runEvery).
func StartWorkflowRuleReminders(ctx context.Context, db *gorm.DB, cfg *config.Config) {
	runEvery(ctx, "workflow rules", workflowRuleInterval, func() { checkWorkflowRules(db, cfg) })
}

func checkWorkflowRules(db *gorm.DB, cfg *config.Config) {
	var rules []models.NotificationRule
	if err := db.Where("is_active = ?", true).Find(&rules).Error; err != nil {
		log.Printf("notifier: failed to query notification rules: %v", err)
		return
	}
	// One clock reading per tick, passed to every checker (tests pass their own).
	now := time.Now()
	for _, rule := range rules {
		switch rule.EntityType {
		case models.NotificationEntityDeal:
			checkDealIdleRule(db, cfg, rule, now)
		case models.NotificationEntityQuote:
			checkQuoteExpiringRule(db, cfg, rule, now)
		case models.NotificationEntityContract:
			checkContractStuckRule(db, cfg, rule, now)
		case models.NotificationEntityProspect:
			checkProspectStaleRule(db, cfg, rule, now)
		case models.NotificationEntityCompany:
			checkCompanyDormantRule(db, cfg, rule, now)
		case models.NotificationEntityPaymentInstallment:
			checkPaymentInstallmentDueRule(db, cfg, rule, now)
		case models.NotificationEntityCustomerProductRenewal:
			checkCustomerProductRenewalRule(db, cfg, rule, now)
		case models.NotificationEntityContractExpiry:
			checkContractExpiryRule(db, cfg, rule, now)
		case models.NotificationEntityLead:
			checkLeadUncontactedRule(db, cfg, rule, now)
		case models.NotificationEntityDealCloseDate:
			checkDealCloseDateRule(db, cfg, rule, now)
		}
	}
	// Last, so a "due soon" Task goes in the same pass its "overdue" one
	// arrives. Also runs with no active rule: a deactivated rule's Tasks are
	// still on people's lists.
	alerts.Sweep(db, time.Now())
}

// alreadyNotified: the (rule_id, entity_id, context)
// idempotency check shared by every condition type. alreadyNotified is a
// cheap pre-check that skips building a firing; the authoritative dedupe is
// fireRule's conflict-safe insert. See
// models.NotificationLog's doc for why `context` varies by entity type
// (a Deal's current stage, so re-idling in a new stage can re-fire; empty
// for Quote/Contract, which only ever need to fire once per entity).
func alreadyNotified(db *gorm.DB, ruleID, entityID uint, context string) bool {
	var count int64
	db.Model(&models.NotificationLog{}).
		Where("rule_id = ? AND entity_id = ? AND context = ?", ruleID, entityID, context).
		Count(&count)
	return count > 0
}

// activeOwner loads the entity owner if they're an active user, else nil.
// A deactivated rep (someone who left) gets neither the Task nor the email:
// the firing behaves exactly as if the entity had no owner.
func activeOwner(db *gorm.DB, ownerID *uint) *models.User {
	if ownerID == nil {
		return nil
	}
	var owner models.User
	if err := db.Where("id = ? AND is_active = ?", *ownerID, true).First(&owner).Error; err != nil {
		return nil
	}
	return &owner
}

// recipientEmails resolves who to email for a Deal-owned entity (Deal/Quote/
// Contract all ultimately hang off a Deal owner) per the rule's
// RecipientRole. owner is activeOwner's result (nil = none). There's no
// per-rep manager hierarchy in this schema, so "and managers" means every
// active Sales Manager, not one specific manager.
func recipientEmails(db *gorm.DB, owner *models.User, role models.NotificationRecipientRole) []string {
	emails := []string{}
	seen := map[string]bool{}
	add := func(email string) {
		if email != "" && !seen[email] {
			seen[email] = true
			emails = append(emails, email)
		}
	}

	if owner != nil {
		add(owner.Email)
	}

	if role == models.NotificationRecipientOwnerAndManagers {
		var managers []models.User
		if err := db.Where("role = ? AND is_active = ?", models.RoleSalesManager, true).Find(&managers).Error; err == nil {
			for _, m := range managers {
				add(m.Email)
			}
		}
	}

	return emails
}

func sendRuleNotification(cfg *config.Config, emails []string, subject, body string) {
	for _, email := range emails {
		if err := sendMail(cfg, email, subject, body); err != nil {
			log.Printf("notifier: failed to send workflow rule email to %s: %v", email, err)
		}
	}
}

// ruleFiring is one entity a rule matched on this tick: the idempotency key
// (EntityID, Context), who owns it, the email, and the in-app Task.
type ruleFiring struct {
	EntityID uint
	Context  string
	// OwnerID is who the Task is assigned to: the same person the email's
	// "owner" recipient resolves to (for owner_and_managers, only the owner
	// gets a Task; managers see it through the task list / notification log).
	OwnerID *uint

	Subject, Body string

	// TaskTitle defaults to Subject when empty.
	TaskTitle    string
	TaskPriority models.TaskPriority
	RelatedType  models.TaskRelatedType
	RelatedID    uint
}

// fireRule delivers one firing, at most once per (rule, entity, context).
//
// The NotificationLog row is the dedupe key (unique on rule_id, entity_id,
// context). It is inserted first with ON CONFLICT DO NOTHING, in the same
// transaction as the Task, so only the firing that actually writes the log
// row creates a Task: two overlapping ticks (or two API instances) can't
// both create one, and a failed Task insert rolls the log row back so the
// next tick retries. Emails go out after commit, best-effort as before.
//
// The owner is loaded once and only counts while active (activeOwner): a
// deactivated or deleted owner gets no Task and no email, same as an
// unowned entity. When there is then nobody to alert at all (no recipient
// email and no Task assignee) nothing is recorded, so the firing happens
// later once the entity is reassigned to an active rep: the same "skip,
// don't record" the email-only version did. With owner_and_managers the
// managers' emails still count as recipients, so the firing is logged and
// won't produce a Task after a later reassignment.
//
// The Task is due today (end of day, server-local) and is stamped
// NotifiedAt so task_reminders.go doesn't send a second "task due" email
// for an alert the rule email already covered; its in-app task_due
// Notification is written here instead, in the same transaction.
func fireRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, f ruleFiring, now time.Time) {
	owner := activeOwner(db, f.OwnerID)
	emails := recipientEmails(db, owner, rule.RecipientRole)

	var assignee *uint
	if rule.CreateTask && owner != nil {
		assignee = &owner.ID
	}
	if len(emails) == 0 && assignee == nil {
		return
	}

	fired := false
	entry := models.NotificationLog{RuleID: rule.ID, EntityID: f.EntityID, Context: f.Context, NotifiedAt: now, EntityType: rule.EntityType}
	err := db.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&entry)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil // already fired for this key
		}
		fired = true
		if assignee == nil {
			return nil
		}
		local := now.In(time.Local)
		task := models.Task{
			RelatedType: f.RelatedType, RelatedID: f.RelatedID,
			Title: f.TaskTitle, Description: f.Body,
			DueDate:    time.Date(local.Year(), local.Month(), local.Day(), 23, 59, 59, 0, time.Local),
			Status:     models.TaskStatusPending,
			Priority:   f.TaskPriority,
			AssignedTo: assignee,
			NotifiedAt: &now,
			// How internal/alerts finds the reason again, to close the Task
			// once it is gone.
			NotificationLogID: &entry.ID,
		}
		if task.Priority == "" {
			task.Priority = models.TaskPriorityMedium
		}
		if task.Title == "" {
			task.Title = f.Subject
		}
		if err := tx.Create(&task).Error; err != nil {
			return err
		}
		// The owner hears about the new alert Task in-app right away (the
		// bell), standing in for the due reminder NotifiedAt suppresses.
		return tx.Create(&models.Notification{
			UserID: *assignee, Kind: models.NotificationKindTaskDue, TaskID: &task.ID, Title: task.Title,
		}).Error
	})
	if err != nil {
		log.Printf("notifier: failed to record rule %d firing for entity %d: %v", rule.ID, f.EntityID, err)
		return
	}
	if fired {
		sendRuleNotification(cfg, emails, f.Subject, f.Body)
	}
}

// checkDealIdleRule: FR-CRM-100. An open Deal (not yet Won/Lost) on which
// nothing has happened for at least rule.ThresholdDays: counted from the
// latest of its creation, its last "stage_changed" audit entry (deals.go,
// the only writer of that action) and its last Activity, so a Deal the owner
// is working on isn't called idle for staying in one stage.
func checkDealIdleRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var deals []models.Deal
	if err := db.Where("status = ?", models.DealStatusOpen).Find(&deals).Error; err != nil {
		log.Printf("notifier: failed to query deals for rule %d: %v", rule.ID, err)
		return
	}
	lastChangeByDeal, err := latestByID(db.Table("audit_log_entries").
		Select("entity_id AS id, MAX(created_at) AS at").
		Where("entity_type = ? AND action = ?", "deal", "stage_changed").
		Group("entity_id"))
	if err != nil {
		log.Printf("notifier: failed to query stage transitions for rule %d: %v", rule.ID, err)
		return
	}
	lastActivityByDeal, err := latestByID(db.Table("activities").
		Select("related_id AS id, MAX(created_at) AS at").
		Where("related_type = ?", models.RelatedTypeDeal).
		Group("related_id"))
	if err != nil {
		log.Printf("notifier: failed to query deal activities for rule %d: %v", rule.ID, err)
		return
	}
	var logs []models.NotificationLog
	if err := db.Where("rule_id = ?", rule.ID).Find(&logs).Error; err != nil {
		log.Printf("notifier: failed to query earlier firings of rule %d: %v", rule.ID, err)
		return
	}
	firedByDeal := map[uint][]models.NotificationLog{}
	for _, l := range logs {
		firedByDeal[l.EntityID] = append(firedByDeal[l.EntityID], l)
	}

	threshold := time.Duration(rule.ThresholdDays) * 24 * time.Hour
	for _, deal := range deals {
		since := deal.CreatedAt
		if t, ok := lastChangeByDeal[deal.ID]; ok {
			since = t
		}
		lastActivity := lastActivityByDeal[deal.ID]
		if lastActivity.After(since) {
			since = lastActivity
		}
		if now.Sub(since) < threshold {
			continue
		}
		context, fire := dealIdleContext(string(deal.Stage), firedByDeal[deal.ID], lastActivity)
		if !fire {
			continue
		}

		fireRule(db, cfg, rule, ruleFiring{
			EntityID: deal.ID, Context: context, OwnerID: deal.AssignedTo,
			Subject: fmt.Sprintf("Deal idle: %s", deal.Title),
			Body: fmt.Sprintf(
				"Reminder: nothing has happened on the following deal for %d+ days.\n\nDeal: %s\nStage: %s\n",
				rule.ThresholdDays, deal.Title, deal.Stage,
			),
			TaskTitle:   fmt.Sprintf("Deal idle %d days: %s", calendar.LocalDaysBetween(since, now), deal.Title),
			RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID,
		}, now)
	}
}

// latestByID runs a grouped "id, at" query into a map.
func latestByID(query *gorm.DB) (map[uint]time.Time, error) {
	var rows []struct {
		ID uint
		At time.Time
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]time.Time, len(rows))
	for _, row := range rows {
		out[row.ID] = row.At
	}
	return out, nil
}

// dealIdleContext is the NotificationLog context for a Deal idle in stage,
// and whether to fire at all. The first alert in a stage is logged as the
// stage name alone (as every firing was before activities counted). It fires
// again there only after an Activity later than that alert, as
// "<stage>|<activity time>": the same key whichever API instance builds it.
func dealIdleContext(stage string, fired []models.NotificationLog, lastActivity time.Time) (context string, fire bool) {
	firedHere := false
	for _, l := range fired {
		if dealIdleStage(l.Context) != stage {
			continue
		}
		if !lastActivity.After(l.NotifiedAt) {
			return "", false
		}
		firedHere = true
	}
	if !firedHere {
		return stage, true
	}
	return stage + "|" + lastActivity.UTC().Format(time.RFC3339), true
}

// dealIdleStage reads the stage name back out of a dealIdleContext. Only a
// real time is cut off: an Admin may have put a "|" in a stage name.
func dealIdleStage(context string) string {
	i := strings.LastIndex(context, "|")
	if i < 0 {
		return context
	}
	if _, err := time.Parse(time.RFC3339, context[i+1:]); err != nil {
		return context
	}
	return context[:i]
}

// checkQuoteExpiringRule: FR-CRM-101, same definition as the Quotes
// Expiring Soon report (FR-CRM-096): a Sent Quote whose validity_date falls
// within rule.ThresholdDays from now.
func checkQuoteExpiringRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var quotes []models.Quote
	if err := db.Where("status = ?", models.QuoteStatusSent).Find(&quotes).Error; err != nil {
		log.Printf("notifier: failed to query quotes for rule %d: %v", rule.ID, err)
		return
	}

	for _, quote := range quotes {
		validUntil, ok := quote.ExpiresWithin(now, rule.ThresholdDays)
		if !ok {
			continue
		}
		if alreadyNotified(db, rule.ID, quote.ID, "") {
			continue
		}

		var deal models.Deal
		if err := db.First(&deal, quote.DealID).Error; err != nil || deal.Status != models.DealStatusOpen {
			continue // nobody is waiting on a quote once its Deal is closed
		}
		quoteLabel := "Quote"
		if quote.Number != nil {
			quoteLabel = "Quote " + *quote.Number
		}
		fireRule(db, cfg, rule, ruleFiring{
			EntityID: quote.ID, OwnerID: deal.AssignedTo,
			Subject: fmt.Sprintf("Quote expiring soon: %s", deal.Title),
			Body: fmt.Sprintf(
				"Reminder: a quote on the following deal expires within %d days.\n\nDeal: %s\nValidity date: %s\n",
				rule.ThresholdDays, deal.Title, validUntil.Format("2006-01-02"),
			),
			TaskTitle:   fmt.Sprintf("%s expires %s: %s", quoteLabel, validUntil.Format("2006-01-02"), deal.Title),
			RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID,
		}, now)
	}
}

// checkContractStuckRule: FR-CRM-101, same definition as the Contracts
// Stuck report (FR-CRM-097): a Draft/Sent Contract unsigned for at least
// rule.ThresholdDays since creation.
func checkContractStuckRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var contracts []models.Contract
	if err := db.Where("status IN ?", []models.ContractStatus{models.ContractStatusDraft, models.ContractStatusSent}).
		Find(&contracts).Error; err != nil {
		log.Printf("notifier: failed to query contracts for rule %d: %v", rule.ID, err)
		return
	}

	threshold := time.Duration(rule.ThresholdDays) * 24 * time.Hour
	for _, contract := range contracts {
		if now.Sub(contract.CreatedAt) < threshold {
			continue
		}
		if alreadyNotified(db, rule.ID, contract.ID, "") {
			continue
		}

		var deal models.Deal
		if err := db.First(&deal, contract.DealID).Error; err != nil || deal.Status == models.DealStatusLost {
			continue
		}
		fireRule(db, cfg, rule, ruleFiring{
			EntityID: contract.ID, OwnerID: deal.AssignedTo,
			Subject: fmt.Sprintf("Contract unsigned: %s", deal.Title),
			Body: fmt.Sprintf(
				"Reminder: a contract on the following deal has been unsigned for %d+ days.\n\nDeal: %s\nStatus: %s\n",
				rule.ThresholdDays, deal.Title, contract.Status,
			),
			TaskTitle:   fmt.Sprintf("Contract unsigned %d days: %s", calendar.LocalDaysBetween(contract.CreatedAt, now), deal.Title),
			RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID,
		}, now)
	}
}

// Installment alert contexts: the rule fires once per installment per
// state, so the "due soon" reminder doesn't use up the dedupe key and
// swallow the later, higher-priority "overdue" one.
const (
	installmentContextDueSoon = alerts.InstallmentDueSoon
	installmentContextOverdue = alerts.InstallmentOverdue
)

// installmentAlertContext is the NotificationLog context for an unpaid
// installment's current status.
func installmentAlertContext(status string) string {
	if status == utils.InstallmentStatusOverdue {
		return installmentContextOverdue
	}
	return installmentContextDueSoon
}

// checkPaymentInstallmentDueRule: fires for each non-fully-paid
// PaymentInstallment whose due date falls within rule.ThresholdDays from now
// (covers both "coming due soon" and "already overdue" in one condition;
// see NotificationRule's own doc comment): at most once while it's due soon
// and once more when it becomes overdue (installmentAlertContext). Status is derived the same way
// the Payment Schedule UI and the Outstanding Balance report do
// (utils.ComputeInstallmentStatusesFromPayments), grouped by Deal since the waterfall
// allocation needs each Deal's own running total-paid.
func checkPaymentInstallmentDueRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var installments []models.PaymentInstallment
	if err := db.Find(&installments).Error; err != nil {
		log.Printf("notifier: failed to query payment installments for rule %d: %v", rule.ID, err)
		return
	}
	if len(installments) == 0 {
		return
	}

	byDeal := make(map[uint][]models.PaymentInstallment)
	dealIDs := make([]uint, 0, len(installments))
	for _, inst := range installments {
		if _, seen := byDeal[inst.DealID]; !seen {
			dealIDs = append(dealIDs, inst.DealID)
		}
		byDeal[inst.DealID] = append(byDeal[inst.DealID], inst)
	}

	// One grouped query for every Deal's total paid at once, instead of a
	// separate `SUM(amount) WHERE deal_id = ?` per Deal inside the loop
	// below, same batching reasoning as reports.go's
	// applyOutstandingBalanceAging, just for Payments instead of
	// Installments. This runs on a 15-minute ticker rather than a live
	// request, so the previous per-Deal query wasn't urgent, but there's no
	// reason to pay for it once it's this easy to avoid.
	//
	// Loads the Payment rows (not just a SUM) since installment_id links and
	// WHT both affect allocation (utils.ComputeInstallmentStatusesFromPayments).
	var payments []models.Payment
	if err := db.Where("deal_id IN ?", dealIDs).Find(&payments).Error; err != nil {
		log.Printf("notifier: failed to query payments for rule %d: %v", rule.ID, err)
		return
	}
	paymentsByDeal := make(map[uint][]models.Payment, len(dealIDs))
	for _, p := range payments {
		paymentsByDeal[p.DealID] = append(paymentsByDeal[p.DealID], p)
	}

	cutoff := now.Add(time.Duration(rule.ThresholdDays) * 24 * time.Hour)

	for dealID, dealInstallments := range byDeal {
		var deal *models.Deal
		// Statuses come back in due-date order, so position = installment number.
		for i, s := range utils.ComputeInstallmentStatusesFromPayments(dealInstallments, paymentsByDeal[dealID], now) {
			if s.Status == utils.InstallmentStatusPaid {
				continue
			}
			if s.Installment.DueDate.After(cutoff) {
				continue
			}
			context := installmentAlertContext(s.Status)
			if alreadyNotified(db, rule.ID, s.Installment.ID, context) {
				continue
			}

			if deal == nil {
				var d models.Deal
				if err := db.First(&d, dealID).Error; err != nil {
					break
				}
				deal = &d
			}
			if deal.Status == models.DealStatusLost {
				break // that money isn't coming
			}
			title := fmt.Sprintf("Payment due %s: %s (installment %d)", s.Installment.DueDate.Format("2006-01-02"), deal.Title, i+1)
			priority := models.TaskPriorityMedium
			if s.Status == utils.InstallmentStatusOverdue {
				title = fmt.Sprintf("Overdue payment: %s (installment %d)", deal.Title, i+1)
				priority = models.TaskPriorityHigh
			}
			fireRule(db, cfg, rule, ruleFiring{
				EntityID: s.Installment.ID, Context: context, OwnerID: deal.AssignedTo,
				Subject: fmt.Sprintf("Payment installment due: %s", deal.Title),
				Body: fmt.Sprintf(
					"Reminder: a payment installment on the following deal is %s.\n\nDeal: %s\nAmount: %.2f\nDue date: %s\n",
					s.Status, deal.Title, s.Installment.Amount, s.Installment.DueDate.Format("2006-01-02"),
				),
				TaskTitle: title, TaskPriority: priority,
				RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID,
			}, now)
		}
	}
}

// checkProspectStaleRule: FR-CRM-107. A Prospect still
// actively being worked (status not yet Converted/Disqualified) that has
// gone at least rule.ThresholdDays with no update. Uses UpdatedAt rather
// than a stage-transition audit lookup like checkDealIdleRule, since
// Prospect.Status changes aren't separately audited the way Deal.Stage is:
// UpdatedAt is the closest available "last touched" signal (any field edit
// bumps it, not just a status change).
//
// The "disqualified" exclusion resolves the ProspectStage flagged
// IsDisqualifiedStage, since stages are Admin-renamable, falling back to the
// literal name if no row is flagged (like utils.LookupStageFlags).
// "Converted" stays a literal check; it's never a ProspectStage row.
func checkProspectStaleRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	disqualifiedStageName := string(models.ProspectStatusDisqualified)
	var disqualifiedStage models.ProspectStage
	if err := db.Where("is_disqualified_stage = ?", true).First(&disqualifiedStage).Error; err == nil {
		disqualifiedStageName = disqualifiedStage.Name
	}

	var prospects []models.Prospect
	if err := db.Where("status NOT IN ?", []string{string(models.ProspectStatusConverted), disqualifiedStageName}).
		Find(&prospects).Error; err != nil {
		log.Printf("notifier: failed to query prospects for rule %d: %v", rule.ID, err)
		return
	}

	threshold := time.Duration(rule.ThresholdDays) * 24 * time.Hour
	for _, prospect := range prospects {
		if now.Sub(prospect.UpdatedAt) < threshold {
			continue
		}

		// context = current status, same reasoning as checkDealIdleRule's
		// stage context: re-idling after a status change (e.g. New ->
		// Engaging, then stuck again) can re-fire instead of being
		// permanently suppressed by one earlier notification.
		context := string(prospect.Status)
		if alreadyNotified(db, rule.ID, prospect.ID, context) {
			continue
		}

		fireRule(db, cfg, rule, ruleFiring{
			EntityID: prospect.ID, Context: context, OwnerID: prospect.AssignedTo,
			Subject: fmt.Sprintf("Potential Customer stale: %s", prospect.Name),
			Body: fmt.Sprintf(
				"Reminder: the following potential customer has had no updates in %d+ days.\n\nPotential Customer: %s\nStatus: %s\n",
				rule.ThresholdDays, prospect.Name, prospect.Status,
			),
			TaskTitle:   fmt.Sprintf("Potential Customer stale %d days: %s", calendar.LocalDaysBetween(prospect.UpdatedAt, now), prospect.Name),
			RelatedType: models.RelatedTypeProspect, RelatedID: prospect.ID,
		}, now)
	}
}

// companyDormantTiers are this rule's own fixed 60/90/120-day escalation
// boundaries (independent of the dashboard's upsell_min_stale_days). Unlike
// the other rules it re-fires as a Company gets progressively more stale;
// rule.ThresholdDays is the floor below which nothing fires at all.
var companyDormantTiers = []int{60, 90, 120}

// checkCompanyDormantRule: dormant-customer / upsell-targeting feature. An
// active Company with no Activity logged directly against it (related_type =
// "company", same company-scoped-only definition as
// internal/handlers/company_activity.go's withLastActivityAt: deliberately
// NOT rolled up from that Company's Deals/Contacts) for at least
// rule.ThresholdDays. The LEFT JOIN subquery below duplicates that handler's
// SQL rather than importing it, mirroring how checkDealIdleRule already
// builds its own raw audit_log_entries query instead of reaching into the
// handlers package; this notifier package stays self-contained.
//
// Idempotency context is the coarse stale tier ("60"/"90"/"120", whichever
// boundary the Company just crossed) rather than a fixed value, so escalating
// into a worse tier can re-fire even though an earlier, milder tier already
// logged a notification, same reasoning as checkDealIdleRule's stage-as-
// context. A Company with no Activity at all is always treated as the most
// stale tier (120).
func checkCompanyDormantRule(db *gorm.DB, cfg *config.Config, rule models.NotificationRule, now time.Time) {
	var rows []struct {
		ID             uint
		Name           string
		LastActivityAt *time.Time
	}
	// db.Table skips GORM's soft-delete scope, so deleted Companies (including
	// merged-away duplicates) are excluded by hand.
	if err := db.Table("companies").
		Select("companies.id, companies.name, last_company_activity.last_activity_at as last_activity_at").
		Joins("LEFT JOIN (SELECT related_id, MAX(created_at) as last_activity_at FROM activities WHERE related_type = ? GROUP BY related_id) as last_company_activity ON last_company_activity.related_id = companies.id", models.RelatedTypeCompany).
		Where("companies.status = ? AND companies.deleted_at IS NULL", models.StatusActive).
		Scan(&rows).Error; err != nil {
		log.Printf("notifier: failed to query companies for rule %d: %v", rule.ID, err)
		return
	}

	for _, row := range rows {
		var daysSince int
		if row.LastActivityAt == nil {
			daysSince = companyDormantTiers[len(companyDormantTiers)-1]
		} else {
			daysSince = int(now.Sub(*row.LastActivityAt).Hours() / 24)
		}
		if daysSince < rule.ThresholdDays {
			continue
		}

		// The tier just crossed: the largest boundary daysSince has reached,
		// falling back to the smallest if it hasn't reached any (still ≥
		// rule.ThresholdDays, which may be below companyDormantTiers[0]).
		tier := companyDormantTiers[0]
		for _, t := range companyDormantTiers {
			if daysSince >= t {
				tier = t
			}
		}
		context := fmt.Sprintf("%d", tier)
		if alreadyNotified(db, rule.ID, row.ID, context) {
			continue
		}

		// ownerID resolves to the company's most-recent Deal's AssignedTo, nil
		// if the Company has no Deals at all: recipientEmails' existing
		// nil-ownerID behavior (only adds an owner email when ownerID != nil)
		// already gives the desired "falls back to whatever RecipientRole
		// broadcasts to" behavior with no special-casing needed here.
		var ownerID *uint
		var mostRecentDeal models.Deal
		if err := db.Where("company_id = ?", row.ID).Order("created_at DESC").First(&mostRecentDeal).Error; err == nil {
			ownerID = mostRecentDeal.AssignedTo
		}

		fireRule(db, cfg, rule, ruleFiring{
			EntityID: row.ID, Context: context, OwnerID: ownerID,
			Subject: fmt.Sprintf("Company gone quiet: %s", row.Name),
			Body: fmt.Sprintf(
				"Reminder: the following company has had no logged activity in %d+ days and is a possible upsell/renewal target worth reaching out to.\n\nCompany: %s\n",
				tier, row.Name,
			),
			TaskTitle:   fmt.Sprintf("Company quiet %d+ days: %s", tier, row.Name),
			RelatedType: models.RelatedTypeCompany, RelatedID: row.ID,
		}, now)
	}
}
