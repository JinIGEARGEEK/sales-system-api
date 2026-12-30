package alerts_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

const day = 24 * time.Hour

// env is one test's records: a Company with an open Deal, owned by owner.
type env struct {
	t       *testing.T
	db      *gorm.DB
	now     time.Time
	owner   *models.User
	company *models.Company
	deal    *models.Deal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	_, db := testutil.App(t)
	return (&env{db: db, owner: testutil.CreateUser(t, db, models.RoleSalesRep)}).fresh(t)
}

// fresh is an env for a subtest: records of its own in the same database,
// which is much faster than emptying it again.
func (e *env) fresh(t *testing.T) *env {
	t.Helper()
	e = &env{t: t, db: e.db, now: time.Now(), owner: e.owner}
	e.company = &models.Company{Name: "Quiet Co", Status: models.StatusActive}
	e.create(e.company)
	contact := &models.Contact{CompanyID: e.company.ID, Name: "Jane", Status: models.StatusActive}
	e.create(contact)
	e.deal = &models.Deal{CompanyID: e.company.ID, ContactID: contact.ID, Title: "Website", Value: 1000,
		Stage: models.DealStageLead, Status: models.DealStatusOpen, AssignedTo: &e.owner.ID}
	e.create(e.deal)
	e.age(e.deal, "stage_entered_at", 40*day)
	return e
}

func (e *env) create(row interface{}) {
	e.t.Helper()
	require.NoError(e.t, e.db.Create(row).Error)
}

// set writes columns without touching updated_at.
func (e *env) set(row interface{}, column string, value interface{}) {
	e.t.Helper()
	require.NoError(e.t, e.db.Model(row).UpdateColumn(column, value).Error)
}

func (e *env) age(row interface{}, column string, by time.Duration) {
	e.t.Helper()
	e.set(row, column, e.now.Add(-by))
}

// alert is what a rule firing `ago` leaves behind: the log row, the owner's
// Task and its bell notification.
func (e *env) alert(entity models.NotificationEntityType, threshold int, entityID uint, context string, related models.TaskRelatedType, relatedID uint, ago time.Duration) *models.Task {
	e.t.Helper()
	var rule models.NotificationRule
	err := e.db.Where("entity_type = ?", entity).First(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		rule = models.NotificationRule{Name: string(entity), EntityType: entity, ThresholdDays: threshold,
			RecipientRole: models.NotificationRecipientOwner, IsActive: true, CreateTask: true}
		e.create(&rule)
	} else {
		require.NoError(e.t, err)
	}
	at := e.now.Add(-ago)
	entry := &models.NotificationLog{RuleID: rule.ID, EntityID: entityID, Context: context, NotifiedAt: at, EntityType: entity}
	e.create(entry)
	task := &models.Task{RelatedType: related, RelatedID: relatedID, Title: string(entity), DueDate: at,
		Status: models.TaskStatusPending, AssignedTo: &e.owner.ID, NotifiedAt: &at, NotificationLogID: &entry.ID}
	e.create(task)
	e.create(&models.Notification{UserID: e.owner.ID, Kind: models.NotificationKindTaskDue, TaskID: &task.ID, Title: task.Title})
	return task
}

func (e *env) dealAlert(entity models.NotificationEntityType, threshold int, entityID uint, context string) *models.Task {
	e.t.Helper()
	return e.alert(entity, threshold, entityID, context, models.RelatedTypeDeal, e.deal.ID, day)
}

func (e *env) activity(related models.ActivityRelatedType, id uint, ago time.Duration) *models.Activity {
	e.t.Helper()
	a := &models.Activity{Type: models.ActivityTypeCall, RelatedType: related, RelatedID: id, CreatedByID: e.owner.ID}
	a.CreatedAt = e.now.Add(-ago)
	e.create(a)
	return a
}

func (e *env) task(id uint) models.Task {
	e.t.Helper()
	var task models.Task
	require.NoError(e.t, e.db.First(&task, id).Error)
	return task
}

func (e *env) assertOpen(task *models.Task, why string) {
	e.t.Helper()
	alerts.Sweep(e.db, e.now)
	got := e.task(task.ID)
	assert.Equal(e.t, models.TaskStatusPending, got.Status, why)
	assert.Nil(e.t, got.AutoClosedAt, why)
}

