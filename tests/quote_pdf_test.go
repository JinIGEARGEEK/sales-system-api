package apitests

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// The Quote PDF letterhead lives on the settings singleton: PATCH saves and
// normalizes it, keeps omitted fields, and validates branch code / email /
// length (FR-CRM-042).
func TestSettingsUpdate_CompanyProfile(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	patch := func(body map[string]interface{}) *http.Response {
		body["quarterly_sales_target"] = 3000000
		body["annual_revenue_goal"] = 12000000
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/settings", body, admin.ID, admin.Role), nil)
	}

	resp := patch(map[string]interface{}{
		"company_name":        "  บริษัท ตัวอย่าง จำกัด  ",
		"company_tax_id":      "0-1055-55555-55-5",
		"company_branch_code": "00000",
		"company_email":       "sales@example.com",
		"quote_terms":         "ยืนราคา 30 วัน",
	})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	saved := utils.GetAppSettings(db).CompanyProfile
	assert.Equal(t, "บริษัท ตัวอย่าง จำกัด", saved.CompanyName, "trimmed")
	assert.Equal(t, "0105555555555", saved.CompanyTaxID, "normalized like a Company's tax ID")
	assert.Equal(t, "00000", saved.CompanyBranchCode)
	assert.Equal(t, "ยืนราคา 30 วัน", saved.QuoteTerms)

	var entries []models.AuditLogEntry
	require.NoError(t, db.Where("entity_type = ? AND action = ?", "settings", "updated").Find(&entries).Error)
	require.NotEmpty(t, entries)
	assert.Contains(t, entries[len(entries)-1].After, "company_profile")

	// Omitted fields are kept; "" clears one.
	require.Equal(t, http.StatusOK, patch(map[string]interface{}{"company_email": ""}).StatusCode)
	saved = utils.GetAppSettings(db).CompanyProfile
	assert.Equal(t, "", saved.CompanyEmail)
	assert.Equal(t, "บริษัท ตัวอย่าง จำกัด", saved.CompanyName)

	for field, value := range map[string]string{
		"company_branch_code": "1",
		"company_email":       "not-an-email",
		"company_name":        strings.Repeat("ก", 201),
	} {
		resp := patch(map[string]interface{}{field: value})
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, field)
	}
	assert.Equal(t, "บริษัท ตัวอย่าง จำกัด", utils.GetAppSettings(db).CompanyName, "a rejected PATCH changes nothing")
}

func TestQuoteExportPDF(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	deal := seedDeal(t, db, &rep.ID)
	require.NoError(t, db.Model(&models.AppSettings{}).Where("id = 1").
		Updates(map[string]interface{}{"company_name": "บริษัท ไอ เกียร์ กีค จำกัด", "quote_terms": "ราคานี้ยืนราคา 30 วัน"}).Error)

	number := "QT2026120001"
	quote := models.Quote{
		DealID: deal.ID, Number: &number, Status: models.QuoteStatusSent,
		PriceType: models.QuotePriceTypeExclTax, VatEnabled: true, WhtEnabled: true, WhtRate: 3,
		Items: models.JSONItems{{Description: "ค่าพัฒนาระบบ", Qty: 1, Price: 100000}, {Description: "ค่าดูแลรายเดือน", Qty: 12, Price: 5000, DiscountPercent: 10}},
	}
	require.NoError(t, db.Create(&quote).Error)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/quotes/"+itoa(quote.ID)+"/export-pdf", nil, rep.ID, rep.Role), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/pdf", resp.Header.Get("Content-Type"))
	assert.Contains(t, resp.Header.Get("Content-Disposition"), `filename="quote-`+itoa(quote.ID)+`.pdf"`)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(body, []byte("%PDF-")))
	assert.Contains(t, strings.ToLower(string(body)), "sarabun", "Thai-capable font embedded")

	missing := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/quotes/999999/export-pdf", nil, rep.ID, rep.Role), nil)
	assert.Equal(t, http.StatusNotFound, missing.StatusCode)
}
