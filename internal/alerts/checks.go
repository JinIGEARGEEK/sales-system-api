package alerts

import (
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// checker loads what one entity type's alerts depend on, in a fixed number
// of queries, and returns the test for "this alert's reason is gone".
type checker func(db *gorm.DB, open []alert, now time.Time) (func(alert) bool, error)

// checkers has one entry per models.ValidNotificationEntityTypes. Each is
// the reverse of that type's rule in internal/notifier: change them together,
// or a rule creates Tasks that close at once.
var checkers = map[models.NotificationEntityType]checker{
	models.NotificationEntityDeal:                   checkDealIdle,
	models.NotificationEntityDealCloseDate:          checkDealCloseDate,
	models.NotificationEntityQuote:                  checkQuoteExpiring,
	models.NotificationEntityContract:               checkContractUnsigned,
	models.NotificationEntityContractExpiry:         checkContractExpiry,
	models.NotificationEntityPaymentInstallment:     checkInstallmentDue,
	models.NotificationEntityProspect:               checkProspectStale,
	models.NotificationEntityLead:                   checkLeadUncontacted,
	models.NotificationEntityCompany:                checkCompanyDormant,
	models.NotificationEntityCustomerProductRenewal: checkProductRenewal,
}

// Installment alert contexts, shared with the rule that writes them.
const (
	InstallmentDueSoon = "due_soon"
	InstallmentOverdue = "overdue"
)

func relatedIDs(open []alert) []uint {
	return distinct(open, func(a alert) uint { return a.RelatedID })
}

func entityIDs(open []alert) []uint {
	return distinct(open, func(a alert) uint { return a.EntityID })
}

func distinct(open []alert, id func(alert) uint) []uint {
	seen := map[uint]bool{}
	ids := make([]uint, 0, len(open))
	for _, a := range open {
		if v := id(a); !seen[v] {
			seen[v] = true
			ids = append(ids, v)
		}
	}
	return ids
}

// load returns the records with these ids by id. A deleted one is absent.
func load[T any](db *gorm.DB, ids []uint, id func(T) uint) (map[uint]T, error) {
	var rows []T
	if err := db.Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]T, len(rows))
	for _, row := range rows {
		out[id(row)] = row
	}
	return out, nil
}

func loadDeals(db *gorm.DB, open []alert) (map[uint]models.Deal, error) {
	return load(db, relatedIDs(open), func(d models.Deal) uint { return d.ID })
}

func isOpenDeal(d models.Deal, ok bool) bool {
	return ok && d.Status == models.DealStatusOpen
}

func isLostOrDeleted(d models.Deal, ok bool) bool {
	return !ok || d.Status == models.DealStatusLost
}

// What loadLastActivity takes the latest of, per activity.
const (
	// activityDate is the day it happened, which can be backdated.
	activityDate = "created_at"
	// activityLoggedAt is when it was written down: a call logged today for
	// last week still answers today's alert. An edited one counts by its
	// date only, since the edit moved updated_at. Not for a Company, whose
	// merge bumps updated_at on every activity it moves.
	activityLoggedAt = "CASE WHEN edited_at IS NULL THEN GREATEST(created_at, updated_at) ELSE created_at END"
)

func loadLastActivity(db *gorm.DB, relatedType models.ActivityRelatedType, ids []uint, when string) (map[uint]time.Time, error) {
	var rows []struct {
		RelatedID uint
		LastAt    time.Time
	}
	err := db.Model(&models.Activity{}).
		Select("related_id, MAX("+when+") AS last_at").
		Where("related_type = ? AND related_id IN ?", relatedType, ids).
		Group("related_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uint]time.Time, len(rows))
	for _, row := range rows {
		out[row.RelatedID] = row.LastAt
	}
	return out, nil
}

// checkDealIdle: the Deal is closed or deleted, changed stage, or has an
// activity since. stage_entered_at rather than the stage name in the
// context, so renaming a stage doesn't count as a move.
func checkDealIdle(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	activities, err := loadLastActivity(db, models.RelatedTypeDeal, relatedIDs(open), activityLoggedAt)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		deal, ok := deals[a.RelatedID]
		if !isOpenDeal(deal, ok) {
			return true
		}
		moved := deal.StageEnteredAt != nil && deal.StageEnteredAt.After(a.NotifiedAt)
		return moved || activities[a.RelatedID].After(a.NotifiedAt)
	}, nil
}

