package notifier

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func seedLeadAged(t *testing.T, db *gorm.DB, name string, owner *models.User, age time.Duration) *models.Lead {
	t.Helper()
	lead := &models.Lead{Name: name, Status: models.LeadStatusNew}
	if owner != nil {
		lead.AssignedTo = &owner.ID
	}
	lead.CreatedAt = time.Now().Add(-age)
	require.NoError(t, db.Create(lead).Error)
	return lead
}

func uncontactedBells(t *testing.T, db *gorm.DB) []models.Notification {
	t.Helper()
	var rows []models.Notification
	require.NoError(t, db.Where("kind = ?", models.NotificationKindLeadUncontacted).Order("user_id, id").Find(&rows).Error)
	return rows
}

func logContexts(t *testing.T, db *gorm.DB, ruleID uint) []string {
	t.Helper()
	var contexts []string
	require.NoError(t, db.Model(&models.NotificationLog{}).Where("rule_id = ?", ruleID).Order("id").Pluck("context", &contexts).Error)
	return contexts
}

const oneDay = 24 * time.Hour

func TestLeadRule_OwnerFirstThenManagers(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	managers := []*models.User{testutil.CreateUser(t, db, models.RoleSalesManager), testutil.CreateUser(t, db, models.RoleSalesManager)}
	left := testutil.CreateUser(t, db, models.RoleSalesManager)
	require.NoError(t, db.Model(left).Update("is_active", false).Error)
	testutil.CreateUser(t, db, models.RoleAdmin)
	lead := seedLeadAged(t, db, "Somchai", owner, 25*time.Hour)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)
	now := time.Now()

	checkLeadUncontactedRule(db, cfg, rule, now)
	checkLeadUncontactedRule(db, cfg, rule, now)

	tasks := tasksFor(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, "Contact new lead: Somchai", tasks[0].Title)
	assert.Equal(t, models.TaskPriorityHigh, tasks[0].Priority)
	assert.Equal(t, models.RelatedTypeLead, tasks[0].RelatedType)
	assert.Equal(t, lead.ID, tasks[0].RelatedID)
	assert.Equal(t, owner.ID, *tasks[0].AssignedTo)
	require.NotNil(t, tasks[0].NotificationLogID)
	var bells []models.Notification
	require.NoError(t, db.Find(&bells).Error)
	require.Len(t, bells, 1, "the managers hear nothing yet")
	assert.Equal(t, owner.ID, bells[0].UserID)
	assert.Equal(t, models.NotificationKindTaskDue, bells[0].Kind)

	// Not yet two days after the owner's alert.
	checkLeadUncontactedRule(db, cfg, rule, now.Add(47*time.Hour))
	assert.Empty(t, uncontactedBells(t, db))

	checkLeadUncontactedRule(db, cfg, rule, now.Add(48*time.Hour))
	checkLeadUncontactedRule(db, cfg, rule, now.Add(49*time.Hour))
	late := uncontactedBells(t, db)
	require.Len(t, late, 2, "each active Sales Manager, once")
	for i, bell := range late {
		assert.Equal(t, managers[i].ID, bell.UserID)
		assert.Equal(t, lead.ID, *bell.LeadID)
		assert.Equal(t, "Somchai", bell.Title)
		assert.Equal(t, owner.FirstName+" "+owner.LastName, bell.Body)
		assert.Nil(t, bell.TaskID)
	}
	assert.Equal(t, []string{"first", "late"}, logContexts(t, db, rule.ID))
	assert.Len(t, tasksFor(t, db), 1, "the managers get no Task")
}

func TestLeadRule_ContactedInTimeNeverReachesTheManagers(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	testutil.CreateUser(t, db, models.RoleSalesManager)
	lead := seedLeadAged(t, db, "Somchai", owner, 25*time.Hour)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)
	now := time.Now()

	checkLeadUncontactedRule(db, cfg, rule, now)
	require.NoError(t, db.Create(&models.Activity{Type: models.ActivityTypeNote, RelatedType: models.RelatedTypeLead, RelatedID: lead.ID, CreatedByID: owner.ID}).Error)
	checkLeadUncontactedRule(db, cfg, rule, now.Add(3*oneDay))
	assert.Equal(t, []string{"first"}, logContexts(t, db, rule.ID))
}

