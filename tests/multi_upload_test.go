package apitests

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/uploads"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// multiFileRequest builds a multipart request with fields and one `file`
// part per name (".pdf" names get PDF bytes, anything else plain text).
func multiFileRequest(t *testing.T, method, path string, fields map[string]string, names []string, token string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, w.WriteField(k, v))
	}
	for _, name := range names {
		part, err := w.CreateFormFile("file", name)
		require.NoError(t, err)
		_, err = part.Write([]byte("%PDF-1.4 evidence " + name))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func pdfNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "doc" + itoa(uint(i+1)) + ".pdf"
	}
	return out
}

// TestAttachmentCreate_MultipleFiles guards POST /attachments with 1–5
// repeated `file` parts: several return an array in upload order, more than
// five is a 422, and one bad file saves nothing.
func TestAttachmentCreate_MultipleFiles(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	company := seedCompany(t, db)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	token := testutil.Token(t, rep.ID, rep.Role)
	fields := map[string]string{"related_type": "company", "related_id": itoa(company.ID), "category": "Support", "caption": "Site photos"}
	count := func() int64 {
		var n int64
		require.NoError(t, db.Model(&models.Attachment{}).Where("related_type = ? AND related_id = ?", "company", company.ID).Count(&n).Error)
		return n
	}

	t.Run("one file keeps the single-object response", func(t *testing.T) {
		var out struct {
			Data models.Attachment `json:"data"`
		}
		resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", fields, []string{"one.pdf"}, token), &out)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		assert.Equal(t, "one.pdf", out.Data.FileName)
	})

	t.Run("five files return the list in order", func(t *testing.T) {
		before, stored := count(), storage.Len()
		var out struct {
			Data []models.Attachment `json:"data"`
		}
		resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", fields, pdfNames(5), token), &out)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		require.Len(t, out.Data, 5)
		for i, a := range out.Data {
			assert.Equal(t, pdfNames(5)[i], a.FileName)
			require.NotNil(t, a.Caption)
			assert.Equal(t, "Site photos", *a.Caption)
			assert.Equal(t, rep.ID, a.UploadedByID)
		}
		assert.Equal(t, before+5, count())
		assert.Equal(t, stored+5, storage.Len())
	})

	t.Run("six files are rejected and nothing is stored", func(t *testing.T) {
		before, stored := count(), storage.Len()
		resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", fields, pdfNames(6), token), nil)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, before, count())
		assert.Equal(t, stored, storage.Len())
	})

	t.Run("one unsupported file saves none of them", func(t *testing.T) {
		before, stored := count(), storage.Len()
		resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, "/api/v1/attachments", fields, []string{"a.pdf", "b.pdf", "evil.exe"}, token), nil)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Equal(t, before, count())
		assert.Equal(t, stored, storage.Len(), "files saved before the bad one are removed")
	})
}

// TestProjectComplete_MultipleEvidenceFiles guards job closure with up to
// five evidence files: all are kept in completion_files, the legacy single
// fields mirror the first, more than five is a 422, and a later closure
// with new files replaces (and deletes) the earlier ones.
func TestProjectComplete_MultipleEvidenceFiles(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	company := seedCompany(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	token := testutil.Token(t, admin.ID, admin.Role)
	project := &models.Project{CompanyID: company.ID, Name: "Install", Status: models.ProjectStatusInProgress}
	require.NoError(t, db.Create(project).Error)
	path := "/api/v1/projects/" + itoa(project.ID) + "/complete"
	note := map[string]string{"note": "Installed and signed off"}

	resp := doJSON(t, app, multiFileRequest(t, http.MethodPost, path, note, pdfNames(6), token), nil)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, 0, storage.Len())

	var out struct {
		Data models.Project `json:"data"`
	}
	resp = doJSON(t, app, multiFileRequest(t, http.MethodPost, path, note, pdfNames(3), token), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, out.Data.CompletionFiles, 3)
	for i, f := range out.Data.CompletionFiles {
		assert.Equal(t, pdfNames(3)[i], f.Name)
	}
	require.NotNil(t, out.Data.CompletionFileURL)
	assert.Equal(t, out.Data.CompletionFiles[0].URL, *out.Data.CompletionFileURL)
	assert.Equal(t, "doc1.pdf", *out.Data.CompletionFileName)
	first := append(models.CompletionFiles{}, out.Data.CompletionFiles...)

	// Every evidence file downloads under its own name.
	for _, f := range first {
		get := testutil.AuthRequest(t, http.MethodGet, f.URL, nil, admin.ID, admin.Role)
		getResp, err := app.Test(get, -1)
		require.NoError(t, err)
		body, _ := io.ReadAll(getResp.Body)
		getResp.Body.Close()
		require.Equal(t, http.StatusOK, getResp.StatusCode, f.Name)
		assert.Equal(t, "%PDF-1.4 evidence "+f.Name, string(body))
		assert.Contains(t, getResp.Header.Get("Content-Disposition"), f.Name)
	}

	// Reopen, then close again with one new file: the three earlier ones go.
	reopen := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/projects/"+itoa(project.ID), map[string]interface{}{"status": "In Progress"}, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, reopen, nil).StatusCode)
	resp = doJSON(t, app, multiFileRequest(t, http.MethodPost, path, note, []string{"final.pdf"}, token), &out)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, out.Data.CompletionFiles, 1)
	assert.Equal(t, "final.pdf", out.Data.CompletionFiles[0].Name)
	assert.Equal(t, 1, storage.Len())
	for _, f := range first {
		key, ok := utils.UploadKeyFromURL(f.URL)
		require.True(t, ok)
		assert.False(t, storage.Has(key), f.Name)
	}
}

