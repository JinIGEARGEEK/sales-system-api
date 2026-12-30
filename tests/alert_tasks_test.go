package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// seedAlertTask is what a notification rule leaves behind when it fires for
// a record (internal/notifier): the log row and the owner's open Task.
func seedAlertTask(t *testing.T, db *gorm.DB, ownerID uint, entity models.NotificationEntityType, entityID uint, context string,
	related models.TaskRelatedType, relatedID uint) *models.Task {
	t.Helper()
	rule := models.NotificationRule{Name: string(entity), EntityType: entity, ThresholdDays: 7,
		RecipientRole: models.NotificationRecipientOwner, IsActive: true, CreateTask: true}
	require.NoError(t, db.Where("name = ?", rule.Name).FirstOrCreate(&rule).Error)
	at := time.Now().Add(-time.Hour)
	entry := &models.NotificationLog{RuleID: rule.ID, EntityID: entityID, Context: context, NotifiedAt: at, EntityType: entity}
	require.NoError(t, db.Create(entry).Error)
	task := &models.Task{RelatedType: related, RelatedID: relatedID, Title: "Alert: " + string(entity), DueDate: time.Now(),
		Status: models.TaskStatusPending, AssignedTo: &ownerID, NotifiedAt: &at, NotificationLogID: &entry.ID}
	require.NoError(t, db.Create(task).Error)
	return task
}

func storedTask(t *testing.T, db *gorm.DB, id uint) models.Task {
	t.Helper()
	var task models.Task
	require.NoError(t, db.First(&task, id).Error)
	return task
}

// alertCase is one write and the alert it settles: setup returns the Task
// and the request.
type alertCase struct {
	name  string
	setup func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request)
}