func TestLeadRule_OwnerOnlyNeverTellsManagers(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	testutil.CreateUser(t, db, models.RoleSalesManager)
	seedLeadAged(t, db, "Owned", owner, 25*time.Hour)
	seedLeadAged(t, db, "Unowned", nil, 25*time.Hour)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)
	rule.RecipientRole = models.NotificationRecipientOwner

	checkLeadUncontactedRule(db, cfg, rule, time.Now())
	checkLeadUncontactedRule(db, cfg, rule, time.Now().Add(3*oneDay))
	assert.Empty(t, uncontactedBells(t, db))
	assert.Equal(t, []string{"first"}, logContexts(t, db, rule.ID))
}

// Nobody is going to call an unowned Lead, so the managers hear straight
// away, and once it has an owner that person gets the Task.
func TestLeadRule_UnownedGoesStraightToManagers(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	gone := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(gone).Update("is_active", false).Error)
	unowned := seedLeadAged(t, db, "Unowned", nil, 25*time.Hour)
	orphaned := seedLeadAged(t, db, "Owner left", gone, 25*time.Hour)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)

	checkLeadUncontactedRule(db, cfg, rule, time.Now())
	assert.Empty(t, logContexts(t, db, rule.ID), "nothing recorded while there is no manager to tell")

	testutil.CreateUser(t, db, models.RoleSalesManager)
	checkLeadUncontactedRule(db, cfg, rule, time.Now())
	checkLeadUncontactedRule(db, cfg, rule, time.Now())
	late := uncontactedBells(t, db)
	require.Len(t, late, 2)
	assert.Equal(t, []uint{unowned.ID, orphaned.ID}, []uint{*late[0].LeadID, *late[1].LeadID})
	assert.Empty(t, late[0].Body)
	assert.Empty(t, tasksFor(t, db))

	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	require.NoError(t, db.Model(unowned).Update("assigned_to", rep.ID).Error)
	checkLeadUncontactedRule(db, cfg, rule, time.Now())
	tasks := tasksFor(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, rep.ID, *tasks[0].AssignedTo)
}

// No flood on the first deploy: only Leads that recently crossed the
// threshold and still need a first contact.
func TestLeadRule_WhichLeads(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDealForNotifier(t, db, &owner.ID)
	seedLeadAged(t, db, "too new", owner, 23*time.Hour)
	seedLeadAged(t, db, "due", owner, 25*time.Hour)
	seedLeadAged(t, db, "oldest that still fires", owner, 15*oneDay-time.Hour)
	seedLeadAged(t, db, "too old", owner, 15*oneDay+time.Hour)
	for status, name := range map[models.LeadStatus]string{
		models.LeadStatusQualified: "qualified", models.LeadStatusDisqualified: "disqualified", models.LeadStatusNurturing: "parked",
	} {
		require.NoError(t, db.Model(seedLeadAged(t, db, name, owner, 2*oneDay)).Update("status", status).Error)
	}
	require.NoError(t, db.Model(seedLeadAged(t, db, "converted", owner, 2*oneDay)).Update("converted_deal_id", deal.ID).Error)
	require.NoError(t, db.Delete(seedLeadAged(t, db, "deleted", owner, 2*oneDay)).Error)
	contacted := seedLeadAged(t, db, "contacted", owner, 2*oneDay)
	require.NoError(t, db.Create(&models.Activity{Type: models.ActivityTypeNote, RelatedType: models.RelatedTypeLead, RelatedID: contacted.ID}).Error)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)

	checkLeadUncontactedRule(db, testutil.Config(), rule, time.Now())

	var titles []string
	for _, task := range tasksFor(t, db) {
		titles = append(titles, task.Title)
	}
	assert.Equal(t, []string{"Contact new lead: due", "Contact new lead: oldest that still fires"}, titles)
}

