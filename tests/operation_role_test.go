package apitests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// The Operation role (2026-12-05): the company's own delivery staff.
// A Project's status and reference, closing jobs, attaching files to
// Projects, and being assigned Tasks; no sales-pipeline records.
func TestOperationRole(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	ops := testutil.CreateUser(t, db, models.RoleOperation)
	company := seedCompany(t, db)
	deal := seedDeal(t, db, nil)
	project := &models.Project{CompanyID: company.ID, Name: "Install", Status: models.ProjectStatusNotStarted}
	require.NoError(t, db.Create(project).Error)
	due := time.Now().AddDate(0, 0, 3).Format(time.RFC3339)

	t.Run("is a valid role", func(t *testing.T) {
		assert.True(t, models.IsValidRole(models.RoleOperation))
	})

	t.Run("can be assigned a task", func(t *testing.T) {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/tasks", map[string]interface{}{
			"related_type": "deal", "related_id": deal.ID, "title": "Site survey", "due_date": due, "assigned_to": ops.ID,
		}, admin.ID, admin.Role)
		assert.Equal(t, http.StatusCreated, doJSON(t, app, req, nil).StatusCode)
		// Deals/Leads/Prospects: tests/assignee_validation_test.go's badAssignees.
	})

	t.Run("updates a project's status only", func(t *testing.T) {
		req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/projects/"+itoa(project.ID), map[string]interface{}{"status": "In Progress"}, ops.ID, ops.Role)
		assert.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
		req = testutil.AuthRequest(t, http.MethodPatch, "/api/v1/projects/"+itoa(project.ID), map[string]interface{}{"name": "Renamed"}, ops.ID, ops.Role)
		assert.Equal(t, http.StatusForbidden, doJSON(t, app, req, nil).StatusCode)
	})

	t.Run("attaches files to a project only", func(t *testing.T) {
		link := func(relatedType string, relatedID uint) map[string]interface{} {
			return map[string]interface{}{
				"related_type": relatedType, "related_id": relatedID,
				"category": "Support", "file_name": "Handover photos", "external_url": "https://drive.google.com/drive/folders/abc",
			}
		}
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/attachments", link("project", project.ID), ops.ID, ops.Role)
		assert.Equal(t, http.StatusCreated, doJSON(t, app, req, nil).StatusCode)
		req = testutil.AuthRequest(t, http.MethodPost, "/api/v1/attachments", link("company", company.ID), ops.ID, ops.Role)
		assert.Equal(t, http.StatusForbidden, doJSON(t, app, req, nil).StatusCode)
	})

	t.Run("closes the job with evidence", func(t *testing.T) {
		resp := doJSON(t, app, completeProjectRequest(t, project.ID, "Installed and accepted", "acceptance.pdf", testutil.Token(t, ops.ID, ops.Role)), nil)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("can't create sales-pipeline records", func(t *testing.T) {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/deals", map[string]interface{}{
			"title": "Nope", "company_id": company.ID, "value": 1000, "stage": "Lead",
		}, ops.ID, ops.Role)
		assert.Equal(t, http.StatusForbidden, doJSON(t, app, req, nil).StatusCode)
	})
}

// Handing work on (2026-12-05): a Sales Rep or Marketing user may create or
// move a Lead/Prospect/Task for someone else; each hand-off is audited.
func TestHandOff_AuditedForLeadProspectTask(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	ops := testutil.CreateUser(t, db, models.RoleOperation)
	audits := func(entity string, id uint) int64 {
		var n int64
		db.Model(&models.AuditLogEntry{}).Where("entity_type = ? AND entity_id = ? AND action = ?", entity, id, "reassigned").Count(&n)
		return n
	}

	var lead struct {
		Data models.Lead `json:"data"`
	}
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads", map[string]interface{}{
		"name": "Handed Lead", "source": "Website", "assigned_to": rep.ID,
	}, marketing.ID, marketing.Role)
	require.Equal(t, http.StatusCreated, doJSON(t, app, req, &lead).StatusCode)
	assert.Equal(t, int64(1), audits("lead", lead.Data.ID), "created for someone else")

	var prospect struct {
		Data models.Prospect `json:"data"`
	}
	req = testutil.AuthRequest(t, http.MethodPost, "/api/v1/prospects", map[string]interface{}{
		"name": "Own Prospect",
	}, marketing.ID, marketing.Role)
	require.Equal(t, http.StatusCreated, doJSON(t, app, req, &prospect).StatusCode)
	assert.Equal(t, int64(0), audits("prospect", prospect.Data.ID), "unassigned: nothing to log")

	var task struct {
		Data models.Task `json:"data"`
	}
	req = testutil.AuthRequest(t, http.MethodPost, "/api/v1/tasks", map[string]interface{}{
		"title": "Install on site", "due_date": "2026-12-10T09:00:00Z", "assigned_to": rep.ID,
	}, rep.ID, rep.Role)
	require.Equal(t, http.StatusCreated, doJSON(t, app, req, &task).StatusCode)
	assert.Equal(t, int64(0), audits("task", task.Data.ID), "for yourself: nothing to log")

	req = testutil.AuthRequest(t, http.MethodPatch, "/api/v1/tasks/"+itoa(task.Data.ID), map[string]interface{}{
		"title": "Install on site", "due_date": "2026-12-10T09:00:00Z", "assigned_to": ops.ID,
	}, rep.ID, rep.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
	assert.Equal(t, int64(1), audits("task", task.Data.ID), "handed to Operation")
}

// Production was merged into Operation (2026-12-05): the role can't be given
// any more, and the boot migration moves existing Production users over and
// signs them out once so the app reloads their role.
func TestProductionMergedIntoOperation(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	t.Run("Production is no longer a valid role", func(t *testing.T) {
		assert.False(t, models.IsValidRole(models.RoleProduction))
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/users", map[string]interface{}{
			"first_name": "Somchai", "last_name": "D", "email": "somchai.prod@igeargeek.com", "password": "Passw0rd!x",
			"role": "Production", "status": "active",
		}, admin.ID, admin.Role)
		var errBody sessionErrBody
		assert.Equal(t, http.StatusUnprocessableEntity, doJSON(t, app, req, &errBody).StatusCode)
		assert.True(t, errField(errBody, "role"))
	})

	t.Run("boot migration moves Production users to Operation", func(t *testing.T) {
		legacy := testutil.CreateUser(t, db, models.RoleSalesRep)
		require.NoError(t, db.Model(legacy).Updates(map[string]interface{}{"role": "Production", "token_version": 3}).Error)

		require.NoError(t, database.MergeProductionIntoOperation(db))
		require.NoError(t, database.MergeProductionIntoOperation(db), "a second run is a no-op")

		var stored models.User
		require.NoError(t, db.First(&stored, legacy.ID).Error)
		assert.Equal(t, models.RoleOperation, stored.Role)
		assert.Equal(t, 4, stored.TokenVersion, "signed out once, not on every boot")
		var left int64
		require.NoError(t, db.Model(&models.User{}).Where("role = ?", "Production").Count(&left).Error)
		assert.Zero(t, left)
	})
}
