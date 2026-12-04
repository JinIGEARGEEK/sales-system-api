package apitests

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/uploads"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

func storedKey(t *testing.T, fileURL *string) string {
	t.Helper()
	require.NotNil(t, fileURL)
	key, ok := utils.UploadKeyFromURL(*fileURL)
	require.True(t, ok, "file_url %q is an upload URL", *fileURL)
	return key
}

func TestAttachmentDelete_RemovesStoredFile(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	company := seedCompany(t, db)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	token := testutil.Token(t, rep.ID, rep.Role)

	var created struct {
		Data models.Attachment `json:"data"`
	}
	resp := doJSON(t, app, multipartAttachmentRequest(t, company.ID, "proposal.pdf", []byte("%PDF-1.4 test"), token), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	key := storedKey(t, created.Data.FileURL)
	require.True(t, storage.Has(key))

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/attachments/"+itoa(created.Data.ID), nil, rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.False(t, storage.Has(key), "the uploaded file is deleted with the attachment")
}

func TestAttachmentDelete_ExternalLinkAndForbiddenLeaveFilesAlone(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	company := seedCompany(t, db)
	owner := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)

	var created struct {
		Data models.Attachment `json:"data"`
	}
	resp := doJSON(t, app, multipartAttachmentRequest(t, company.ID, "proposal.pdf", []byte("%PDF-1.4 test"), testutil.Token(t, owner.ID, owner.Role)), &created)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	key := storedKey(t, created.Data.FileURL)

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/attachments/"+itoa(created.Data.ID), nil, other.ID, other.Role), nil)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.True(t, storage.Has(key), "a refused delete keeps the file")

	link := "https://docs.google.com/document/d/abc"
	ext := models.Attachment{RelatedType: models.AttachmentRelatedCompany, RelatedID: company.ID, Category: "Proposal", FileName: "Doc", ExternalURL: &link, UploadedByID: owner.ID}
	require.NoError(t, db.Create(&ext).Error)
	before := storage.Len()
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/attachments/"+itoa(ext.ID), nil, owner.ID, owner.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, before, storage.Len(), "deleting a link touches no stored file")
}

func TestQuoteDelete_RemovesUploadedPDF(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	token := testutil.Token(t, admin.ID, admin.Role)
	deal := seedDeal(t, db, nil)

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddPage()
	pdf.SetFont("Arial", "", 12)
	pdf.Cell(40, 10, "Quote")
	var buf bytes.Buffer
	require.NoError(t, pdf.Output(&buf))

	var out quoteEnvelope
	resp := doJSON(t, app, multipartQuoteUploadRequest(t, deal.ID, "quote.pdf", buf.Bytes(), token), &out)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	key := storedKey(t, out.Data.FileURL)
	require.True(t, storage.Has(key))

	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodDelete, "/api/v1/quotes/"+itoa(out.Data.ID), nil, admin.ID, admin.Role), nil)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.False(t, storage.Has(key))
}

func TestContractUpload_ReplacedFileIsRemoved(t *testing.T) {
	storage := utils.NewMemoryStorage()
	app, db := testutil.AppWithStorage(t, storage)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)

	// A draft that already carries a file (e.g. set signed and back by a
	// legacy flow): uploading the signed document replaces it.
	oldKey := "1700000000000000000-00000000-0000-4000-8000-000000000001.pdf"
	storage.Put(oldKey, []byte("%PDF-1.4 old"))
	oldURL := utils.UploadURL(oldKey)
	contract := models.Contract{DealID: deal.ID, Status: models.ContractStatusDraft, SignedFileURL: &oldURL}
	require.NoError(t, db.Create(&contract).Error)

	resp := doJSON(t, app, contractUploadRequest(t, contract.ID, testutil.Token(t, admin.ID, admin.Role)), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	saved := storedContract(t, db, contract.ID)
	newKey := storedKey(t, saved.SignedFileURL)
	assert.True(t, storage.Has(newKey))
	assert.False(t, storage.Has(oldKey), "the replaced file is deleted")

	// Signed now: a second upload is refused and must not leave its file behind.
	before := storage.Len()
	resp = doJSON(t, app, contractUploadRequest(t, contract.ID, testutil.Token(t, admin.ID, admin.Role)), nil)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, before, storage.Len())
}

func TestStorageCleanup_DeletesOnlyOldUnreferencedUploads(t *testing.T) {
	storage := utils.NewMemoryStorage()
	_, db := testutil.AppWithStorage(t, storage)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)

	put := func(key string, at time.Time) {
		storage.Now = func() time.Time { return at }
		storage.Put(key, []byte("x"))
	}
	k := func(n string) string { return "1700000000000000000-00000000-0000-4000-8000-0000000000" + n + ".pdf" }
	put(k("01"), old)                 // attachment's file
	put(k("02"), old)                 // quote's file
	put(k("03"), old)                 // contract's signed file
	put(k("04"), old)                 // orphan
	put(k("05"), now.Add(-time.Hour)) // unreferenced but too new
	put("backups/db.sql", old)        // not ours

	company := seedCompany(t, db)
	deal := seedDeal(t, db, nil)
	u1, u2, u3 := utils.UploadURL(k("01")), utils.UploadURL(k("02")), utils.UploadURL(k("03"))
	require.NoError(t, db.Create(&models.Attachment{RelatedType: models.AttachmentRelatedCompany, RelatedID: company.ID, Category: "Proposal", FileName: "a.pdf", FileURL: &u1}).Error)
	require.NoError(t, db.Create(&models.Quote{DealID: deal.ID, Items: models.JSONItems{}, Status: models.QuoteStatusDraft, FileURL: &u2}).Error)
	require.NoError(t, db.Create(&models.Contract{DealID: deal.ID, Status: models.ContractStatusDraft, SignedFileURL: &u3}).Error)

	opts := uploads.Options{MinAge: uploads.DefaultMinAge, Now: now}
	rep, err := uploads.Cleanup(context.Background(), db, storage, opts)
	require.NoError(t, err)
	assert.Equal(t, 6, rep.Scanned)
	assert.Equal(t, 3, rep.Referenced)
	assert.Equal(t, 1, rep.TooNew)
	assert.Equal(t, 1, rep.Foreign)
	assert.Equal(t, []string{k("04")}, rep.Orphans)
	assert.Equal(t, 6, storage.Len(), "a dry run deletes nothing")

	opts.Apply = true
	rep, err = uploads.Cleanup(context.Background(), db, storage, opts)
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Deleted)
	assert.False(t, storage.Has(k("04")))
	for _, keep := range []string{k("01"), k("02"), k("03"), k("05"), "backups/db.sql"} {
		assert.True(t, storage.Has(keep), keep)
	}
}