// Two API instances on the same tick.
func TestLeadRule_ConcurrentPassesFireOnce(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	testutil.CreateUser(t, db, models.RoleSalesManager)
	seedLeadAged(t, db, "Owned", owner, 25*time.Hour)
	seedLeadAged(t, db, "Unowned", nil, 25*time.Hour)
	rule := seedRule(t, db, models.NotificationEntityLead, 1, true)

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkLeadUncontactedRule(db, testutil.Config(), rule, time.Now())
		}()
	}
	wg.Wait()
	assert.Len(t, tasksFor(t, db), 1)
	assert.Len(t, uncontactedBells(t, db), 1)
}

func TestDealCloseDateRule(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	now := time.Now()
	day := func(offset int) string { return now.AddDate(0, 0, offset).Format("2006-01-02") }
	seed := func(date *string, status models.DealStatus) *models.Deal {
		deal := seedDealForNotifier(t, db, &owner.ID)
		require.NoError(t, db.Model(deal).UpdateColumns(map[string]interface{}{"status": status, "expected_close_date": date}).Error)
		return deal
	}
	date := func(offset int) *string { s := day(offset); return &s }

	due := seed(date(-1), models.DealStatusOpen)
	oldest := seed(date(-31), models.DealStatusOpen)
	today := seed(date(0), models.DealStatusOpen)
	seed(date(-32), models.DealStatusOpen) // long stale: no flood on the first deploy
	seed(date(5), models.DealStatusOpen)
	seed(nil, models.DealStatusOpen)
	seed(date(-3), models.DealStatusWon)
	unreadable := "soon"
	seed(&unreadable, models.DealStatusOpen)
	rule := seedRule(t, db, models.NotificationEntityDealCloseDate, 1, true)

	checkDealCloseDateRule(db, testutil.Config(), rule, now)
	checkDealCloseDateRule(db, testutil.Config(), rule, now)

	tasks := tasksFor(t, db)
	require.Len(t, tasks, 2)
	assert.Equal(t, "Close date passed "+day(-1)+": Notifier Test Deal", tasks[0].Title)
	assert.Equal(t, models.RelatedTypeDeal, tasks[0].RelatedType)
	assert.Equal(t, due.ID, tasks[0].RelatedID)
	assert.Equal(t, owner.ID, *tasks[0].AssignedTo)
	assert.Equal(t, oldest.ID, tasks[1].RelatedID)
	assert.True(t, alreadyNotified(db, rule.ID, due.ID, day(-1)))

	// A new date that passes in turn alerts again.
	require.NoError(t, db.Delete(today).Error)
	require.NoError(t, db.Model(due).UpdateColumn("expected_close_date", day(2)).Error)
	checkDealCloseDateRule(db, testutil.Config(), rule, now.AddDate(0, 0, 3))
	tasks = tasksFor(t, db)
	require.Len(t, tasks, 3)
	assert.Equal(t, "Close date passed "+day(2)+": Notifier Test Deal", tasks[2].Title)
}

// The frontend stores a picked day as a JS Date: 1 September in Bangkok is
// "2026-08-31T17:00:00.000Z". It has passed on 2 September, not on the 1st.
func TestDealCloseDateRule_ReadsLocalDay(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDealForNotifier(t, db, &owner.ID)
	require.NoError(t, db.Model(deal).UpdateColumns(map[string]interface{}{
		"status": models.DealStatusOpen, "expected_close_date": "2026-08-31T17:00:00.000Z",
	}).Error)
	rule := seedRule(t, db, models.NotificationEntityDealCloseDate, 1, true)

	checkDealCloseDateRule(db, testutil.Config(), rule, time.Date(2026, 9, 1, 23, 0, 0, 0, time.Local))
	assert.Empty(t, tasksFor(t, db))
	checkDealCloseDateRule(db, testutil.Config(), rule, time.Date(2026, 9, 2, 0, 30, 0, 0, time.Local))
	assert.Equal(t, []string{"2026-09-01"}, logContexts(t, db, rule.ID))
}

