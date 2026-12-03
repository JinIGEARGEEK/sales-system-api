package apitests

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	dlKeyPDF = "1700000000000000000-00000000-0000-4000-8000-0000000000a1.pdf"
	dlKeyPNG = "1700000000000000000-00000000-0000-4000-8000-0000000000a2.png"
	dlKeyQT  = "1700000000000000000-00000000-0000-4000-8000-0000000000a3.pdf"
	dlKeyCT  = "1700000000000000000-00000000-0000-4000-8000-0000000000a4.pdf"
	dlOrphan = "1700000000000000000-00000000-0000-4000-8000-0000000000a5.pdf"
)

func download(t *testing.T, app interface {
	Test(*http.Request, ...int) (*http.Response, error)
}, key string, user *models.User) (*http.Response, []byte) {
	t.Helper()
	resp, err := app.Test(testutil.AuthRequest(t, http.MethodGet, utils.UploadURL(key), nil, user.ID, user.Role), -1)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, body
}

func TestFileDownload_NameDispositionAndAccess(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	production := testutil.CreateUser(t, db, models.RoleProduction)
	company := seedCompany(t, db)
	deal := seedDeal(t, db, &rep.ID)

	for _, k := range []string{dlKeyPDF, dlKeyPNG, dlKeyQT, dlKeyCT, dlOrphan} {
		storage.Put(k, []byte("data-"+k))
	}
	pdfURL, pngURL, qtURL, ctURL := utils.UploadURL(dlKeyPDF), utils.UploadURL(dlKeyPNG), utils.UploadURL(dlKeyQT), utils.UploadURL(dlKeyCT)
	require.NoError(t, db.Create(&models.Attachment{RelatedType: models.AttachmentRelatedCompany, RelatedID: company.ID, Category: "Proposal",
		FileName: "ใบเสนอราคา ACME.pdf", FileURL: &pdfURL, UploadedByID: rep.ID}).Error)
	require.NoError(t, db.Create(&models.Attachment{RelatedType: models.AttachmentRelatedDeal, RelatedID: deal.ID, Category: "Proposal",
		FileName: "site photo", FileURL: &pngURL, UploadedByID: rep.ID}).Error)
	qName := "Quotation-ACME.pdf"
	require.NoError(t, db.Create(&models.Quote{DealID: deal.ID, Items: models.JSONItems{}, Status: models.QuoteStatusDraft, FileName: &qName, FileURL: &qtURL}).Error)
	contract := models.Contract{DealID: deal.ID, Status: models.ContractStatusDraft, SignedFileURL: &ctURL}
	require.NoError(t, db.Create(&contract).Error)

	t.Run("original name, Thai encoded, downloads", func(t *testing.T) {
		resp, body := download(t, app, dlKeyPDF, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "data-"+dlKeyPDF, string(body))
		cd := resp.Header.Get("Content-Disposition")
		assert.Contains(t, cd, "attachment;")
		assert.Contains(t, cd, "filename*=UTF-8''%E0%B9%83%E0%B8%9A")
		assert.Contains(t, cd, `filename="__________ ACME.pdf"`)
		assert.Equal(t, "application/pdf", resp.Header.Get("Content-Type"))
		assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	})

	t.Run("image opens inline, extension added to a bare name", func(t *testing.T) {
		resp, _ := download(t, app, dlKeyPNG, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, `inline; filename="site photo.png"`, resp.Header.Get("Content-Disposition"))
		assert.Equal(t, "image/png", resp.Header.Get("Content-Type"))
	})

	t.Run("quote and contract names", func(t *testing.T) {
		resp, _ := download(t, app, dlKeyQT, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, `attachment; filename=Quotation-ACME.pdf`, resp.Header.Get("Content-Disposition"))
		resp, _ = download(t, app, dlKeyCT, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, `attachment; filename=contract-`+itoa(contract.ID)+`-signed.pdf`, resp.Header.Get("Content-Disposition"))
	})

	t.Run("record access applies", func(t *testing.T) {
		for _, k := range []string{dlKeyPNG, dlKeyQT, dlKeyCT} {
			resp, _ := download(t, app, k, production)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode, "Production can't open deal files: %s", k)
		}
	})

	t.Run("a file no record points to is 404", func(t *testing.T) {
		resp, _ := download(t, app, dlOrphan, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("a deleted deal's files are 404", func(t *testing.T) {
		require.NoError(t, db.Delete(deal).Error)
		resp, _ := download(t, app, dlKeyQT, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}
