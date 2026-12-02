package apitests

import (
	"encoding/csv"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// Custom fields on Deals/Companies/Contacts — FR-CRM-081.

type cfErrOut struct {
	Error struct {
		Code    string              `json:"code"`
		Message string              `json:"message"`
		Fields  map[string][]string `json:"fields"`
	} `json:"error"`
}

type cfRecordOut struct {
	Data struct {
		ID           uint                   `json:"id"`
		CustomFields map[string]interface{} `json:"custom_fields"`
	} `json:"data"`
	cfErrOut
}

func seedCustomField(t *testing.T, db *gorm.DB, def models.CustomFieldDefinition) models.CustomFieldDefinition {
	t.Helper()
	if def.Label == "" {
		def.Label = def.Key
	}
	active := def.IsActive
	def.IsActive = true
	require.NoError(t, db.Create(&def).Error)
	if !active {
		require.NoError(t, db.Model(&def).Update("is_active", false).Error)
		def.IsActive = false
	}
	return def
}

// seedDealCustomFields defines one Deal field of every type (all active,
// "budget_code" required).
func seedDealCustomFields(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "budget_code", Type: "text", Required: true, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "notes_long", Type: "long_text", IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "seats", Type: "number", IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "go_live", Type: "date", IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "tier", Type: "select", Options: pq.StringArray{"Gold", "Silver"}, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "nda", Type: "checkbox", IsActive: true})
}

func cfDealPutBody(d *models.Deal) map[string]interface{} {
	return map[string]interface{}{
		"company_id": d.CompanyID, "contact_id": d.ContactID, "title": d.Title, "value": d.Value,
		"stage": d.Stage, "status": d.Status,
	}
}

func putDeal(t *testing.T, app *fiber.App, user *models.User, id uint, body map[string]interface{}) (*http.Response, cfRecordOut) {
	t.Helper()
	var out cfRecordOut
	req := testutil.AuthRequest(t, http.MethodPut, "/api/v1/deals/"+itoa(id), body, user.ID, user.Role)
	resp := doJSON(t, app, req, &out)
	return resp, out
}

func storedDealCustomFields(t *testing.T, db *gorm.DB, id uint) models.CustomFieldValues {
	t.Helper()
	var d models.Deal
	require.NoError(t, db.First(&d, id).Error)
	return d.CustomFields
}