func alertCases() []alertCase {
	type body = map[string]interface{}
	send := func(t *testing.T, rep *models.User, method, path string, b interface{}) *http.Request {
		return testutil.AuthRequest(t, method, "/api/v1"+path, b, rep.ID, rep.Role)
	}
	logOn := func(t *testing.T, rep *models.User, related models.ActivityRelatedType, id uint) *http.Request {
		return send(t, rep, http.MethodPost, "/activities", body{"type": "note", "subject": "Spoke to them", "related_type": related, "related_id": id})
	}
	oldDeal := func(t *testing.T, db *gorm.DB, rep *models.User) *models.Deal {
		deal := seedDeal(t, db, &rep.ID)
		require.NoError(t, db.Model(deal).UpdateColumn("stage_entered_at", time.Now().AddDate(0, 0, -30)).Error)
		return deal
	}
	idle := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Deal, *models.Task) {
		deal := oldDeal(t, db, rep)
		return deal, seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, deal.ID, "Lead", models.RelatedTypeDeal, deal.ID)
	}
	lead := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Lead, *models.Task) {
		l := &models.Lead{Name: "Somchai", Status: models.LeadStatusNew, AssignedTo: &rep.ID}
		require.NoError(t, db.Create(l).Error)
		return l, seedAlertTask(t, db, rep.ID, models.NotificationEntityLead, l.ID, "first", models.RelatedTypeLead, l.ID)
	}
	prospect := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Prospect, *models.Task) {
		p := seedProspect(t, db, nil)
		require.NoError(t, db.Model(p).UpdateColumns(body{"assigned_to": rep.ID, "updated_at": time.Now().AddDate(0, 0, -30)}).Error)
		return p, seedAlertTask(t, db, rep.ID, models.NotificationEntityProspect, p.ID, string(p.Status), models.RelatedTypeProspect, p.ID)
	}
	quote := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Quote, *models.Task) {
		deal := oldDeal(t, db, rep)
		until := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
		q := &models.Quote{DealID: deal.ID, Status: models.QuoteStatusSent, ValidityDate: &until}
		require.NoError(t, db.Create(q).Error)
		return q, seedAlertTask(t, db, rep.ID, models.NotificationEntityQuote, q.ID, "", models.RelatedTypeDeal, deal.ID)
	}
	contract := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Contract, *models.Task) {
		deal := oldDeal(t, db, rep)
		ct := &models.Contract{DealID: deal.ID, Status: models.ContractStatusSent}
		require.NoError(t, db.Create(ct).Error)
		return ct, seedAlertTask(t, db, rep.ID, models.NotificationEntityContract, ct.ID, "", models.RelatedTypeDeal, deal.ID)
	}
	installment := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.PaymentInstallment, *models.Task) {
		deal := oldDeal(t, db, rep)
		inst := &models.PaymentInstallment{DealID: deal.ID, Amount: 500, DueDate: time.Now().AddDate(0, 0, 3)}
		require.NoError(t, db.Create(inst).Error)
		return inst, seedAlertTask(t, db, rep.ID, models.NotificationEntityPaymentInstallment, inst.ID, "due_soon", models.RelatedTypeDeal, deal.ID)
	}
	closeDate := func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Deal, *models.Task) {
		deal := oldDeal(t, db, rep)
		date := time.Now().AddDate(0, 0, -2).Format("2006-01-02")
		require.NoError(t, db.Model(deal).UpdateColumn("expected_close_date", date).Error)
		return deal, seedAlertTask(t, db, rep.ID, models.NotificationEntityDealCloseDate, deal.ID, date, models.RelatedTypeDeal, deal.ID)
	}
	company := func(t *testing.T, db *gorm.DB, rep *models.User, id uint) *models.Task {
		return seedAlertTask(t, db, rep.ID, models.NotificationEntityCompany, id, "60", models.RelatedTypeCompany, id)
	}

	return []alertCase{
		{"activity on a deal", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			deal, task := idle(t, db, rep)
			return task, logOn(t, rep, models.RelatedTypeDeal, deal.ID)
		}},
		{"activity on a lead", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			l, task := lead(t, db, rep)
			return task, logOn(t, rep, models.RelatedTypeLead, l.ID)
		}},
		{"activity on a prospect", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			p, task := prospect(t, db, rep)
			return task, logOn(t, rep, models.RelatedTypeProspect, p.ID)
		}},
		{"activity on a company", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			co := seedCompany(t, db)
			return company(t, db, rep, co.ID), logOn(t, rep, models.RelatedTypeCompany, co.ID)
		}},
		{"lead status", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			l, task := lead(t, db, rep)
			return task, send(t, rep, http.MethodPatch, "/leads/"+itoa(l.ID)+"/status", body{"status": "Disqualified", "disqualified_reason": "no_budget"})
		}},
		{"lead update", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			l, task := lead(t, db, rep)
			return task, send(t, rep, http.MethodPatch, "/leads/"+itoa(l.ID), body{"status": "Nurturing"})
		}},
		{"lead convert", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			l, task := lead(t, db, rep)
			return task, send(t, rep, http.MethodPost, "/leads/"+itoa(l.ID)+"/convert", body{"deal": body{"title": "New deal", "value": 100, "assigned_to": rep.ID}})
		}},
		{"prospect status", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			p, task := prospect(t, db, rep)
			return task, send(t, rep, http.MethodPatch, "/prospects/"+itoa(p.ID)+"/status", body{"status": "New"})
		}},
		{"prospect convert", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			p, task := prospect(t, db, rep)
			return task, send(t, rep, http.MethodPost, "/prospects/"+itoa(p.ID)+"/convert", body{})
		}},
		{"deal stage", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			deal, task := idle(t, db, rep)
			return task, send(t, rep, http.MethodPatch, "/deals/"+itoa(deal.ID)+"/stage", body{"stage": "Qualified"})
		}},
		{"deal stage, for its company", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			deal := oldDeal(t, db, rep)
			return company(t, db, rep, deal.CompanyID), send(t, rep, http.MethodPatch, "/deals/"+itoa(deal.ID)+"/stage", body{"stage": "Qualified"})
		}},
		{"deal update", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			deal, task := closeDate(t, db, rep)
			return task, send(t, rep, http.MethodPatch, "/deals/"+itoa(deal.ID), body{"expected_close_date": time.Now().AddDate(0, 1, 0).Format("2006-01-02")})
		}},
		{"quote accepted", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			q, task := quote(t, db, rep)
			return task, send(t, rep, http.MethodPut, "/quotes/"+itoa(q.ID), body{"status": "accepted"})
		}},
		{"quote deleted", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			q, task := quote(t, db, rep)
			require.NoError(t, db.Model(q).UpdateColumn("status", models.QuoteStatusDraft).Error)
			return task, send(t, rep, http.MethodDelete, "/quotes/"+itoa(q.ID), nil)
		}},
		{"contract saved", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			ct, task := contract(t, db, rep)
			return task, send(t, rep, http.MethodPut, "/contracts/"+itoa(ct.ID), body{"status": "expired"})
		}},
		{"contract uploaded", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			ct, task := contract(t, db, rep)
			return task, contractUploadRequest(t, ct.ID, testutil.Token(t, rep.ID, rep.Role))
		}},
		{"payment created", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			inst, task := installment(t, db, rep)
			return task, send(t, rep, http.MethodPost, "/deals/"+itoa(inst.DealID)+"/payments", body{"amount": 500, "method": "transfer"})
		}},
		{"payment updated", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			inst, task := installment(t, db, rep)
			payment := &models.Payment{DealID: inst.DealID, Amount: 100, PaidAt: time.Now(), Method: models.PaymentMethodTransfer}
			require.NoError(t, db.Create(payment).Error)
			return task, send(t, rep, http.MethodPut, "/payments/"+itoa(payment.ID), body{"amount": 500})
		}},
		{"installment postponed", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			inst, task := installment(t, db, rep)
			return task, send(t, rep, http.MethodPut, "/payment-installments/"+itoa(inst.ID), body{"amount": 500, "due_date": time.Now().AddDate(0, 2, 0).Format(time.RFC3339)})
		}},
		{"installment deleted", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			inst, task := installment(t, db, rep)
			return task, send(t, rep, http.MethodDelete, "/payment-installments/"+itoa(inst.ID), nil)
		}},
		{"product renewed", func(t *testing.T, db *gorm.DB, rep *models.User) (*models.Task, *http.Request) {
			co := seedCompany(t, db)
			product := &models.Product{Name: "CRM Cloud", Price: 100, IsActive: true}
			require.NoError(t, db.Create(product).Error)
			day := time.Now().AddDate(0, 0, 5)
			renewal := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
			cp := &models.CustomerProduct{CompanyID: co.ID, ProductID: product.ID, Status: models.CustomerProductActive, StartDate: time.Now(), RenewalDate: &renewal}
			require.NoError(t, db.Create(cp).Error)
			return seedAlertTask(t, db, rep.ID, models.NotificationEntityCustomerProductRenewal, cp.ID, renewal.Format("2006-01-02"), models.RelatedTypeCompany, co.ID),
				send(t, rep, http.MethodPatch, "/customer-products/"+itoa(cp.ID), body{"renewal_date": renewal.AddDate(1, 0, 0).Format("2006-01-02")})
		}},
	}
}