// idleDeal is an open Deal in stage Lead, created `age` ago.
func idleDeal(t *testing.T, db *gorm.DB, owner *models.User, age time.Duration) *models.Deal {
	t.Helper()
	deal := seedDealForNotifier(t, db, &owner.ID)
	at := time.Now().Add(-age)
	require.NoError(t, db.Model(deal).UpdateColumns(map[string]interface{}{
		"status": models.DealStatusOpen, "created_at": at, "stage_entered_at": at,
	}).Error)
	return deal
}

func logDealActivity(t *testing.T, db *gorm.DB, deal *models.Deal, at time.Time) {
	t.Helper()
	a := &models.Activity{Type: models.ActivityTypeCall, RelatedType: models.RelatedTypeDeal, RelatedID: deal.ID}
	a.CreatedAt, a.UpdatedAt = at, at
	require.NoError(t, db.Create(a).Error)
}

func TestDealIdleRule_ActivityCountsAsMovement(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := idleDeal(t, db, owner, 40*oneDay)
	now := time.Now()
	logDealActivity(t, db, deal, now.Add(-5*oneDay))
	rule := seedRule(t, db, models.NotificationEntityDeal, 14, true)

	checkDealIdleRule(db, cfg, rule, now)
	assert.Empty(t, tasksFor(t, db), "worked on five days ago")

	// Quiet for the threshold: fires, counted from the activity, once.
	checkDealIdleRule(db, cfg, rule, now.Add(10*oneDay))
	checkDealIdleRule(db, cfg, rule, now.Add(20*oneDay))
	tasks := tasksFor(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, "Deal idle 15 days: Notifier Test Deal", tasks[0].Title)
	assert.Equal(t, []string{"Lead"}, logContexts(t, db, rule.ID))

	// Worked on again, then quiet again in the same stage: fires once more.
	again := now.Add(21 * oneDay)
	logDealActivity(t, db, deal, again)
	checkDealIdleRule(db, cfg, rule, now.Add(30*oneDay))
	assert.Len(t, tasksFor(t, db), 1)
	checkDealIdleRule(db, cfg, rule, now.Add(36*oneDay))
	checkDealIdleRule(db, cfg, rule, now.Add(60*oneDay))
	assert.Len(t, tasksFor(t, db), 2)
	assert.Equal(t, []string{"Lead", "Lead|" + again.UTC().Format(time.RFC3339)}, logContexts(t, db, rule.ID))
}

// No flood on deploy: a firing logged before activities counted (context is
// the stage name alone) still holds for a Deal nothing happened on since.
func TestDealIdleRule_EarlierFiringStillHolds(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	now := time.Now()
	rule := seedRule(t, db, models.NotificationEntityDeal, 14, true)
	fired := func(deal *models.Deal, ago time.Duration) {
		require.NoError(t, db.Create(&models.NotificationLog{RuleID: rule.ID, EntityID: deal.ID, Context: "Lead", NotifiedAt: now.Add(-ago)}).Error)
	}
	quiet := idleDeal(t, db, owner, 90*oneDay)
	fired(quiet, 60*oneDay)
	before := idleDeal(t, db, owner, 90*oneDay)
	logDealActivity(t, db, before, now.Add(-70*oneDay))
	fired(before, 60*oneDay)
	since := idleDeal(t, db, owner, 90*oneDay)
	fired(since, 60*oneDay)
	logDealActivity(t, db, since, now.Add(-20*oneDay))

	checkDealIdleRule(db, testutil.Config(), rule, now)
	tasks := tasksFor(t, db)
	require.Len(t, tasks, 1, "only the one worked on since, and quiet again")
	assert.Equal(t, since.ID, tasks[0].RelatedID)
}