func TestCustomFields_DefinitionCRUDAndRoles(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	post := func(user *models.User, body map[string]interface{}) (*http.Response, struct {
		Data models.CustomFieldDefinition `json:"data"`
		cfErrOut
	}) {
		var out struct {
			Data models.CustomFieldDefinition `json:"data"`
			cfErrOut
		}
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/admin/custom-fields", body, user.ID, user.Role)
		return doJSON(t, app, req, &out), out
	}

	resp, _ := post(rep, map[string]interface{}{"entity": "deal", "key": "x", "label": "X", "type": "text"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "writes are Admin only")

	resp, created := post(admin, map[string]interface{}{
		"entity": "deal", "key": "tier", "label": " Tier ", "type": "select", "options": []string{" Gold ", "Silver", ""}, "sort_order": 2,
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode, created.Error.Message)
	assert.Equal(t, "Tier", created.Data.Label)
	assert.Equal(t, pq.StringArray{"Gold", "Silver"}, created.Data.Options)
	assert.True(t, created.Data.IsActive)

	cases := []struct {
		name  string
		body  map[string]interface{}
		field string
		code  string
	}{
		{"duplicate key", map[string]interface{}{"entity": "deal", "key": "tier", "label": "T", "type": "text"}, "key", "duplicate"},
		{"bad key", map[string]interface{}{"entity": "deal", "key": "Bad Key", "label": "T", "type": "text"}, "key", "invalid"},
		{"bad entity", map[string]interface{}{"entity": "lead", "key": "k", "label": "T", "type": "text"}, "entity", "invalid"},
		{"bad type", map[string]interface{}{"entity": "deal", "key": "k", "label": "T", "type": "json"}, "type", "invalid"},
		{"no label", map[string]interface{}{"entity": "deal", "key": "k", "type": "text"}, "label", "required"},
		{"select without options", map[string]interface{}{"entity": "deal", "key": "k", "label": "T", "type": "select"}, "options", "required"},
		{"duplicate options", map[string]interface{}{"entity": "deal", "key": "k", "label": "T", "type": "select", "options": []string{"A", "a"}}, "options", "invalid"},
		{"required checkbox", map[string]interface{}{"entity": "deal", "key": "k", "label": "T", "type": "checkbox", "required": true}, "required", "invalid"},
	}
	for _, tc := range cases {
		resp, out := post(admin, tc.body)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, tc.name)
		assert.Equal(t, []string{tc.code}, out.Error.Fields[tc.field], tc.name)
	}

	// The same key on another entity is fine.
	resp, _ = post(admin, map[string]interface{}{"entity": "company", "key": "tier", "label": "Tier", "type": "text"})
	assert.Equal(t, http.StatusCreated, resp.StatusCode)

	// Update: type/key/entity are fixed.
	var upd cfErrOut
	req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/custom-fields/"+itoa(created.Data.ID), map[string]interface{}{
		"label": "Tier", "type": "text", "key": "tier2", "options": []string{"Gold"},
	}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &upd)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"immutable"}, upd.Error.Fields["type"])
	assert.Equal(t, []string{"immutable"}, upd.Error.Fields["key"])

	req = testutil.AuthRequest(t, http.MethodPatch, "/api/v1/admin/custom-fields/"+itoa(created.Data.ID), map[string]interface{}{
		"label": "Customer tier", "type": "select", "options": []string{"Gold", "Silver", "Bronze"}, "required": true, "sort_order": 1,
	}, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)

	// Delete deactivates.
	req = testutil.AuthRequest(t, http.MethodDelete, "/api/v1/admin/custom-fields/"+itoa(created.Data.ID), nil, rep.ID, rep.Role)
	assert.Equal(t, http.StatusForbidden, doJSON(t, app, req, nil).StatusCode)
	req = testutil.AuthRequest(t, http.MethodDelete, "/api/v1/admin/custom-fields/"+itoa(created.Data.ID), nil, admin.ID, admin.Role)
	require.Equal(t, http.StatusNoContent, doJSON(t, app, req, nil).StatusCode)

	// Any role lists; ?entity and ?active narrow.
	var list struct {
		Data []models.CustomFieldDefinition `json:"data"`
	}
	req = testutil.AuthRequest(t, http.MethodGet, "/api/v1/admin/custom-fields?entity=deal", nil, rep.ID, rep.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, &list).StatusCode)
	require.Len(t, list.Data, 1)
	assert.Equal(t, "Customer tier", list.Data[0].Label)
	assert.Equal(t, pq.StringArray{"Gold", "Silver", "Bronze"}, list.Data[0].Options)
	assert.True(t, list.Data[0].Required)
	assert.False(t, list.Data[0].IsActive)
	req = testutil.AuthRequest(t, http.MethodGet, "/api/v1/admin/custom-fields?entity=deal&active=true", nil, rep.ID, rep.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, &list).StatusCode)
	assert.Empty(t, list.Data)
}

func TestCustomFields_DealCreateValidatesValues(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedDealCustomFields(t, db)
	company := seedCompany(t, db)
	contact := seedContact(t, db, company.ID)
	base := func(custom interface{}) map[string]interface{} {
		b := map[string]interface{}{"company_id": company.ID, "contact_id": contact.ID, "title": "D", "value": 10}
		if custom != nil {
			b["custom_fields"] = custom
		}
		return b
	}
	create := func(body map[string]interface{}) (*http.Response, cfRecordOut) {
		var out cfRecordOut
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/deals", body, admin.ID, admin.Role)
		return doJSON(t, app, req, &out), out
	}

	// Omitted: the required field is missing.
	resp, out := create(base(nil))
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, map[string][]string{"custom_fields.budget_code": {"required"}}, out.Error.Fields)

	resp, out = create(base(map[string]interface{}{
		"budget_code": "", "seats": "abc", "go_live": "2026-13-01", "tier": "Platinum", "nda": "yes", "nope": 1,
	}))
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, map[string][]string{
		"custom_fields.budget_code": {"required"},
		"custom_fields.seats":       {"invalid"},
		"custom_fields.go_live":     {"invalid"},
		"custom_fields.tier":        {"not_an_option"},
		"custom_fields.nda":         {"invalid"},
		"custom_fields.nope":        {"unknown_field"},
	}, out.Error.Fields)

	resp, out = create(base(map[string]interface{}{"custom_fields": 1}))
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	resp, out = create(map[string]interface{}{"company_id": company.ID, "contact_id": contact.ID, "title": "D", "custom_fields": "x"})
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"invalid"}, out.Error.Fields["custom_fields"])

	resp, out = create(base(map[string]interface{}{
		"budget_code": " BC-1 ", "notes_long": "", "seats": 12.5, "go_live": "2026-12-31", "tier": "Gold", "nda": false,
	}))
	require.Equal(t, http.StatusCreated, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{
		"budget_code": "BC-1", "seats": 12.5, "go_live": "2026-12-31", "tier": "Gold", "nda": false,
	}, out.Data.CustomFields, "trimmed, empty values dropped")

	// Single-record and list responses carry the values.
	var got cfRecordOut
	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/deals/"+itoa(out.Data.ID), nil, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, &got).StatusCode)
	assert.Equal(t, "BC-1", got.Data.CustomFields["budget_code"])
	var list struct {
		Data []struct {
			CustomFields map[string]interface{} `json:"custom_fields"`
		} `json:"data"`
	}
	req = testutil.AuthRequest(t, http.MethodGet, "/api/v1/deals", nil, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, &list).StatusCode)
	require.Len(t, list.Data, 1)
	assert.Equal(t, "Gold", list.Data[0].CustomFields["tier"])
}