// The write that settles an alert closes its Task at once, without waiting
// for the notifier's next pass, and leaves other records' alerts alone.
func TestAlertTasks_CloseWithTheWriteThatSettlesThem(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	for _, tc := range alertCases() {
		t.Run(tc.name, func(t *testing.T) {
			task, req := tc.setup(t, db, rep)
			// Same alert, settled too, but on a record this write isn't about.
			elsewhere := seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, 999000+task.ID, "Lead", models.RelatedTypeDeal, 999000+task.ID)

			resp := doJSON(t, app, req, nil)
			require.Less(t, resp.StatusCode, 300)

			got := storedTask(t, db, task.ID)
			assert.Equal(t, models.TaskStatusDone, got.Status)
			assert.NotNil(t, got.AutoClosedAt)
			assert.Equal(t, models.TaskStatusPending, storedTask(t, db, elsewhere.ID).Status)
		})
	}
}

// A write that changes nothing about the alert leaves the Task alone.
func TestAlertTasks_StayWhileTheReasonHolds(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(deal).UpdateColumn("stage_entered_at", time.Now().AddDate(0, 0, -30)).Error)
	task := seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, deal.ID, "Lead", models.RelatedTypeDeal, deal.ID)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/deals/"+itoa(deal.ID), map[string]interface{}{"title": "Renamed"}, rep.ID, rep.Role), nil)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	assert.Equal(t, models.TaskStatusPending, storedTask(t, db, task.ID).Status)
}