// checkDealCloseDate: the Deal is closed or deleted, or its expected close
// date is no longer the one the alert was about.
func checkDealCloseDate(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		deal, ok := deals[a.RelatedID]
		if !isOpenDeal(deal, ok) || deal.ExpectedCloseDate == nil {
			return true
		}
		day, ok := calendar.ParseLocalDay(*deal.ExpectedCloseDate)
		return !ok || !sameDay(day, a.Context)
	}, nil
}

// checkQuoteExpiring: the quote is no longer Sent or was deleted, its Deal is
// closed, or its validity date moved out past the window. One that has
// simply expired still needs an answer, so its Task stays open.
func checkQuoteExpiring(db *gorm.DB, open []alert, now time.Time) (func(alert) bool, error) {
	quotes, err := load(db, entityIDs(open), func(q models.Quote) uint { return q.ID })
	if err != nil {
		return nil, err
	}
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		quote, ok := quotes[a.EntityID]
		if !ok || quote.Status != models.QuoteStatusSent {
			return true
		}
		if deal, ok := deals[a.RelatedID]; !isOpenDeal(deal, ok) {
			return true
		}
		validUntil, ok := quote.ValidityDay()
		return !ok || validUntil.After(calendar.Today(now).AddDate(0, 0, a.ThresholdDays))
	}, nil
}

// checkContractUnsigned: the contract was signed or deleted, or its Deal was
// lost.
func checkContractUnsigned(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	contracts, err := load(db, entityIDs(open), func(ct models.Contract) uint { return ct.ID })
	if err != nil {
		return nil, err
	}
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		contract, ok := contracts[a.EntityID]
		if !ok || (contract.Status != models.ContractStatusDraft && contract.Status != models.ContractStatusSent) {
			return true
		}
		deal, ok := deals[a.RelatedID]
		return isLostOrDeleted(deal, ok)
	}, nil
}

// checkContractExpiry: the end date changed, or the contract or its Deal was
// deleted.
func checkContractExpiry(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	contracts, err := load(db, entityIDs(open), func(ct models.Contract) uint { return ct.ID })
	if err != nil {
		return nil, err
	}
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		contract, ok := contracts[a.EntityID]
		if !ok || contract.EndDate == nil || !sameDay(*contract.EndDate, a.Context) {
			return true
		}
		_, ok = deals[a.RelatedID]
		return !ok
	}, nil
}

// checkInstallmentDue: the installment is paid or deleted, its Deal was lost,
// or its due date moved out past the window. A "due soon" Task also goes once
// the "overdue" one has taken over from it.
func checkInstallmentDue(db *gorm.DB, open []alert, now time.Time) (func(alert) bool, error) {
	dealIDs := relatedIDs(open)
	deals, err := loadDeals(db, open)
	if err != nil {
		return nil, err
	}
	// Whether an installment is paid depends on all of its Deal's money
	// (utils.ComputeInstallmentStatusesFromPayments), so load per Deal.
	var installments []models.PaymentInstallment
	if err := db.Where("deal_id IN ?", dealIDs).Find(&installments).Error; err != nil {
		return nil, err
	}
	var payments []models.Payment
	if err := db.Where("deal_id IN ?", dealIDs).Find(&payments).Error; err != nil {
		return nil, err
	}
	installmentsByDeal := map[uint][]models.PaymentInstallment{}
	for _, inst := range installments {
		installmentsByDeal[inst.DealID] = append(installmentsByDeal[inst.DealID], inst)
	}
	paymentsByDeal := map[uint][]models.Payment{}
	for _, p := range payments {
		paymentsByDeal[p.DealID] = append(paymentsByDeal[p.DealID], p)
	}
	statuses := map[uint]utils.InstallmentStatus{}
	for dealID, group := range installmentsByDeal {
		for _, s := range utils.ComputeInstallmentStatusesFromPayments(group, paymentsByDeal[dealID], now) {
			statuses[s.Installment.ID] = s
		}
	}

	type firing struct{ RuleID, EntityID uint }
	var overdue []firing
	err = db.Table("notification_logs l").Select("l.rule_id, l.entity_id").
		Where("l.context = ? AND l.entity_type = ? AND l.entity_id IN ?",
			InstallmentOverdue, models.NotificationEntityPaymentInstallment, entityIDs(open)).
		// Only one that made a Task: a due soon Task is not dropped for an
		// overdue alert that nobody has on their list.
		Where("EXISTS (SELECT 1 FROM tasks t WHERE t.notification_log_id = l.id)").
		Scan(&overdue).Error
	if err != nil {
		return nil, err
	}
	overdueFired := make(map[firing]bool, len(overdue))
	for _, f := range overdue {
		overdueFired[f] = true
	}

	return func(a alert) bool {
		if deal, ok := deals[a.RelatedID]; isLostOrDeleted(deal, ok) {
			return true
		}
		s, ok := statuses[a.EntityID]
		if !ok || s.Status == utils.InstallmentStatusPaid {
			return true
		}
		if s.Installment.DueDate.After(now.Add(time.Duration(a.ThresholdDays) * 24 * time.Hour)) {
			return true
		}
		return a.Context == InstallmentDueSoon && overdueFired[firing{a.RuleID, a.EntityID}]
	}, nil
}

