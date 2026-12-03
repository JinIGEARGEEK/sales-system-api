package apitests

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/registry"
	"github.com/igeargeek/sales-system-api/internal/testutil"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	pttTaxID     = "0107544000108"
	unknownTaxID = "0105559999996" // valid check digit, not registered
	outageTaxID  = "0105555555554"
)

// fakeRegistry answers like DBD: PTT is found, unknownTaxID isn't, and
// outageTaxID is "down".
type fakeRegistry struct{ calls int }

func (f *fakeRegistry) Lookup(_ context.Context, taxID string) (*models.CompanyRegistry, error) {
	f.calls++
	switch taxID {
	case pttTaxID:
		on, capital := "2001-10-01", 28324335850.0
		return &models.CompanyRegistry{
			Source: "dbd", JuristicID: pttTaxID, NameTH: "บริษัท ปตท. จำกัด (มหาชน)", NameEN: "PTT PUBLIC COMPANY LIMITED",
			JuristicType: "บริษัทมหาชนจำกัด", Status: "ยังดำเนินกิจการอยู่", Operating: true, RegisteredOn: &on,
			RegisteredCapital: &capital, HeadOffice: true, BranchName: "สำนักงานใหญ่",
			Address:   "555 ถนนวิภาวดีรังสิต แขวงจตุจักร เขตจตุจักร กรุงเทพมหานคร",
			CheckedAt: time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC),
		}, nil
	case outageTaxID:
		return nil, registry.ErrUnavailable
	}
	return nil, registry.ErrNotFound
}

// useFakeRegistry swaps the process-wide registry for the test (after
// testutil.App, whose routes.Setup installs the configured one).
func useFakeRegistry(t *testing.T) *fakeRegistry {
	fake := &fakeRegistry{}
	prev := registry.SetDefault(fake)
	t.Cleanup(func() { registry.SetDefault(prev) })
	return fake
}

func errorCode(t *testing.T, resp *http.Response) string {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	testutil.DecodeJSON(t, resp, &body)
	return body.Error.Code
}