// The full-record PUT must never wipe custom values a client didn't send —
// the Kanban-drag bug class (design-system.md §8).
func TestCustomFields_PutOmittedKeepsPresentMerges(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedDealCustomFields(t, db)
	deal := seedDeal(t, db, nil)
	require.NoError(t, db.Model(deal).Update("custom_fields", models.CustomFieldValues{
		"budget_code": "BC-1", "seats": float64(3), "tier": "Gold",
	}).Error)

	// 1. No custom_fields key: every value kept, and the required check
	//    isn't run (a client that knows nothing about custom fields).
	body := cfDealPutBody(deal)
	body["title"] = "Renamed"
	resp, out := putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{"budget_code": "BC-1", "seats": float64(3), "tier": "Gold"}, out.Data.CustomFields)

	// 2. The narrow stage move keeps them too.
	req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/deals/"+itoa(deal.ID)+"/stage", map[string]interface{}{"stage": "Qualified"}, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
	assert.Equal(t, "BC-1", storedDealCustomFields(t, db, deal.ID)["budget_code"])

	// 3. Present: merge by key — sent keys replace, null clears, the rest stay.
	body = cfDealPutBody(deal)
	body["stage"] = "Qualified"
	body["custom_fields"] = map[string]interface{}{"seats": 7, "tier": nil}
	resp, out = putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{"budget_code": "BC-1", "seats": float64(7)}, out.Data.CustomFields)

	// 4. Present and clearing a required value: 422 on that key, nothing saved.
	body["custom_fields"] = map[string]interface{}{"budget_code": ""}
	resp, out = putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"required"}, out.Error.Fields["custom_fields.budget_code"])
	assert.Equal(t, "BC-1", storedDealCustomFields(t, db, deal.ID)["budget_code"])

	// 5. custom_fields: null is "nothing to change" (but still a present key).
	body["custom_fields"] = nil
	resp, _ = putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, models.CustomFieldValues{"budget_code": "BC-1", "seats": float64(7)}, storedDealCustomFields(t, db, deal.ID))
}

// A new required definition doesn't block a record that lacks it until the
// client sends custom_fields; then it must be filled.
func TestCustomFields_NewRequiredFieldOnExistingRecord(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	deal := seedDeal(t, db, nil)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "po", Type: "text", Required: true, IsActive: true})

	resp, _ := putDeal(t, app, admin, deal.ID, cfDealPutBody(deal))
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body := cfDealPutBody(deal)
	body["custom_fields"] = map[string]interface{}{}
	resp, out := putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"required"}, out.Error.Fields["custom_fields.po"])
}