// checkProspectStale: the Potential Customer was touched (its status, any
// other field, or an activity) or deleted.
func checkProspectStale(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	prospects, err := load(db, relatedIDs(open), func(p models.Prospect) uint { return p.ID })
	if err != nil {
		return nil, err
	}
	activities, err := loadLastActivity(db, models.RelatedTypeProspect, relatedIDs(open), activityLoggedAt)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		prospect, ok := prospects[a.RelatedID]
		return !ok || prospect.UpdatedAt.After(a.NotifiedAt) || activities[a.RelatedID].After(a.NotifiedAt)
	}, nil
}

// checkLeadUncontacted: something was logged on the Lead, or it was
// converted, deleted or moved out of active work.
func checkLeadUncontacted(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	leads, err := load(db, relatedIDs(open), func(l models.Lead) uint { return l.ID })
	if err != nil {
		return nil, err
	}
	activities, err := loadLastActivity(db, models.RelatedTypeLead, relatedIDs(open), activityDate)
	if err != nil {
		return nil, err
	}
	inactive := map[models.LeadStatus]bool{}
	for _, status := range utils.InactiveWorkLeadStages(db) {
		inactive[status] = true
	}
	return func(a alert) bool {
		lead, ok := leads[a.RelatedID]
		if !ok || lead.ConvertedDealID != nil || inactive[lead.Status] {
			return true
		}
		_, contacted := activities[a.RelatedID]
		return contacted
	}, nil
}

// checkCompanyDormant: the Company was contacted since, was archived or
// was deleted. When the rule fired there was no activity dated in the
// threshold days before it, so one in there now was logged later (backdated,
// "contacted last Tuesday") or came with a merged Company.
func checkCompanyDormant(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	companies, err := load(db, relatedIDs(open), func(co models.Company) uint { return co.ID })
	if err != nil {
		return nil, err
	}
	activities, err := loadLastActivity(db, models.RelatedTypeCompany, relatedIDs(open), activityDate)
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		company, ok := companies[a.RelatedID]
		quietSince := a.NotifiedAt.AddDate(0, 0, -a.ThresholdDays)
		return !ok || company.Status != models.StatusActive || activities[a.RelatedID].After(quietSince)
	}, nil
}

// checkProductRenewal: the product is no longer Active, was removed, or
// renews on another date now (renewing rolls the date forward).
func checkProductRenewal(db *gorm.DB, open []alert, _ time.Time) (func(alert) bool, error) {
	products, err := load(db, entityIDs(open), func(cp models.CustomerProduct) uint { return cp.ID })
	if err != nil {
		return nil, err
	}
	companies, err := load(db, relatedIDs(open), func(co models.Company) uint { return co.ID })
	if err != nil {
		return nil, err
	}
	return func(a alert) bool {
		product, ok := products[a.EntityID]
		if !ok || product.Status != models.CustomerProductActive ||
			product.RenewalDate == nil || !sameDay(*product.RenewalDate, a.Context) {
			return true
		}
		_, ok = companies[a.RelatedID]
		return !ok
	}, nil
}

// sameDay compares a date value with a date-driven rule's log context.
func sameDay(date time.Time, context string) bool {
	return calendar.Day(date).Format("2006-01-02") == context
}