func (e *env) assertCloses(task *models.Task, why string) {
	e.t.Helper()
	alerts.Sweep(e.db, e.now)
	got := e.task(task.ID)
	assert.Equal(e.t, models.TaskStatusDone, got.Status, why)
	assert.NotNil(e.t, got.AutoClosedAt, why)
}

func dateStr(t time.Time) string { return t.Format("2006-01-02") }

func dateCol(t time.Time) *time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return &d
}

func TestEveryEntityTypeHasAChecker(t *testing.T) {
	for _, entity := range models.ValidNotificationEntityTypes {
		assert.True(t, alerts.HasChecker(entity), entity)
	}
}

func TestSweep_DealIdle(t *testing.T) {
	base := newEnv(t)
	alert := func(e *env) *models.Task {
		return e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, string(e.deal.Stage))
	}
	t.Run("stays open while nothing happens", func(t *testing.T) {
		e := base.fresh(t)
		old := e.activity(models.RelatedTypeDeal, e.deal.ID, 20*day)
		e.age(old, "updated_at", 20*day)
		task := alert(e)
		e.assertOpen(task, "an activity from before the alert")
		e.set(e.deal, "title", "Renamed")
		e.set(old, "edited_at", e.now)
		e.set(old, "updated_at", e.now)
		e.assertOpen(task, "editing an old activity isn't a new one")
	})
	t.Run("stage renamed", func(t *testing.T) {
		e := base.fresh(t)
		task := alert(e)
		e.set(e.deal, "stage", "Discovery")
		e.assertOpen(task, "a renamed stage isn't a move")
	})
	for name, change := range map[string]func(e *env){
		"activity since":           func(e *env) { e.activity(models.RelatedTypeDeal, e.deal.ID, time.Hour) },
		"backdated activity since": func(e *env) { e.activity(models.RelatedTypeDeal, e.deal.ID, 5*day) },
		"stage changed":            func(e *env) { e.age(e.deal, "stage_entered_at", time.Hour) },
		"won":                      func(e *env) { e.set(e.deal, "status", models.DealStatusWon) },
		"lost":                     func(e *env) { e.set(e.deal, "status", models.DealStatusLost) },
		"deleted":                  func(e *env) { require.NoError(e.t, e.db.Delete(e.deal).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			task := alert(e)
			change(e)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_DealCloseDate(t *testing.T) {
	base := newEnv(t)
	past := time.Now().AddDate(0, 0, -3)
	alert := func(e *env) *models.Task {
		e.set(e.deal, "expected_close_date", dateStr(past))
		return e.dealAlert(models.NotificationEntityDealCloseDate, 1, e.deal.ID, dateStr(past))
	}
	t.Run("stays open for the same date", func(t *testing.T) {
		e := base.fresh(t)
		task := alert(e)
		e.activity(models.RelatedTypeDeal, e.deal.ID, 0)
		e.assertOpen(task, "a call doesn't settle a passed close date")
		// The same local day as the frontend sends it, a UTC timestamp.
		midnight := time.Date(past.Year(), past.Month(), past.Day(), 0, 0, 0, 0, time.Local)
		e.set(e.deal, "expected_close_date", midnight.UTC().Format("2006-01-02T15:04:05.000Z"))
		e.assertOpen(task, "the same day in another spelling")
	})
	for name, change := range map[string]func(e *env){
		"moved":   func(e *env) { e.set(e.deal, "expected_close_date", dateStr(e.now.AddDate(0, 0, 10))) },
		"cleared": func(e *env) { e.set(e.deal, "expected_close_date", nil) },
		"closed":  func(e *env) { e.set(e.deal, "status", models.DealStatusWon) },
		"deleted": func(e *env) { require.NoError(e.t, e.db.Delete(e.deal).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			task := alert(e)
			change(e)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_QuoteExpiring(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.Quote, *models.Task) {
		until := dateStr(e.now.AddDate(0, 0, 3))
		quote := &models.Quote{DealID: e.deal.ID, Status: models.QuoteStatusSent, ValidityDate: &until}
		e.create(quote)
		return quote, e.dealAlert(models.NotificationEntityQuote, 7, quote.ID, "")
	}
	t.Run("stays open until answered", func(t *testing.T) {
		e := base.fresh(t)
		quote, task := seed(e)
		e.assertOpen(task, "still expiring")
		e.set(quote, "validity_date", dateStr(e.now.AddDate(0, 0, -2)))
		e.assertOpen(task, "an expired quote still needs an answer")
	})
	for name, change := range map[string]func(e *env, q *models.Quote){
		"accepted":      func(e *env, q *models.Quote) { e.set(q, "status", models.QuoteStatusAccepted) },
		"back to draft": func(e *env, q *models.Quote) { e.set(q, "status", models.QuoteStatusDraft) },
		"deleted":       func(e *env, q *models.Quote) { require.NoError(e.t, e.db.Delete(q).Error) },
		"extended":      func(e *env, q *models.Quote) { e.set(q, "validity_date", dateStr(e.now.AddDate(0, 0, 30))) },
		"deal closed":   func(e *env, _ *models.Quote) { e.set(e.deal, "status", models.DealStatusLost) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			quote, task := seed(e)
			change(e, quote)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_ContractUnsigned(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.Contract, *models.Task) {
		contract := &models.Contract{DealID: e.deal.ID, Status: models.ContractStatusDraft}
		e.create(contract)
		return contract, e.dealAlert(models.NotificationEntityContract, 14, contract.ID, "")
	}
	t.Run("stays open while unsigned", func(t *testing.T) {
		e := base.fresh(t)
		contract, task := seed(e)
		e.set(contract, "status", models.ContractStatusSent)
		e.assertOpen(task, "sent isn't signed")
		e.set(e.deal, "status", models.DealStatusWon)
		e.assertOpen(task, "a Won Deal still needs its contract signed")
	})
	for name, change := range map[string]func(e *env, ct *models.Contract){
		"signed":    func(e *env, ct *models.Contract) { e.set(ct, "status", models.ContractStatusSigned) },
		"deleted":   func(e *env, ct *models.Contract) { require.NoError(e.t, e.db.Delete(ct).Error) },
		"deal lost": func(e *env, _ *models.Contract) { e.set(e.deal, "status", models.DealStatusLost) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			contract, task := seed(e)
			change(e, contract)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_ContractExpiry(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.Contract, *models.Task) {
		end := dateCol(e.now.AddDate(0, 0, 10))
		contract := &models.Contract{DealID: e.deal.ID, Status: models.ContractStatusSigned, EndDate: end}
		e.create(contract)
		return contract, e.dealAlert(models.NotificationEntityContractExpiry, 30, contract.ID, dateStr(*end))
	}
	t.Run("stays open for the same end date", func(t *testing.T) {
		e := base.fresh(t)
		_, task := seed(e)
		e.assertOpen(task, "unchanged")
	})
	for name, change := range map[string]func(e *env, ct *models.Contract){
		"end date changed": func(e *env, ct *models.Contract) { e.set(ct, "end_date", dateCol(e.now.AddDate(1, 0, 0))) },
		"end date cleared": func(e *env, ct *models.Contract) { e.set(ct, "end_date", nil) },
		"deleted":          func(e *env, ct *models.Contract) { require.NoError(e.t, e.db.Delete(ct).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			contract, task := seed(e)
			change(e, contract)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_Installment(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env, context string, due time.Time) (*models.PaymentInstallment, *models.Task) {
		e.set(e.deal, "status", models.DealStatusWon)
		inst := &models.PaymentInstallment{DealID: e.deal.ID, Amount: 500, DueDate: due}
		e.create(inst)
		return inst, e.dealAlert(models.NotificationEntityPaymentInstallment, 7, inst.ID, context)
	}
	pay := func(e *env, amount float64) {
		e.create(&models.Payment{DealID: e.deal.ID, Amount: amount, PaidAt: e.now, Method: "transfer"})
	}
	t.Run("stays open while unpaid", func(t *testing.T) {
		e := base.fresh(t)
		_, task := seed(e, alerts.InstallmentDueSoon, e.now.Add(3*day))
		pay(e, 200)
		e.assertOpen(task, "partly paid")
	})
	t.Run("overdue stays open", func(t *testing.T) {
		e := base.fresh(t)
		_, task := seed(e, alerts.InstallmentOverdue, e.now.Add(-3*day))
		e.assertOpen(task, "overdue and unpaid")
	})
	t.Run("overdue takes over from due soon", func(t *testing.T) {
		e := base.fresh(t)
		inst, dueSoon := seed(e, alerts.InstallmentDueSoon, e.now.Add(-day))
		overdue := e.dealAlert(models.NotificationEntityPaymentInstallment, 7, inst.ID, alerts.InstallmentOverdue)
		e.assertCloses(dueSoon, "one Task per installment")
		e.assertOpen(overdue, "the overdue one stays")
	})
	t.Run("overdue without a task doesn't take over", func(t *testing.T) {
		e := base.fresh(t)
		inst, dueSoon := seed(e, alerts.InstallmentDueSoon, e.now.Add(-day))
		var entry models.NotificationLog
		require.NoError(t, e.db.First(&entry, *dueSoon.NotificationLogID).Error)
		e.create(&models.NotificationLog{RuleID: entry.RuleID, EntityID: inst.ID, Context: alerts.InstallmentOverdue,
			NotifiedAt: e.now, EntityType: entry.EntityType})
		e.assertOpen(dueSoon, "it is the only Task about this money")
	})
	for name, change := range map[string]func(e *env, inst *models.PaymentInstallment){
		"paid":      func(e *env, _ *models.PaymentInstallment) { pay(e, 500) },
		"deleted":   func(e *env, inst *models.PaymentInstallment) { require.NoError(e.t, e.db.Delete(inst).Error) },
		"postponed": func(e *env, inst *models.PaymentInstallment) { e.set(inst, "due_date", e.now.Add(30*day)) },
		"deal lost": func(e *env, _ *models.PaymentInstallment) { e.set(e.deal, "status", models.DealStatusLost) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			inst, task := seed(e, alerts.InstallmentDueSoon, e.now.Add(3*day))
			change(e, inst)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_ProspectStale(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.Prospect, *models.Task) {
		p := &models.Prospect{Name: "Riley", Source: "Social Media", Status: models.ProspectStatusEngaging, AssignedTo: &e.owner.ID}
		e.create(p)
		e.age(p, "updated_at", 20*day)
		return p, e.alert(models.NotificationEntityProspect, 14, p.ID, string(p.Status), models.RelatedTypeProspect, p.ID, day)
	}
	t.Run("stays open untouched", func(t *testing.T) {
		e := base.fresh(t)
		_, task := seed(e)
		e.assertOpen(task, "untouched")
	})
	for name, change := range map[string]func(e *env, p *models.Prospect){
		"edited":   func(e *env, p *models.Prospect) { e.set(p, "updated_at", e.now) },
		"activity": func(e *env, p *models.Prospect) { e.activity(models.RelatedTypeProspect, p.ID, 0) },
		"deleted":  func(e *env, p *models.Prospect) { require.NoError(e.t, e.db.Delete(p).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			p, task := seed(e)
			change(e, p)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_LeadUncontacted(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.Lead, *models.Task) {
		lead := &models.Lead{Name: "Somchai", Status: models.LeadStatusNew, AssignedTo: &e.owner.ID}
		e.create(lead)
		return lead, e.alert(models.NotificationEntityLead, 1, lead.ID, "first", models.RelatedTypeLead, lead.ID, day)
	}
	t.Run("stays open until contacted", func(t *testing.T) {
		e := base.fresh(t)
		lead, task := seed(e)
		e.set(lead, "status", models.LeadStatusContacted)
		e.assertOpen(task, "a status alone isn't a contact")
	})
	for name, change := range map[string]func(e *env, l *models.Lead){
		"activity":     func(e *env, l *models.Lead) { e.activity(models.RelatedTypeLead, l.ID, 10*day) },
		"converted":    func(e *env, l *models.Lead) { e.set(l, "converted_deal_id", e.deal.ID) },
		"disqualified": func(e *env, l *models.Lead) { e.set(l, "status", models.LeadStatusDisqualified) },
		"parked":       func(e *env, l *models.Lead) { e.set(l, "status", models.LeadStatusNurturing) },
		"deleted":      func(e *env, l *models.Lead) { require.NoError(e.t, e.db.Delete(l).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			lead, task := seed(e)
			change(e, lead)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_CompanyDormant(t *testing.T) {
	base := newEnv(t)
	alert := func(e *env) *models.Task {
		return e.alert(models.NotificationEntityCompany, 60, e.company.ID, "60", models.RelatedTypeCompany, e.company.ID, day)
	}
	t.Run("stays open while quiet", func(t *testing.T) {
		e := base.fresh(t)
		old := e.activity(models.RelatedTypeCompany, e.company.ID, 70*day)
		task := alert(e)
		e.set(old, "updated_at", e.now)
		e.assertOpen(task, "a merge bumps updated_at on activities it moves")
		e.activity(models.RelatedTypeDeal, e.deal.ID, 0)
		e.assertOpen(task, "only company activities count, as in the rule")
	})
	for name, change := range map[string]func(e *env){
		"activity":               func(e *env) { e.activity(models.RelatedTypeCompany, e.company.ID, 0) },
		"contacted last week":    func(e *env) { e.activity(models.RelatedTypeCompany, e.company.ID, 7*day) },
		"archived":               func(e *env) { e.set(e.company, "status", models.StatusArchived) },
		"deleted (or merged in)": func(e *env) { require.NoError(e.t, e.db.Delete(e.company).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			task := alert(e)
			change(e)
			e.assertCloses(task, name)
		})
	}
}

func TestSweep_ProductRenewal(t *testing.T) {
	base := newEnv(t)
	seed := func(e *env) (*models.CustomerProduct, *models.Task) {
		product := &models.Product{Name: "CRM Cloud", Price: 12000, IsActive: true}
		e.create(product)
		renewal := dateCol(e.now.AddDate(0, 0, 10))
		cp := &models.CustomerProduct{CompanyID: e.company.ID, ProductID: product.ID, Status: models.CustomerProductActive,
			StartDate: e.now, RenewalDate: renewal}
		e.create(cp)
		return cp, e.alert(models.NotificationEntityCustomerProductRenewal, 30, cp.ID, dateStr(*renewal), models.RelatedTypeCompany, e.company.ID, day)
	}
	t.Run("stays open for the same date", func(t *testing.T) {
		e := base.fresh(t)
		_, task := seed(e)
		e.assertOpen(task, "unchanged")
	})
	for name, change := range map[string]func(e *env, cp *models.CustomerProduct){
		"renewed": func(e *env, cp *models.CustomerProduct) { e.set(cp, "renewal_date", dateCol(e.now.AddDate(1, 0, 10))) },
		"churned": func(e *env, cp *models.CustomerProduct) { e.set(cp, "status", models.CustomerProductChurned) },
		"deleted": func(e *env, cp *models.CustomerProduct) { require.NoError(e.t, e.db.Delete(cp).Error) },
	} {
		t.Run(name, func(t *testing.T) {
			e := base.fresh(t)
			cp, task := seed(e)
			change(e, cp)
			e.assertCloses(task, name)
		})
	}
}

// Everything a closed Task leaves behind: its bell notification read, the
// webhooks of a manual completion, and nothing else touched.
func TestSweep_ClosesLikeACompletion(t *testing.T) {
	e := newEnv(t)
	sub := &models.WebhookSubscription{Name: "sync", URL: "https://example.com/hook", Secret: "s", IsActive: true,
		Events: []string{models.EventTaskUpdated, models.EventTaskCompleted}}
	e.create(sub)
	task := e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, string(e.deal.Stage))
	plain := &models.Task{RelatedType: models.RelatedTypeDeal, RelatedID: e.deal.ID, Title: "Send brochure", DueDate: e.now,
		Status: models.TaskStatusPending, AssignedTo: &e.owner.ID}
	e.create(plain)
	done := e.alert(models.NotificationEntityDeal, 14, e.deal.ID, "Qualified", models.RelatedTypeDeal, e.deal.ID, day)
	e.set(done, "status", models.TaskStatusDone)
	// An Admin has turned the rule off, and given it another type, since.
	require.NoError(t, e.db.Model(&models.NotificationRule{}).Where("entity_type = ?", models.NotificationEntityDeal).
		Updates(map[string]interface{}{"is_active": false, "entity_type": models.NotificationEntityQuote}).Error)
	e.set(e.deal, "status", models.DealStatusWon)

	alerts.Sweep(e.db, e.now)
	alerts.Sweep(e.db, e.now)

	closed := e.task(task.ID)
	assert.Equal(t, models.TaskStatusDone, closed.Status)
	require.NotNil(t, closed.AutoClosedAt)
	assert.WithinDuration(t, e.now, *closed.AutoClosedAt, time.Second)
	assert.NotNil(t, closed.NotificationLogID, "kept, so the Task still says where it came from")
	assert.Equal(t, models.TaskStatusPending, e.task(plain.ID).Status, "a person's own Task is theirs to finish")
	assert.Nil(t, e.task(done.ID).AutoClosedAt, "one completed by hand isn't relabelled")

	var unread int64
	e.db.Model(&models.Notification{}).Where("task_id = ? AND read_at IS NULL", task.ID).Count(&unread)
	assert.Zero(t, unread, "its bell notification is read")

	var events []string
	require.NoError(t, e.db.Model(&models.WebhookDelivery{}).Order("id").Pluck("event", &events).Error)
	assert.Equal(t, []string{models.EventTaskUpdated, models.EventTaskCompleted}, events, "sent once")
}

// The ticker of every API instance and the request that settled the alert
// can all reach the same Task: one closes it.
func TestSweep_ConcurrentPassesCloseOnce(t *testing.T) {
	e := newEnv(t)
	e.create(&models.WebhookSubscription{Name: "sync", URL: "https://example.com/hook", Secret: "s", IsActive: true,
		Events: []string{models.EventTaskCompleted}})
	e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, string(e.deal.Stage))
	e.set(e.deal, "status", models.DealStatusWon)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				alerts.Sweep(e.db, e.now)
			} else {
				alerts.ResolveFor(e.db, models.RelatedTypeDeal, e.deal.ID)
			}
		}()
	}
	wg.Wait()

	var events int64
	e.db.Model(&models.WebhookDelivery{}).Count(&events)
	assert.EqualValues(t, 1, events)
}

func TestResolveFor_OnlyTheGivenRecord(t *testing.T) {
	e := newEnv(t)
	other := *e.deal
	other.ID = 0
	e.create(&other)
	mine := e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, "Lead")
	theirs := e.alert(models.NotificationEntityDeal, 14, other.ID, "Lead", models.RelatedTypeDeal, other.ID, day)
	require.NoError(t, e.db.Model(&models.Deal{}).Where("1 = 1").UpdateColumn("status", models.DealStatusWon).Error)

	alerts.ResolveFor(e.db, models.RelatedTypeDeal)
	assert.Equal(t, models.TaskStatusPending, e.task(mine.ID).Status, "no ids, nothing to do")
	alerts.ResolveFor(e.db, models.RelatedTypeDeal, e.deal.ID)
	assert.Equal(t, models.TaskStatusDone, e.task(mine.ID).Status)
	assert.Equal(t, models.TaskStatusPending, e.task(theirs.ID).Status)
}

// A query that fails must not read as "the record is gone".
func TestSweep_FailedQueryClosesNothing(t *testing.T) {
	e := newEnv(t)
	task := e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, string(e.deal.Stage))
	sqlDB, err := e.db.DB()
	require.NoError(t, err)
	broken, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, broken.Callback().Query().Before("gorm:query").Register("test:fail_deals", func(tx *gorm.DB) {
		if tx.Statement.Table == "deals" {
			_ = tx.AddError(errors.New("injected deals failure"))
		}
	}))

	alerts.Sweep(broken, e.now)
	assert.Equal(t, models.TaskStatusPending, e.task(task.ID).Status)
	assert.False(t, alerts.ReasonGone(broken, task.ID))
}

func TestReasonGone(t *testing.T) {
	e := newEnv(t)
	task := e.dealAlert(models.NotificationEntityDeal, 14, e.deal.ID, string(e.deal.Stage))
	plain := &models.Task{RelatedType: models.RelatedTypeDeal, RelatedID: e.deal.ID, Title: "x", DueDate: e.now, Status: models.TaskStatusDone}
	e.create(plain)
	e.set(task, "status", models.TaskStatusDone)
	assert.False(t, alerts.ReasonGone(e.db, task.ID))
	e.set(e.deal, "status", models.DealStatusWon)
	assert.True(t, alerts.ReasonGone(e.db, task.ID), "whatever the Task's status")
	assert.False(t, alerts.ReasonGone(e.db, plain.ID), "not an alert")
}
