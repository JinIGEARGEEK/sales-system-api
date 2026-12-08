package apitests

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// TestCompanyProvince: province (จังหวัด) is free text — trimmed, blank =
// null, at most 64 characters — kept by an update that omits it and cleared
// by an explicit null, like business_category.
func TestCompanyProvince(t *testing.T) {
	env, _ := newCompanyTaxEnv(t)

	created, status := env.create(map[string]interface{}{"name": "Palm Springs", "province": "  เชียงใหม่ "})
	require.Equal(t, fiber.StatusCreated, status)
	require.NotNil(t, created.Province)
	assert.Equal(t, "เชียงใหม่", *created.Province)

	_, status = env.create(map[string]interface{}{"name": "Long Co", "province": strings.Repeat("ก", 65)})
	assert.Equal(t, fiber.StatusUnprocessableEntity, status)

	var updated struct {
		Data models.Company `json:"data"`
	}
	path := "/api/v1/open/companies/" + itoa(created.ID)
	require.Equal(t, fiber.StatusOK, env.do(http.MethodPut, path, map[string]interface{}{"name": "Palm Springs Co"}, &updated))
	require.NotNil(t, updated.Data.Province, "omitted keeps the saved value")
	require.Equal(t, fiber.StatusOK, env.do(http.MethodPut, path, map[string]interface{}{"name": "Palm Springs Co", "province": nil}, &updated))
	assert.Nil(t, updated.Data.Province, "explicit null clears")
}

// TestProspectLineID: a Potential Customer's LINE ID is optional, trimmed,
// at most 64 characters, kept when an update omits it.
func TestProspectLineID(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)
	call := func(method, path string, body map[string]interface{}, out interface{}) int {
		req := testutil.AuthRequest(t, method, path, body, marketing.ID, marketing.Role)
		return doJSON(t, app, req, out).StatusCode
	}
	var created struct {
		Data models.Prospect `json:"data"`
	}
	require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/prospects",
		map[string]interface{}{"name": "Pran B.", "source": "Website", "line_id": " @pran.b "}, &created))
	require.NotNil(t, created.Data.LineID)
	assert.Equal(t, "@pran.b", *created.Data.LineID)

	assert.Equal(t, fiber.StatusUnprocessableEntity, call(http.MethodPost, "/api/v1/prospects",
		map[string]interface{}{"name": "Too Long", "source": "Website", "line_id": strings.Repeat("a", 65)}, nil))

	path := "/api/v1/prospects/" + itoa(created.Data.ID)
	base := map[string]interface{}{"name": "Pran B.", "source": "Website", "status": "New"}
	var updated struct {
		Data models.Prospect `json:"data"`
	}
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, path, base, &updated))
	require.NotNil(t, updated.Data.LineID, "omitted keeps it")
	base["line_id"] = ""
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, path, base, &updated))
	assert.Nil(t, updated.Data.LineID, "blank clears it")
}

// TestAttachmentCaption: both create shapes (upload and link) take an
// optional caption, trimmed, at most 255 characters.
func TestAttachmentCaption(t *testing.T) {
	app, db := testutil.App(t)
	company := seedCompany(t, db)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)

	var link struct {
		Data models.Attachment `json:"data"`
	}
	req := testutil.AuthRequest(t, http.MethodPost, "/api/v1/attachments", map[string]interface{}{
		"related_type": "company", "related_id": company.ID, "category": "Proposal",
		"file_name": "Brief", "external_url": "https://docs.google.com/document/d/abc", "caption": " Signed brief ",
	}, rep.ID, rep.Role)
	require.Equal(t, http.StatusCreated, doJSON(t, app, req, &link).StatusCode)
	require.NotNil(t, link.Data.Caption)
	assert.Equal(t, "Signed brief", *link.Data.Caption)

	upload := func(caption string) (*http.Response, models.Attachment) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		require.NoError(t, w.WriteField("related_type", "company"))
		require.NoError(t, w.WriteField("related_id", itoa(company.ID)))
		require.NoError(t, w.WriteField("category", "Proposal"))
		require.NoError(t, w.WriteField("caption", caption))
		part, err := w.CreateFormFile("file", "site.pdf")
		require.NoError(t, err)
		_, err = part.Write([]byte("%PDF-1.4 test"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		r := httptest.NewRequest(http.MethodPost, "/api/v1/attachments", &buf)
		r.Header.Set("Content-Type", w.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+testutil.Token(t, rep.ID, rep.Role))
		var out struct {
			Data models.Attachment `json:"data"`
		}
		return doJSON(t, app, r, &out), out.Data
	}
	resp, file := upload("Site photo, 2nd floor")
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.NotNil(t, file.Caption)
	assert.Equal(t, "Site photo, 2nd floor", *file.Caption)

	resp, file = upload("  ")
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Nil(t, file.Caption, "blank = no caption")

	resp, _ = upload(strings.Repeat("ก", 256))
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

// TestLeadStatusNurturing: Nurturing is a valid, open Lead status — a Lead
// can move into it, and the Overview shows it as its own open lane between
// Qualified and Disqualified.
func TestLeadStatusNurturing(t *testing.T) {
	app, db := testutil.App(t)
	keepSeedConfig(t, db)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	lead := seedLead(t, db, nil)

	req := testutil.AuthRequest(t, http.MethodPatch, "/api/v1/leads/"+itoa(lead.ID)+"/status",
		map[string]interface{}{"status": "Nurturing"}, admin.ID, admin.Role)
	require.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode)
	var saved models.Lead
	require.NoError(t, db.First(&saved, lead.ID).Error)
	assert.Equal(t, models.LeadStatusNurturing, saved.Status)

	out := getReviewOverview(t, app, admin, "")
	var lanes []string
	for _, zone := range out.Data.Zones {
		if zone.Key != "lead" {
			continue
		}
		for _, lane := range zone.Lanes {
			lanes = append(lanes, lane.Name)
			if lane.Name == "Nurturing" {
				require.Len(t, lane.Cards, 1)
			}
		}
	}
	assert.Equal(t, []string{"New", "Contacted", "Qualified", "Nurturing", "Disqualified", "Converted"}, lanes[:6])
}