func TestCustomFields_DeactivatedAndRemovedOptionKeepStoredValues(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "old", Type: "text", IsActive: false})
	tier := seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "tier", Type: "select", Options: pq.StringArray{"Gold", "Silver"}, IsActive: true})
	deal := seedDeal(t, db, nil)
	require.NoError(t, db.Model(deal).Update("custom_fields", models.CustomFieldValues{"old": "legacy", "tier": "Silver"}).Error)
	// Silver is retired from the select.
	require.NoError(t, db.Model(&tier).Update("options", pq.StringArray{"Gold"}).Error)

	// Values of a deactivated definition still come back.
	var got cfRecordOut
	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/deals/"+itoa(deal.ID), nil, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, &got).StatusCode)
	assert.Equal(t, "legacy", got.Data.CustomFields["old"])

	// Resending stored values unchanged is fine.
	body := cfDealPutBody(deal)
	body["custom_fields"] = map[string]interface{}{"old": "legacy", "tier": "Silver"}
	resp, out := putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)

	// Changing them isn't.
	body["custom_fields"] = map[string]interface{}{"old": "new", "tier": "Bronze"}
	resp, out = putDeal(t, app, admin, deal.ID, body)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, map[string][]string{
		"custom_fields.old":  {"inactive_field"},
		"custom_fields.tier": {"not_an_option"},
	}, out.Error.Fields)
	assert.Equal(t, models.CustomFieldValues{"old": "legacy", "tier": "Silver"}, storedDealCustomFields(t, db, deal.ID))
}

func TestCustomFields_CompanyAndContactPut(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "company", Key: "region", Type: "select", Options: pq.StringArray{"North", "South"}, Required: true, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "contact", Key: "birthday", Type: "date", IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "contact", Key: "vip", Type: "checkbox", IsActive: true})

	var co cfRecordOut
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies", map[string]interface{}{"name": "Acme"}, admin.ID, admin.Role)
	resp := doJSON(t, app, req, &co)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, []string{"required"}, co.Error.Fields["custom_fields.region"])

	req = testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies", map[string]interface{}{
		"name": "Acme", "custom_fields": map[string]interface{}{"region": "North"},
	}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &co)
	require.Equal(t, http.StatusCreated, resp.StatusCode, co.Error.Message)

	// Full PUT without custom_fields keeps region.
	req = testutil.AuthRequest(t, http.MethodPut, "/api/v1/companies/"+itoa(co.Data.ID), map[string]interface{}{"name": "Acme 2"}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &co)
	require.Equal(t, http.StatusOK, resp.StatusCode, co.Error.Message)
	assert.Equal(t, map[string]interface{}{"region": "North"}, co.Data.CustomFields)

	var ct cfRecordOut
	req = testutil.AuthRequest(t, http.MethodPost, "/api/v1/contacts", map[string]interface{}{
		"company_id": co.Data.ID, "name": "Jane", "custom_fields": map[string]interface{}{"birthday": "1990-02-03", "vip": true},
	}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &ct)
	require.Equal(t, http.StatusCreated, resp.StatusCode, ct.Error.Message)

	req = testutil.AuthRequest(t, http.MethodPut, "/api/v1/contacts/"+itoa(ct.Data.ID), map[string]interface{}{"name": "Jane D"}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &ct)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, map[string]interface{}{"birthday": "1990-02-03", "vip": true}, ct.Data.CustomFields)

	req = testutil.AuthRequest(t, http.MethodPut, "/api/v1/contacts/"+itoa(ct.Data.ID), map[string]interface{}{
		"name": "Jane D", "custom_fields": map[string]interface{}{"vip": false},
	}, admin.ID, admin.Role)
	resp = doJSON(t, app, req, &ct)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, map[string]interface{}{"birthday": "1990-02-03", "vip": false}, ct.Data.CustomFields)
}

func TestCustomFields_MergeFillsEmptyValues(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	target := seedNamedCompany(t, db, models.Company{Name: "T", CustomFields: models.CustomFieldValues{"region": "North"}})
	src := seedNamedCompany(t, db, models.Company{Name: "S", CustomFields: models.CustomFieldValues{"region": "South", "seats": float64(5)}})

	resp, out := postMerge(t, app, "companies", target.ID, map[string]interface{}{"source_ids": []uint{src.ID}}, admin)
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	assert.Contains(t, out.Data.Filled, "custom_fields.seats")
	assert.NotContains(t, out.Data.Filled, "custom_fields.region")

	var got models.Company
	require.NoError(t, db.First(&got, target.ID).Error)
	assert.Equal(t, models.CustomFieldValues{"region": "North", "seats": float64(5)}, got.CustomFields)

	ct1 := &models.Contact{CompanyID: target.ID, Name: "A", Status: models.StatusActive}
	ct2 := &models.Contact{CompanyID: target.ID, Name: "B", Status: models.StatusActive, CustomFields: models.CustomFieldValues{"vip": true}}
	require.NoError(t, db.Create(ct1).Error)
	require.NoError(t, db.Create(ct2).Error)
	resp, out = postMerge(t, app, "contacts", ct1.ID, map[string]interface{}{"source_ids": []uint{ct2.ID}}, admin)
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	var gotCt models.Contact
	require.NoError(t, db.First(&gotCt, ct1.ID).Error)
	assert.Equal(t, models.CustomFieldValues{"vip": true}, gotCt.CustomFields)
}