func TestDealIdleContext(t *testing.T) {
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	log := func(context string, notified time.Time) models.NotificationLog {
		return models.NotificationLog{Context: context, NotifiedAt: notified}
	}
	for name, tc := range map[string]struct {
		stage    string
		fired    []models.NotificationLog
		activity time.Time
		context  string
		fire     bool
	}{
		"never fired":               {"Lead", nil, at, "Lead", true},
		"fired in another stage":    {"Demo", []models.NotificationLog{log("Lead", at)}, time.Time{}, "Demo", true},
		"fired, nothing since":      {"Lead", []models.NotificationLog{log("Lead", at)}, time.Time{}, "", false},
		"fired, activity since":     {"Lead", []models.NotificationLog{log("Lead", at.Add(-oneDay))}, at, "Lead|2026-12-01T03:00:00Z", true},
		"fired twice":               {"Lead", []models.NotificationLog{log("Lead", at.Add(-oneDay)), log("Lead|2026-12-01T03:00:00Z", at.Add(oneDay))}, at, "", false},
		"stage name with a pipe":    {"A|B", []models.NotificationLog{log("A|B", at)}, time.Time{}, "", false},
		"prefix of that stage name": {"A", []models.NotificationLog{log("A|B", at)}, time.Time{}, "A", true},
	} {
		context, fire := dealIdleContext(tc.stage, tc.fired, tc.activity)
		assert.Equal(t, tc.fire, fire, name)
		assert.Equal(t, tc.context, context, name)
	}
}

// Closed Deals: a rule must not create a Task that the sweep closes at once.
func TestRules_SkipClosedDeals(t *testing.T) {
	_, db := testutil.App(t)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	now := time.Now()
	soon := now.AddDate(0, 0, 3).Format("2006-01-02")
	won := seedDealForNotifier(t, db, &owner.ID)
	lost := seedDealForNotifier(t, db, &owner.ID)
	require.NoError(t, db.Model(lost).UpdateColumn("status", models.DealStatusLost).Error)
	for _, deal := range []*models.Deal{won, lost} {
		require.NoError(t, db.Create(&models.Quote{DealID: deal.ID, Status: models.QuoteStatusSent, ValidityDate: &soon}).Error)
	}
	contract := &models.Contract{DealID: lost.ID, Status: models.ContractStatusSent}
	contract.CreatedAt = now.AddDate(0, 0, -30)
	require.NoError(t, db.Create(contract).Error)
	require.NoError(t, db.Create(&models.PaymentInstallment{DealID: lost.ID, Amount: 100, DueDate: now.AddDate(0, 0, -5)}).Error)

	checkQuoteExpiringRule(db, testutil.Config(), seedRule(t, db, models.NotificationEntityQuote, 7, true), now)
	checkContractStuckRule(db, testutil.Config(), seedRule(t, db, models.NotificationEntityContract, 14, true), now)
	checkPaymentInstallmentDueRule(db, testutil.Config(), seedRule(t, db, models.NotificationEntityPaymentInstallment, 7, true), now)
	assert.Empty(t, tasksFor(t, db))
}