type taskJSON struct {
	Data map[string]interface{} `json:"data"`
}

// Reopening an alert Task that closed itself makes it an ordinary Task: it
// isn't closed again under the person who wants it.
func TestAlertTasks_ReopenKeepsItOpen(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(deal).UpdateColumn("stage_entered_at", time.Now().AddDate(0, 0, -30)).Error)
	task := seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, deal.ID, "Lead", models.RelatedTypeDeal, deal.ID)
	logCall := func() {
		t.Helper()
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/activities",
			map[string]interface{}{"type": "call", "subject": "Call", "related_type": "deal", "related_id": deal.ID}, rep.ID, rep.Role)
		require.Equal(t, fiber.StatusCreated, doJSON(t, app, req, nil).StatusCode)
	}
	toggle := func() map[string]interface{} {
		t.Helper()
		var out taskJSON
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(task.ID)+"/toggle", nil, rep.ID, rep.Role), &out)
		require.Equal(t, fiber.StatusOK, resp.StatusCode)
		return out.Data
	}

	logCall()
	var listed struct {
		Data []map[string]interface{} `json:"data"`
	}
	require.Equal(t, fiber.StatusOK, doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/tasks?related_type=deal&related_id="+itoa(deal.ID), nil, rep.ID, rep.Role), &listed).StatusCode)
	require.Len(t, listed.Data, 1)
	assert.Equal(t, "done", listed.Data[0]["status"])
	assert.NotNil(t, listed.Data[0]["auto_closed_at"])
	assert.NotContains(t, listed.Data[0], "notification_log_id")

	reopened := toggle()
	assert.Equal(t, "pending", reopened["status"])
	assert.Contains(t, reopened, "auto_closed_at")
	assert.Nil(t, reopened["auto_closed_at"])
	logCall()
	assert.Equal(t, models.TaskStatusPending, storedTask(t, db, task.ID).Status, "not closed again")

	done := toggle()
	assert.Equal(t, "done", done["status"])
	assert.Nil(t, done["auto_closed_at"], "completed by a person")
}

// An alert Task ticked off by hand and reopened (an undo) still closes by
// itself later, unless its reason was already gone.
func TestAlertTasks_UndoneCompletion(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	for name, settled := range map[string]bool{"reason holds": false, "reason gone": true} {
		t.Run(name, func(t *testing.T) {
			deal := seedDeal(t, db, &rep.ID)
			require.NoError(t, db.Model(deal).UpdateColumn("stage_entered_at", time.Now().AddDate(0, 0, -30)).Error)
			task := seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, deal.ID, "Lead", models.RelatedTypeDeal, deal.ID)
			toggle := func() {
				t.Helper()
				req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(task.ID)+"/toggle", nil, rep.ID, rep.Role)
				require.Equal(t, fiber.StatusOK, doJSON(t, app, req, nil).StatusCode)
			}
			toggle()
			if settled {
				require.NoError(t, db.Model(deal).UpdateColumn("status", models.DealStatusWon).Error)
			}
			toggle()
			got := storedTask(t, db, task.ID)
			assert.Equal(t, models.TaskStatusPending, got.Status)
			assert.Equal(t, settled, got.NotificationLogID == nil)
		})
	}
}

// Done on a screen that still shows a Task the server has closed since: the
// status it asks for is already there, so nothing changes. Without a status
// the call stays a flip.
func TestTaskToggle_ToAStatus(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	task := seedAlertTask(t, db, rep.ID, models.NotificationEntityDeal, deal.ID, "Lead", models.RelatedTypeDeal, deal.ID)
	closedAt := time.Now().Add(-time.Minute)
	require.NoError(t, db.Model(task).Updates(map[string]interface{}{"status": models.TaskStatusDone, "auto_closed_at": closedAt}).Error)
	toggle := func(body interface{}, want int) models.Task {
		t.Helper()
		req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(task.ID)+"/toggle", body, rep.ID, rep.Role)
		require.Equal(t, want, doJSON(t, app, req, nil).StatusCode)
		return storedTask(t, db, task.ID)
	}

	got := toggle(map[string]interface{}{"status": "done"}, fiber.StatusOK)
	assert.Equal(t, models.TaskStatusDone, got.Status)
	assert.NotNil(t, got.AutoClosedAt, "still the server's closing")

	got = toggle(map[string]interface{}{"status": "pending"}, fiber.StatusOK)
	assert.Equal(t, models.TaskStatusPending, got.Status)
	assert.Nil(t, got.AutoClosedAt)
	got = toggle(map[string]interface{}{"status": "pending"}, fiber.StatusOK)
	assert.Equal(t, models.TaskStatusPending, got.Status)

	got = toggle(map[string]interface{}{"status": "started"}, fiber.StatusUnprocessableEntity)
	assert.Equal(t, models.TaskStatusPending, got.Status)
	got = toggle(nil, fiber.StatusOK)
	assert.Equal(t, models.TaskStatusDone, got.Status)
}

