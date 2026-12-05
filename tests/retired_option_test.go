package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// retireOption adds an option row and deactivates it (gorm's default:true
// would override an IsActive: false on create). Config tables aren't
// truncated between tests, so the row is hard-deleted afterwards.
func retireOption[T any](t *testing.T, db *gorm.DB, row *T, name string) {
	t.Helper()
	require.NoError(t, db.Create(row).Error)
	require.NoError(t, db.Model(row).Update("is_active", false).Error)
	t.Cleanup(func() { db.Unscoped().Where("name = ?", name).Delete(new(T)) })
}

// A record still holding an option an Admin has since deactivated stays
// editable: only a changed value is checked against the active list.
func TestRetiredOption_KeepsRecordEditable(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)

	t.Run("contact job title", func(t *testing.T) {
		retireOption(t, db, &models.JobTitleOption{Name: "Retired Title"}, "Retired Title")
		retireOption(t, db, &models.JobTitleOption{Name: "Other Retired"}, "Other Retired")
		company := seedCompany(t, db)
		contact := seedContact(t, db, company.ID)
		require.NoError(t, db.Model(contact).Update("role_title", "Retired Title").Error)

		put := func(title string) int {
			req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/contacts/"+itoa(contact.ID), map[string]interface{}{
				"name": "Jane Doe", "phone": "02-123-4567 ต่อ 101", "role_title": title,
			}, admin.ID, admin.Role)
			return doJSON(t, app, req, nil).StatusCode
		}
		assert.Equal(t, http.StatusOK, put("Retired Title"), "unchanged retired title")
		assert.Equal(t, http.StatusUnprocessableEntity, put("Other Retired"), "newly picked retired title")
	})

	t.Run("company size", func(t *testing.T) {
		retireOption(t, db, &models.CompanySizeOption{Name: "Retired Size"}, "Retired Size")
		company := seedCompany(t, db)
		require.NoError(t, db.Model(company).Update("size", "Retired Size").Error)

		req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/companies/"+itoa(company.ID), map[string]interface{}{
			"name": "Acme Corp", "size": "Retired Size", "website": "https://www.facebook.com/acme",
		}, admin.ID, admin.Role)
		assert.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
	})
}

// A Facebook page, LINE OA or marketplace shop is many companies' website:
// it never makes two companies duplicates.
func TestCompanyWebsite_SharedHostIsNotADuplicate(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	create := func(name, website string) int {
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies", map[string]interface{}{
			"name": name, "website": website,
		}, admin.ID, admin.Role)
		return doJSON(t, app, req, nil).StatusCode
	}
	assert.Equal(t, http.StatusCreated, create("Shop A", "https://www.facebook.com/shopA"))
	assert.Equal(t, http.StatusCreated, create("Shop B", "https://facebook.com/shopB"))
	assert.Equal(t, http.StatusCreated, create("Own Site", "https://ownsite.co.th"))
	assert.Equal(t, http.StatusConflict, create("Own Site Again", "https://www.ownsite.co.th/about"))
}