func TestCustomFields_ExportColumns(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "seats", Label: "Seats", Type: "number", SortOrder: 1, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "nda", Label: "NDA", Type: "checkbox", SortOrder: 0, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "deal", Key: "old", Label: "Old", Type: "text", IsActive: false})
	deal := seedDeal(t, db, nil)
	require.NoError(t, db.Model(deal).Update("custom_fields", models.CustomFieldValues{"seats": 12.5, "nda": true, "old": "x"}).Error)

	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/deals/export", nil, admin.ID, admin.Role)
	resp, err := app.Test(req, -1)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	rows, err := csv.NewReader(resp.Body).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	header, row := rows[0], rows[1]
	assert.Equal(t, []string{"NDA", "Seats"}, header[len(header)-2:], "active definitions only, in sort order")
	assert.Equal(t, []string{"Yes", "12.5"}, row[len(row)-2:])
}

// Open API writes validate types but don't enforce required custom fields.
func TestCustomFields_OpenAPISkipsRequired(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	apiKey := createAPIKey(t, app, admin.ID, admin.ID)
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "company", Key: "region", Type: "text", Required: true, IsActive: true})
	seedCustomField(t, db, models.CustomFieldDefinition{Entity: "company", Key: "seats", Type: "number", IsActive: true})

	var out cfRecordOut
	resp := doJSON(t, app, openRequest(t, http.MethodPost, "/api/v1/open/companies", map[string]interface{}{"name": "Integration Co"}, apiKey), &out)
	require.Equal(t, http.StatusCreated, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{}, out.Data.CustomFields, "always an object")

	resp = doJSON(t, app, openRequest(t, http.MethodPost, "/api/v1/open/companies", map[string]interface{}{
		"name": "Integration Co 2", "custom_fields": map[string]interface{}{"seats": "many"},
	}, apiKey), &out)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, map[string][]string{"custom_fields.seats": {"invalid"}}, out.Error.Fields)

	// Rows written outside the handlers (import, convert, seeds) read as {}.
	co := seedCompany(t, db)
	var got models.Company
	require.NoError(t, db.First(&got, co.ID).Error)
	assert.NotNil(t, got.CustomFields)
	assert.Empty(t, got.CustomFields)
}

// Lead Convert takes deal.custom_fields, type-checked, without the required
// check (the board's drag-to-convert has no form for them).
func TestCustomFields_LeadConvert(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	seedDealCustomFields(t, db) // budget_code is required

	convert := func(body map[string]interface{}) (*http.Response, struct {
		Data struct {
			Deal struct {
				CustomFields map[string]interface{} `json:"custom_fields"`
			} `json:"deal"`
		} `json:"data"`
		cfErrOut
	}) {
		var out struct {
			Data struct {
				Deal struct {
					CustomFields map[string]interface{} `json:"custom_fields"`
				} `json:"deal"`
			} `json:"data"`
			cfErrOut
		}
		lead := seedLead(t, db, nil)
		req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/convert", body, admin.ID, admin.Role)
		return doJSON(t, app, req, &out), out
	}

	resp, out := convert(map[string]interface{}{"company_name": "Acme", "deal": map[string]interface{}{"title": "D"}})
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{}, out.Data.Deal.CustomFields)

	resp, out = convert(map[string]interface{}{"company_name": "Acme 2", "deal": map[string]interface{}{"title": "D", "custom_fields": map[string]interface{}{"tier": "Gold"}}})
	require.Equal(t, http.StatusOK, resp.StatusCode, out.Error.Message)
	assert.Equal(t, map[string]interface{}{"tier": "Gold"}, out.Data.Deal.CustomFields)

	resp, out = convert(map[string]interface{}{"company_name": "Acme 3", "deal": map[string]interface{}{"title": "D", "custom_fields": map[string]interface{}{"tier": "Bronze"}}})
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, map[string][]string{"custom_fields.tier": {"not_an_option"}}, out.Error.Fields)
}
