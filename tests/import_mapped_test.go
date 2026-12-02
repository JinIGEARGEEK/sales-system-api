package apitests

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

const mappedImportPath = "/api/v1/companies/import/rows"

type mappedImportBody struct {
	Data struct {
		Companies struct {
			Created int `json:"created"`
			Updated int `json:"updated"`
		} `json:"companies"`
		Contacts struct {
			Created int `json:"created"`
			Updated int `json:"updated"`
		} `json:"contacts"`
		Skipped int `json:"skipped"`
		Failed  int `json:"failed"`
		Errors  []struct {
			Row     int    `json:"row"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"data"`
}

type mappedRow = map[string]interface{}

// mappedImport posts rows as user. One testutil.App per test: a second
// call would wait forever on the test DB lock the first holds.
func mappedImport(t *testing.T, app *fiber.App, user *models.User, rows []mappedRow) (*http.Response, mappedImportBody) {
	t.Helper()
	var body mappedImportBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, mappedImportPath, map[string]interface{}{"rows": rows}, user.ID, user.Role), &body)
	return resp, body
}

// TestImportMappedRows_DedupesLikeTheCSVImports guards that the generic
// import reuses the CSV imports' matching: a Company by website domain (and
// by name when a side has no website), a Contact by email within its
// Company — across rows already in the database and earlier rows in the file.
func TestImportMappedRows_DedupesLikeTheCSVImports(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	existing := &models.Company{Name: "Beta Inc", Website: "https://beta.com", Domain: "beta.com", Status: models.StatusActive}
	require.NoError(t, db.Create(existing).Error)
	require.NoError(t, db.Create(&models.Contact{CompanyID: existing.ID, Name: "Old Name", Email: "ann@beta.com", Phone: "021112222", Status: models.StatusActive}).Error)

	rows := []mappedRow{
		// Same domain as the stored Company: updated, name kept.
		{"row": 2, "company": mappedRow{"name": "Beta Incorporated", "website": "www.beta.com/about", "industry": "Finance"},
			"contact": mappedRow{"name": "Ann Lee", "email": "ANN@beta.com", "phone": ""}},
		// New Company, then a second row naming it again (no website).
		{"row": 3, "company": mappedRow{"name": "Gamma Co", "address": "1 Main Rd"},
			"contact": mappedRow{"name": "Gus", "email": "gus@gamma.co"}},
		{"row": 4, "company": mappedRow{"name": "  gamma co "},
			"contact": mappedRow{"name": "Gus Grant", "email": "gus@gamma.co", "phone": "0812345678"}},
		// Company only.
		{"row": 5, "company": mappedRow{"name": "Delta Ltd"}},
	}
	var body mappedImportBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, mappedImportPath, map[string]interface{}{"rows": rows}, admin.ID, admin.Role), &body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, body.Data.Companies.Created, "Gamma and Delta")
	assert.Equal(t, 2, body.Data.Companies.Updated, "Beta by domain, Gamma by name")
	assert.Equal(t, 1, body.Data.Contacts.Created, "Gus")
	assert.Equal(t, 2, body.Data.Contacts.Updated, "Ann by email, Gus again in the same file")
	assert.Zero(t, body.Data.Skipped)
	assert.Zero(t, body.Data.Failed)
	assert.Empty(t, body.Data.Errors)

	var beta models.Company
	require.NoError(t, db.First(&beta, existing.ID).Error)
	assert.Equal(t, "Beta Inc", beta.Name, "a matched Company keeps its name")
	assert.Equal(t, "Finance", beta.Industry)

	var ann models.Contact
	require.NoError(t, db.Where("company_id = ?", existing.ID).First(&ann).Error)
	assert.Equal(t, "Ann Lee", ann.Name)
	assert.Equal(t, "021112222", ann.Phone, "a blank phone keeps the stored one")

	var gamma models.Company
	require.NoError(t, db.Where("name = ?", "Gamma Co").First(&gamma).Error)
	require.NotNil(t, gamma.Address)
	assert.Equal(t, "1 Main Rd", *gamma.Address)
	var gammaContacts []models.Contact
	require.NoError(t, db.Where("company_id = ?", gamma.ID).Find(&gammaContacts).Error)
	require.Len(t, gammaContacts, 1)
	assert.Equal(t, "Gus Grant", gammaContacts[0].Name)
	assert.Equal(t, "0812345678", gammaContacts[0].Phone)

	var industry models.IndustryOption
	assert.NoError(t, db.Where("name = ?", "Finance").First(&industry).Error, "a new industry becomes an option, as on the Company form")
}