func TestRegistryLookup(t *testing.T) {
	app, db := testutil.App(t)
	fake := useFakeRegistry(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	get := func(taxID string, role models.Role, userID uint) *http.Response {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id="+taxID, nil, userID, role), nil)
	}

	var found struct {
		Data models.CompanyRegistry `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id=0-1075-44000-10-8", nil, rep.ID, models.RoleSalesRep), &found)
	require.Equal(t, fiber.StatusOK, resp.StatusCode, "dashes are normalized")
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", found.Data.NameEN)
	assert.True(t, found.Data.HeadOffice)
	require.NotNil(t, found.Data.RegisteredOn)
	assert.Equal(t, "2001-10-01", *found.Data.RegisteredOn)

	resp = get("0107544000109", models.RoleSalesRep, rep.ID) // bad check digit
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)
	resp = get("", models.RoleSalesRep, rep.ID)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)
	assert.Equal(t, 1, fake.calls, "an invalid tax ID never reaches the registry")

	resp = get(unknownTaxID, models.RoleSalesRep, rep.ID)
	assert.Equal(t, fiber.StatusNotFound, resp.StatusCode)
	assert.Equal(t, "REGISTRY_NOT_FOUND", errorCode(t, resp))

	resp = get(outageTaxID, models.RoleSalesRep, rep.ID)
	assert.Equal(t, fiber.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "REGISTRY_UNAVAILABLE", errorCode(t, resp))

	prod := testutil.CreateUser(t, db, models.RoleProduction)
	resp = get(pttTaxID, models.RoleProduction, prod.ID)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode, "same roles as the rest of /companies")
}

// With no DBD_REGISTRY_URL (the test config), lookups answer 503 rather than
// calling anything.
func TestRegistryLookup_SwitchedOff(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id="+pttTaxID, nil, rep.ID, models.RoleSalesRep), nil)
	assert.Equal(t, fiber.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "REGISTRY_UNAVAILABLE", errorCode(t, resp))
}

func TestRefreshRegistry_SavesSnapshotThatPutKeeps(t *testing.T) {
	app, db := testutil.App(t)
	useFakeRegistry(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	tax := pttTaxID
	company := models.Company{Name: "PTT", TaxID: &tax, Status: models.StatusActive}
	require.NoError(t, db.Create(&company).Error)
	path := "/api/v1/companies/" + itoa(company.ID)

	var refreshed struct {
		Data models.Company `json:"data"`
	}
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, path+"/registry/refresh", nil, rep.ID, models.RoleSalesRep), &refreshed)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.NotNil(t, refreshed.Data.Registry)
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", refreshed.Data.Registry.NameEN)
	assert.Equal(t, "PTT", refreshed.Data.Name, "no other field changes")
	assert.Nil(t, refreshed.Data.LegalName)

	// A full PUT without registry — and one trying to write it — keeps the
	// server's snapshot.
	for _, body := range []map[string]interface{}{
		{"name": "PTT Public", "tax_id": tax},
		{"name": "PTT Public", "tax_id": tax, "registry": map[string]interface{}{"name_en": "FORGED", "juristic_id": tax}},
	} {
		resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodPut, path, body, rep.ID, models.RoleSalesRep), nil)
		require.Equal(t, fiber.StatusOK, resp.StatusCode)
		var stored models.Company
		require.NoError(t, db.First(&stored, company.ID).Error)
		require.NotNil(t, stored.Registry)
		assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", stored.Registry.NameEN)
		assert.Equal(t, "PTT Public", stored.Name)
	}

	// GET returns it too.
	var got struct {
		Data models.Company `json:"data"`
	}
	resp = doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, path, nil, rep.ID, models.RoleSalesRep), &got)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	require.NotNil(t, got.Data.Registry)
	assert.True(t, got.Data.Registry.Operating)
}

func TestRefreshRegistry_Errors(t *testing.T) {
	app, db := testutil.App(t)
	useFakeRegistry(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	refresh := func(c models.Company) *http.Response {
		return doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies/"+itoa(c.ID)+"/registry/refresh", nil, rep.ID, models.RoleSalesRep), nil)
	}

	noTax := models.Company{Name: "No tax", Status: models.StatusActive}
	require.NoError(t, db.Create(&noTax).Error)
	assert.Equal(t, fiber.StatusUnprocessableEntity, refresh(noTax).StatusCode)

	// Not found keeps an existing snapshot.
	unknown := unknownTaxID
	old := &models.CompanyRegistry{Source: "dbd", JuristicID: unknown, NameTH: "บริษัท เดิม จำกัด"}
	gone := models.Company{Name: "Gone", TaxID: &unknown, Status: models.StatusActive, Registry: old}
	require.NoError(t, db.Create(&gone).Error)
	resp := refresh(gone)
	assert.Equal(t, fiber.StatusNotFound, resp.StatusCode)
	assert.Equal(t, "REGISTRY_NOT_FOUND", errorCode(t, resp))
	var stored models.Company
	require.NoError(t, db.First(&stored, gone.ID).Error)
	require.NotNil(t, stored.Registry)
	assert.Equal(t, "บริษัท เดิม จำกัด", stored.Registry.NameTH)

	outage := outageTaxID
	down := models.Company{Name: "Down", TaxID: &outage, Status: models.StatusActive}
	require.NoError(t, db.Create(&down).Error)
	assert.Equal(t, fiber.StatusServiceUnavailable, refresh(down).StatusCode)

	var none models.Company
	require.NoError(t, db.First(&none, noTax.ID).Error)
	assert.Nil(t, none.Registry, "a company never looked up has no snapshot")
}

// Merging keeps the target's snapshot, or takes a source's for the same
// juristic person when the target has none.
func TestMerge_FillsRegistrySnapshot(t *testing.T) {
	app, db := testutil.App(t)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	tax := pttTaxID
	target := models.Company{Name: "PTT", TaxID: &tax, Status: models.StatusActive}
	source := models.Company{Name: "PTT (dup)", TaxID: &tax, Status: models.StatusActive,
		Registry: &models.CompanyRegistry{Source: "dbd", JuristicID: tax, NameEN: "PTT PUBLIC COMPANY LIMITED"}}
	require.NoError(t, db.Create(&target).Error)
	require.NoError(t, db.Create(&source).Error)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies/"+itoa(target.ID)+"/merge",
		map[string]interface{}{"source_ids": []uint{source.ID}}, manager.ID, models.RoleSalesManager), nil)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	var stored models.Company
	require.NoError(t, db.First(&stored, target.ID).Error)
	require.NotNil(t, stored.Registry)
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", stored.Registry.NameEN)
	assert.True(t, utils.IsValidThaiTaxID(stored.Registry.JuristicID))
}

// registryLookupBody is GET .../registry-lookup's 200 body.
type registryLookupBody struct {
	Data struct {
		models.CompanyRegistry
		ExistingCompanies []struct {
			ID         uint    `json:"id"`
			Name       string  `json:"name"`
			BranchCode *string `json:"branch_code"`
			Status     string  `json:"status"`
		} `json:"existing_companies"`
	} `json:"data"`
}

func TestRegistryLookup_ListsExistingCompanies(t *testing.T) {
	app, db := testutil.App(t)
	useFakeRegistry(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	lookup := func() registryLookupBody {
		var body registryLookupBody
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id="+pttTaxID, nil, rep.ID, models.RoleSalesRep), &body)
		require.Equal(t, fiber.StatusOK, resp.StatusCode)
		return body
	}

	body := lookup()
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", body.Data.NameEN, "snapshot fields stay at the top level")
	require.NotNil(t, body.Data.ExistingCompanies, "an empty list, not null")
	assert.Empty(t, body.Data.ExistingCompanies)

	tax, head, branch := pttTaxID, "00000", "00001"
	branchCo := models.Company{Name: "PTT Rayong", TaxID: &tax, BranchCode: &branch}
	headCo := models.Company{Name: "PTT", TaxID: &tax, BranchCode: &head}
	deleted := models.Company{Name: "PTT (old)", TaxID: &tax}
	otherTax := "0105559999996"
	other := models.Company{Name: "Someone else", TaxID: &otherTax}
	for _, co := range []*models.Company{&branchCo, &headCo, &deleted, &other} {
		require.NoError(t, db.Create(co).Error)
	}
	require.NoError(t, db.Delete(&deleted).Error)

	body = lookup()
	require.Len(t, body.Data.ExistingCompanies, 2, "same tax ID only, soft-deleted left out")
	assert.Equal(t, headCo.ID, body.Data.ExistingCompanies[0].ID, "head office first")
	assert.Equal(t, branchCo.ID, body.Data.ExistingCompanies[1].ID)
	assert.Equal(t, "00001", *body.Data.ExistingCompanies[1].BranchCode)
	assert.Equal(t, "active", body.Data.ExistingCompanies[1].Status)
}

func TestRegistryLookup_Busy(t *testing.T) {
	app, db := testutil.App(t)
	prev := registry.SetDefault(busyRegistry{})
	t.Cleanup(func() { registry.SetDefault(prev) })
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id="+pttTaxID, nil, rep.ID, models.RoleSalesRep), nil)
	require.Equal(t, fiber.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, "5", resp.Header.Get("Retry-After"))
	assert.Equal(t, "REGISTRY_BUSY", errorCode(t, resp))
}

type busyRegistry struct{}

func (busyRegistry) Lookup(context.Context, string) (*models.CompanyRegistry, error) {
	return nil, registry.ErrBusy
}

func TestRegistryLookup_PerUserLimit(t *testing.T) {
	app, db := testutil.App(t)
	fake := useFakeRegistry(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	other := testutil.CreateUser(t, db, models.RoleSalesRep)
	get := func(userID uint) int {
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/companies/registry-lookup?tax_id="+pttTaxID, nil, userID, models.RoleSalesRep), nil)
		return resp.StatusCode
	}
	for i := 0; i < 30; i++ {
		require.Equal(t, fiber.StatusOK, get(rep.ID), "lookup %d", i+1)
	}
	assert.Equal(t, fiber.StatusTooManyRequests, get(rep.ID), "31st in a minute")
	assert.Equal(t, 30, fake.calls, "the limited call never reaches the registry")

	pttTax := pttTaxID
	co := models.Company{Name: "PTT", TaxID: &pttTax}
	require.NoError(t, db.Create(&co).Error)
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/companies/"+itoa(co.ID)+"/registry/refresh", nil, rep.ID, models.RoleSalesRep), nil)
	assert.Equal(t, fiber.StatusTooManyRequests, resp.StatusCode, "refresh shares the lookup's budget")

	assert.Equal(t, fiber.StatusOK, get(other.ID), "the limit is per user")
}

func TestOpenAPI_RegistryLookup(t *testing.T) {
	app, db := testutil.App(t)
	useFakeRegistry(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	apiKey := createAPIKey(t, app, admin.ID, rep.ID)
	tax := pttTaxID
	co := models.Company{Name: "PTT", TaxID: &tax}
	require.NoError(t, db.Create(&co).Error)

	var body registryLookupBody
	resp := doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/companies/registry-lookup?tax_id="+pttTaxID, nil, apiKey), &body)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	assert.Equal(t, pttTaxID, body.Data.JuristicID)
	require.Len(t, body.Data.ExistingCompanies, 1)
	assert.Equal(t, co.ID, body.Data.ExistingCompanies[0].ID)

	resp = doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/companies/registry-lookup?tax_id=123", nil, apiKey), nil)
	assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)

	// A key without companies:read is refused before the registry is asked.
	readOnlyContacts := createScopedKey(t, app, admin.ID, rep.ID, "", models.ScopeContactsRead)
	resp = doJSON(t, app, openRequest(t, http.MethodGet, "/api/v1/open/companies/registry-lookup?tax_id="+pttTaxID, nil, readOnlyContacts), nil)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}