// TestLeadAndContactLineID: Lead and Contact take line_id like a Prospect
// (trimmed, blank = null, ≤ 64, omitted on PUT = kept).
func TestLeadAndContactLineID(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	call := func(method, path string, body map[string]interface{}, out interface{}) int {
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out).StatusCode
	}

	var lead struct {
		Data models.Lead `json:"data"`
	}
	leadBody := map[string]interface{}{"name": "Pim", "source": "Website", "status": "New", "line_id": " pim.k "}
	require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/leads", leadBody, &lead))
	require.NotNil(t, lead.Data.LineID)
	assert.Equal(t, "pim.k", *lead.Data.LineID)
	delete(leadBody, "line_id")
	leadPath := "/api/v1/leads/" + itoa(lead.Data.ID)
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, leadPath, leadBody, &lead))
	require.NotNil(t, lead.Data.LineID, "omitted keeps it")
	leadBody["line_id"] = nil
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, leadPath, leadBody, &lead))
	assert.Nil(t, lead.Data.LineID, "null clears it")
	leadBody["line_id"] = strings.Repeat("a", 65)
	assert.Equal(t, fiber.StatusUnprocessableEntity, call(http.MethodPut, leadPath, leadBody, nil))

	var contact struct {
		Data models.Contact `json:"data"`
	}
	contactBody := map[string]interface{}{"company_id": company.ID, "name": "Somchai", "line_id": "@somchai"}
	require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/contacts", contactBody, &contact))
	require.NotNil(t, contact.Data.LineID)
	assert.Equal(t, "@somchai", *contact.Data.LineID)
	delete(contactBody, "line_id")
	contactPath := "/api/v1/contacts/" + itoa(contact.Data.ID)
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, contactPath, contactBody, &contact))
	require.NotNil(t, contact.Data.LineID, "omitted keeps it")
	contactBody["line_id"] = ""
	require.Equal(t, fiber.StatusOK, call(http.MethodPut, contactPath, contactBody, &contact))
	assert.Nil(t, contact.Data.LineID, "blank clears it")
}

// TestConvertCarriesLineID: converting a Potential Customer gives the new
// Lead and the new Contact its LINE ID; converting that Lead into a Deal
// fills it on a reused Contact that had none, never overwriting one.
func TestConvertCarriesLineID(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	call := func(method, path string, body map[string]interface{}, out interface{}) int {
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out).StatusCode
	}

	lineID := "@palm.springs"
	prospect := seedProspect(t, db, &company.ID)
	require.NoError(t, db.Model(prospect).Updates(map[string]interface{}{"line_id": lineID, "email": "pim@palm.example"}).Error)
	var converted struct {
		Data struct {
			Lead    models.Lead    `json:"lead"`
			Contact models.Contact `json:"contact"`
		} `json:"data"`
	}
	require.Equal(t, fiber.StatusOK, call(http.MethodPost, "/api/v1/prospects/"+itoa(prospect.ID)+"/convert", map[string]interface{}{}, &converted))
	require.NotNil(t, converted.Data.Lead.LineID)
	assert.Equal(t, lineID, *converted.Data.Lead.LineID)
	require.NotNil(t, converted.Data.Contact.LineID)
	assert.Equal(t, lineID, *converted.Data.Contact.LineID)

	// A Contact without a LINE ID, matched by email on the Lead → Deal convert.
	reused := models.Contact{CompanyID: company.ID, Name: "Pim", Email: "pim2@palm.example", Status: models.StatusActive}
	require.NoError(t, db.Create(&reused).Error)
	other := "pim.k"
	lead := models.Lead{Name: "Pim", CompanyID: &company.ID, Email: "PIM2@palm.example", LineID: &other, Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted}
	require.NoError(t, db.Create(&lead).Error)
	require.Equal(t, fiber.StatusOK, call(http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/convert", map[string]interface{}{
		"deal": map[string]interface{}{"title": "Palm Deal", "value": 1000, "stage": "Lead"},
	}, nil))
	require.NoError(t, db.First(&reused, reused.ID).Error)
	require.NotNil(t, reused.LineID, "filled on a reused Contact that had none")
	assert.Equal(t, other, *reused.LineID)

	// The Contact from the first conversion keeps its own LINE ID.
	lead2 := models.Lead{Name: "Pim", CompanyID: &company.ID, Email: "pim@palm.example", LineID: &other, Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted}
	require.NoError(t, db.Create(&lead2).Error)
	require.Equal(t, fiber.StatusOK, call(http.MethodPost, "/api/v1/leads/"+itoa(lead2.ID)+"/convert", map[string]interface{}{
		"deal": map[string]interface{}{"title": "Palm Deal 2", "value": 1000, "stage": "Lead"},
	}, nil))
	var kept models.Contact
	require.NoError(t, db.First(&kept, converted.Data.Contact.ID).Error)
	assert.Equal(t, lineID, *kept.LineID, "never overwritten")
}
