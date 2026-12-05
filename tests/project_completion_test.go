package apitests

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// completeProjectRequest builds POST /projects/:id/complete; an empty
// filename sends no file part.
func completeProjectRequest(t *testing.T, projectID uint, note, filename string, token string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	require.NoError(t, w.WriteField("note", note))
	if filename != "" {
		part, err := w.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, err = part.Write([]byte("%PDF-1.4 signed delivery note"))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+itoa(projectID)+"/complete", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// Closing a job (2026-12-05): Completed needs a note (the evidence file is optional),
// through POST /projects/:id/complete only, for Sales roles and Production.
func TestProjectComplete(t *testing.T) {
	app, db := testutil.App(t)
	company := seedCompany(t, db)
	newProject := func(status models.ProjectStatus) *models.Project {
		p := &models.Project{CompanyID: company.ID, Name: "Website Revamp", Status: status}
		require.NoError(t, db.Create(p).Error)
		return p
	}

	t.Run("a plain PATCH or create can't set Completed", func(t *testing.T) {
		admin := testutil.CreateUser(t, db, models.RoleAdmin)
		project := newProject(models.ProjectStatusInProgress)
		var body struct {
			Error struct {
				Fields map[string][]string `json:"fields"`
			} `json:"error"`
		}
		req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/projects/"+itoa(project.ID), map[string]interface{}{"status": "Completed"}, admin.ID, admin.Role)
		resp := doJSON(t, app, req, &body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, []string{"requires_completion_evidence"}, body.Error.Fields["status"])

		create := testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies/"+itoa(company.ID)+"/projects", map[string]interface{}{"name": "Done already", "status": "Completed"}, admin.ID, admin.Role)
		assert.Equal(t, http.StatusUnprocessableEntity, doJSON(t, app, create, nil).StatusCode)
	})

	t.Run("a note is required, the evidence file isn't", func(t *testing.T) {
		rep := testutil.CreateUser(t, db, models.RoleSalesRep)
		project := newProject(models.ProjectStatusInProgress)
		token := testutil.Token(t, rep.ID, rep.Role)
		var body struct {
			Error struct {
				Fields map[string][]string `json:"fields"`
			} `json:"error"`
		}
		resp := doJSON(t, app, completeProjectRequest(t, project.ID, "  ", "", token), &body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Contains(t, body.Error.Fields, "note")
		assert.NotContains(t, body.Error.Fields, "file")

		var out struct {
			Data models.Project `json:"data"`
		}
		resp = doJSON(t, app, completeProjectRequest(t, project.ID, "Small fix, confirmed by phone", "", token), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, models.ProjectStatusCompleted, out.Data.Status)
		assert.Nil(t, out.Data.CompletionFileURL)
	})

	for _, role := range []models.Role{models.RoleSalesRep, models.RoleProduction} {
		t.Run(string(role)+" closes the job with evidence", func(t *testing.T) {
			user := testutil.CreateUser(t, db, role)
			project := newProject(models.ProjectStatusInProgress)
			var out struct {
				Data models.Project `json:"data"`
			}
			resp := doJSON(t, app, completeProjectRequest(t, project.ID, "Delivered and signed off by the customer", "acceptance.pdf", testutil.Token(t, user.ID, user.Role)), &out)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, models.ProjectStatusCompleted, out.Data.Status)
			assert.Equal(t, "Delivered and signed off by the customer", out.Data.CompletionNote)
			require.NotNil(t, out.Data.CompletionFileURL)
			require.NotNil(t, out.Data.CompletionFileName)
			assert.Equal(t, "acceptance.pdf", *out.Data.CompletionFileName)
			require.NotNil(t, out.Data.CompletedAt)
			require.NotNil(t, out.Data.CompletedBy)
			assert.Equal(t, user.ID, *out.Data.CompletedBy)

			// Already completed: 409.
			again := completeProjectRequest(t, project.ID, "again", "again.pdf", testutil.Token(t, user.ID, user.Role))
			assert.Equal(t, http.StatusConflict, doJSON(t, app, again, nil).StatusCode)
		})
	}

	t.Run("reopening clears completed_at but keeps the evidence", func(t *testing.T) {
		admin := testutil.CreateUser(t, db, models.RoleAdmin)
		project := newProject(models.ProjectStatusInProgress)
		token := testutil.Token(t, admin.ID, admin.Role)
		require.Equal(t, http.StatusOK, doJSON(t, app, completeProjectRequest(t, project.ID, "done", "handover.pdf", token), nil).StatusCode)

		var out struct {
			Data models.Project `json:"data"`
		}
		req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/projects/"+itoa(project.ID), map[string]interface{}{"status": "In Progress"}, admin.ID, admin.Role)
		require.Equal(t, http.StatusOK, doJSON(t, app, req, &out).StatusCode)
		assert.Nil(t, out.Data.CompletedAt)
		assert.Nil(t, out.Data.CompletedBy)
		assert.NotNil(t, out.Data.CompletionFileURL)
	})

	t.Run("a cancelled project must be reopened first", func(t *testing.T) {
		admin := testutil.CreateUser(t, db, models.RoleAdmin)
		project := newProject(models.ProjectStatusCancelled)
		resp := doJSON(t, app, completeProjectRequest(t, project.ID, "done", "a.pdf", testutil.Token(t, admin.ID, admin.Role)), nil)
		assert.Equal(t, http.StatusConflict, resp.StatusCode)
	})
}