// TestStorageCleanup_KeepsProjectEvidence guards that the orphan sweep
// counts a Project's evidence files (the list and the legacy single column)
// as referenced.
func TestStorageCleanup_KeepsProjectEvidence(t *testing.T) {
	storage := utils.NewMemoryStorage()
	_, db := testutil.AppWithStorage(t, storage)
	now := time.Now()
	storage.Now = func() time.Time { return now.Add(-48 * time.Hour) }
	k := func(n string) string { return "1700000000000000000-00000000-0000-4000-8000-0000000000" + n + ".pdf" }
	for _, n := range []string{"01", "02", "03", "04"} {
		storage.Put(k(n), []byte("x"))
	}
	company := seedCompany(t, db)
	legacy := utils.UploadURL(k("01"))
	require.NoError(t, db.Create(&models.Project{CompanyID: company.ID, Name: "Old closure", Status: models.ProjectStatusCompleted, CompletionFileURL: &legacy}).Error)
	require.NoError(t, db.Create(&models.Project{CompanyID: company.ID, Name: "New closure", Status: models.ProjectStatusCompleted,
		CompletionFiles: models.CompletionFiles{{URL: utils.UploadURL(k("02")), Name: "a.pdf"}, {URL: utils.UploadURL(k("03")), Name: "b.pdf"}}}).Error)

	rep, err := uploads.Cleanup(context.Background(), db, storage, uploads.Options{MinAge: uploads.DefaultMinAge, Now: now, Apply: true})
	require.NoError(t, err)
	assert.Equal(t, 3, rep.Referenced)
	assert.Equal(t, []string{k("04")}, rep.Orphans)
	for _, n := range []string{"01", "02", "03"} {
		assert.True(t, storage.Has(k(n)), n)
	}
}

// TestProjectEvidence_LegacySingleFile guards projects closed before the
// evidence list existed: startup copies completion_file_url into
// completion_files, and the file still downloads.
func TestProjectEvidence_LegacySingleFile(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	company := seedCompany(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	key := "1700000000000000000-00000000-0000-4000-8000-000000000001.pdf"
	storage.Put(key, []byte("%PDF-1.4 old evidence"))
	url, name := utils.UploadURL(key), "signed.pdf"
	project := &models.Project{CompanyID: company.ID, Name: "Old job", Status: models.ProjectStatusCompleted, CompletionFileURL: &url, CompletionFileName: &name}
	require.NoError(t, db.Create(project).Error)
	require.NoError(t, db.Model(project).UpdateColumn("completion_files", "[]").Error)

	get := func() *http.Response {
		resp, err := app.Test(testutil.AuthRequest(t, http.MethodGet, url, nil, admin.ID, admin.Role), -1)
		require.NoError(t, err)
		resp.Body.Close()
		return resp
	}
	resp := get()
	require.Equal(t, http.StatusOK, resp.StatusCode, "served from the legacy column alone")
	assert.Contains(t, resp.Header.Get("Content-Disposition"), name)

	require.NoError(t, database.BackfillProjectCompletionFiles(db))
	require.NoError(t, database.BackfillProjectCompletionFiles(db), "re-runnable")
	var got models.Project
	require.NoError(t, db.First(&got, project.ID).Error)
	assert.Equal(t, models.CompletionFiles{{URL: url, Name: name}}, got.CompletionFiles)
	assert.Equal(t, http.StatusOK, get().StatusCode)
}