func TestNotificationLog_LeadAndCloseDate(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	lead := &models.Lead{Name: "Somchai", Status: models.LeadStatusNew, AssignedTo: &rep.ID}
	require.NoError(t, db.Create(lead).Error)
	deal := seedDeal(t, db, &rep.ID)
	seedAlertTask(t, db, rep.ID, models.NotificationEntityLead, lead.ID, "first", models.RelatedTypeLead, lead.ID)
	seedAlertTask(t, db, rep.ID, models.NotificationEntityDealCloseDate, deal.ID, "2026-12-28", models.RelatedTypeDeal, deal.ID)

	list := func(u *models.User) map[string]map[string]interface{} {
		t.Helper()
		var out struct {
			Data []map[string]interface{} `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/notification-log", nil, u.ID, u.Role), &out).StatusCode)
		byType := map[string]map[string]interface{}{}
		for _, row := range out.Data {
			byType[row["entity_type"].(string)] = row
		}
		return byType
	}
	for _, u := range []*models.User{rep, manager} {
		rows := list(u)
		require.Len(t, rows, 2)
		assert.EqualValues(t, lead.ID, rows["lead"]["lead_id"])
		assert.Equal(t, "Somchai", rows["lead"]["lead_name"])
		assert.Equal(t, "first", rows["lead"]["context"])
		assert.NotContains(t, rows["lead"], "deal_id")
		assert.EqualValues(t, deal.ID, rows["deal_close_date"]["deal_id"])
		assert.Equal(t, "Test Deal", rows["deal_close_date"]["deal_title"])
		assert.Equal(t, "2026-12-28", rows["deal_close_date"]["context"])
		assert.NotContains(t, rows["deal_close_date"], "lead_id")
	}
	assert.Empty(t, list(other), "someone else's records")
}

// The managers' bell row opens the Lead.
func TestNotifications_LeadUncontacted(t *testing.T) {
	app, db := testutil.App(t)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	lead := &models.Lead{Name: "Somchai", Status: models.LeadStatusNew}
	require.NoError(t, db.Create(lead).Error)
	require.NoError(t, db.Create(&models.Notification{UserID: manager.ID, Kind: models.NotificationKindLeadUncontacted, LeadID: &lead.ID, Title: lead.Name, Body: "Nida S."}).Error)

	var out struct {
		Data []map[string]interface{} `json:"data"`
	}
	require.Equal(t, fiber.StatusOK, doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/notifications", nil, manager.ID, manager.Role), &out).StatusCode)
	require.Len(t, out.Data, 1)
	row := out.Data[0]
	assert.Equal(t, "lead_uncontacted", row["kind"])
	assert.Equal(t, "lead", row["related_type"])
	assert.EqualValues(t, lead.ID, row["related_id"])
	assert.Equal(t, "Somchai", row["related_name"])
	assert.Equal(t, "Nida S.", row["body"])
}

func TestNotificationRules_NewEntityTypesAccepted(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	for _, entity := range []string{"lead", "deal_close_date"} {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/notification-rules",
			map[string]interface{}{"name": entity, "entity_type": entity, "threshold_days": 1, "recipient_role": "owner_and_managers"}, admin.ID, admin.Role)
		assert.Equal(t, fiber.StatusCreated, doJSON(t, app, req, nil).StatusCode, entity)
	}
}