// What every rule fires must survive the same pass's sweep, and go in a
// later one once settled: the full ticker, with all rule types on.
func TestCheckWorkflowRules_FiresThenClosesWhenSettled(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	now := time.Now()
	date := func(days int) string { return now.AddDate(0, 0, days).Format("2006-01-02") }
	dateCol := func(days int) *time.Time {
		d := now.AddDate(0, 0, days)
		d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		return &d
	}

	deal := idleDeal(t, db, owner, 40*oneDay)
	require.NoError(t, db.Model(deal).UpdateColumn("expected_close_date", date(-2)).Error)
	soon := date(3)
	require.NoError(t, db.Create(&models.Quote{DealID: deal.ID, Status: models.QuoteStatusSent, ValidityDate: &soon}).Error)
	unsigned := &models.Contract{DealID: deal.ID, Status: models.ContractStatusSent}
	unsigned.CreatedAt = now.AddDate(0, 0, -30)
	require.NoError(t, db.Create(unsigned).Error)
	require.NoError(t, db.Create(&models.Contract{DealID: deal.ID, Status: models.ContractStatusSigned, EndDate: dateCol(10)}).Error)
	require.NoError(t, db.Create(&models.PaymentInstallment{DealID: deal.ID, Amount: 100, DueDate: now.AddDate(0, 0, -2)}).Error)
	prospect := seedTestProspect(t, db, models.ProspectStatusEngaging, &owner.ID)
	ageProspect(t, db, prospect.ID, 30*oneDay)
	seedLeadAged(t, db, "Somchai", owner, 2*oneDay)
	product := &models.Product{Name: "CRM Cloud", Price: 12000, IsActive: true}
	require.NoError(t, db.Create(product).Error)
	require.NoError(t, db.Create(&models.CustomerProduct{CompanyID: deal.CompanyID, ProductID: product.ID,
		Status: models.CustomerProductActive, StartDate: now, RenewalDate: dateCol(10)}).Error)
	for _, entity := range models.ValidNotificationEntityTypes {
		threshold := 14
		switch entity {
		case models.NotificationEntityLead, models.NotificationEntityDealCloseDate:
			threshold = 1
		case models.NotificationEntityCompany:
			threshold = 60
		}
		seedRule(t, db, entity, threshold, true)
	}

	checkWorkflowRules(db, cfg)
	tasks := tasksFor(t, db)
	require.Len(t, tasks, len(models.ValidNotificationEntityTypes), "one per rule type")
	for _, task := range tasks {
		assert.Equal(t, models.TaskStatusPending, task.Status, task.Title)
		assert.NotNil(t, task.NotificationLogID, task.Title)
	}

	// Lost, with every rule switched off: the Deal's Tasks still go, except
	// the end of a signed contract, which doesn't depend on the Deal's result.
	require.NoError(t, db.Model(&models.NotificationRule{}).Where("1 = 1").Update("is_active", false).Error)
	require.NoError(t, db.Model(deal).UpdateColumn("status", models.DealStatusLost).Error)
	checkWorkflowRules(db, cfg)
	open := map[models.TaskRelatedType]int{}
	for _, task := range tasksFor(t, db) {
		if task.Status == models.TaskStatusPending {
			assert.Nil(t, task.AutoClosedAt)
			open[task.RelatedType]++
		} else {
			assert.NotNil(t, task.AutoClosedAt, task.Title)
		}
	}
	assert.Equal(t, map[models.TaskRelatedType]int{
		models.RelatedTypeDeal: 1, models.RelatedTypeCompany: 2, models.RelatedTypeProspect: 1, models.RelatedTypeLead: 1,
	}, open)
}

// The installment's "due soon" Task goes in the pass that brings the
// "overdue" one.
func TestCheckWorkflowRules_OverdueReplacesDueSoon(t *testing.T) {
	_, db := testutil.App(t)
	cfg := testutil.Config()
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDealForNotifier(t, db, &owner.ID)
	inst := &models.PaymentInstallment{DealID: deal.ID, Amount: 100, DueDate: time.Now().Add(3 * oneDay)}
	require.NoError(t, db.Create(inst).Error)
	seedRule(t, db, models.NotificationEntityPaymentInstallment, 7, true)

	checkWorkflowRules(db, cfg)
	require.NoError(t, db.Model(inst).UpdateColumn("due_date", time.Now().Add(-2*oneDay)).Error)
	checkWorkflowRules(db, cfg)

	tasks := tasksFor(t, db)
	require.Len(t, tasks, 2)
	assert.NotNil(t, tasks[0].AutoClosedAt, "due soon")
	assert.Equal(t, models.TaskStatusPending, tasks[1].Status, "overdue")
}