// TestImportMappedRows_InvalidRowsAreSkippedWithCodes guards the per-row
// validation: each bad row is reported with its own row number and code,
// nothing of it is written, and the valid rows are still imported.
func TestImportMappedRows_InvalidRowsAreSkippedWithCodes(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	require.NoError(t, db.Create(&models.JobTitleOption{Name: "Owner", IsActive: true}).Error)

	rows := []mappedRow{
		{"row": 7, "company": mappedRow{"name": "Bad Email Co"}, "contact": mappedRow{"name": "X", "email": "not-an-email"}},
		{"row": 3, "company": mappedRow{"name": ""}, "contact": mappedRow{"name": "Y"}},
		{"row": 4, "company": mappedRow{"name": "No Name Co"}, "contact": mappedRow{"email": "a@b.co"}},
		{"row": 5, "company": mappedRow{"name": "Bad Site Co", "website": "not a site"}},
		{"row": 6, "company": mappedRow{"name": "Bad Phone Co"}, "contact": mappedRow{"name": "Z", "phone": "call me"}},
		{"row": 8, "company": mappedRow{"name": "Bad Title Co"}, "contact": mappedRow{"name": "W", "role_title": "Wizard"}},
		{"row": 9, "company": mappedRow{"name": "Good Co"}, "contact": mappedRow{"name": "Good", "role_title": "owner"}},
	}
	var body mappedImportBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, mappedImportPath, map[string]interface{}{"rows": rows}, admin.ID, admin.Role), &body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, body.Data.Companies.Created)
	assert.Equal(t, 1, body.Data.Contacts.Created)
	assert.Equal(t, 6, body.Data.Skipped)
	require.Len(t, body.Data.Errors, 6)
	codes := map[int]string{}
	for i, e := range body.Data.Errors {
		codes[e.Row] = e.Code
		if i > 0 {
			assert.Less(t, body.Data.Errors[i-1].Row, e.Row, "errors are in row order")
		}
	}
	assert.Equal(t, map[int]string{
		3: "company_name_required", 4: "contact_name_required", 5: "invalid_website",
		6: "invalid_phone", 7: "invalid_email", 8: "invalid_role_title",
	}, codes)

	var count int64
	db.Model(&models.Company{}).Count(&count)
	assert.Equal(t, int64(1), count, "no invalid row wrote its Company")
	var good models.Contact
	require.NoError(t, db.Where("name = ?", "Good").First(&good).Error)
	assert.Equal(t, "Owner", good.RoleTitle, "the job title is stored in its canonical spelling")
}

// TestImportMappedRows_SaveFailureIsPerRow guards the savepoint per write: a
// Company the database refuses fails only its row, and a Contact the
// database refuses keeps its (already saved) Company.
func TestImportMappedRows_SaveFailureIsPerRow(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	for table, name := range map[string]string{"companies": "Rejected Co", "contacts": "Rejected Person"} {
		constraint := "test_reject_mapped_" + table
		require.NoError(t, db.Exec("ALTER TABLE "+table+" ADD CONSTRAINT "+constraint+" CHECK (name <> '"+name+"')").Error)
		t.Cleanup(func() { db.Exec("ALTER TABLE " + table + " DROP CONSTRAINT IF EXISTS " + constraint) })
	}

	rows := []mappedRow{
		{"row": 2, "company": mappedRow{"name": "Rejected Co"}, "contact": mappedRow{"name": "Someone"}},
		{"row": 3, "company": mappedRow{"name": "Kept Co"}, "contact": mappedRow{"name": "Rejected Person"}},
		{"row": 4, "company": mappedRow{"name": "Fine Co"}, "contact": mappedRow{"name": "Fine Person"}},
	}
	var body mappedImportBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, mappedImportPath, map[string]interface{}{"rows": rows}, admin.ID, admin.Role), &body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, body.Data.Companies.Created)
	assert.Equal(t, 1, body.Data.Contacts.Created)
	assert.Equal(t, 2, body.Data.Failed)
	require.Len(t, body.Data.Errors, 2)
	assert.Equal(t, 2, body.Data.Errors[0].Row)
	assert.Equal(t, "company_save_failed", body.Data.Errors[0].Code)
	assert.Equal(t, 3, body.Data.Errors[1].Row)
	assert.Equal(t, "contact_save_failed", body.Data.Errors[1].Code)
}

func TestImportMappedRows_RejectsEmptyAndOversizedBodies(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	resp, _ := mappedImport(t, app, admin, []mappedRow{})
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

	rows := make([]mappedRow, 5001)
	for i := range rows {
		rows[i] = mappedRow{"company": mappedRow{"name": "Co"}}
	}
	resp, _ = mappedImport(t, app, admin, rows)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestImportMappedRows_ProductionHasNoAccess(t *testing.T) {
	app, db := testutil.App(t)
	user := testutil.CreateUser(t, db, models.RoleProduction)
	rows := []mappedRow{{"company": mappedRow{"name": "Co"}}}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, mappedImportPath, map[string]interface{}{"rows": rows}, user.ID, user.Role), nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}
