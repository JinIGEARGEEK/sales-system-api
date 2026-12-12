package apitests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

type leadDuplicatesBody struct {
	Data struct {
		Leads []struct {
			ID              uint     `json:"id"`
			Name            string   `json:"name"`
			Email           string   `json:"email"`
			Phone           string   `json:"phone"`
			Status          string   `json:"status"`
			ConvertedDealID *uint    `json:"converted_deal_id"`
			Matched         []string `json:"matched"`
		} `json:"leads"`
		Contacts []struct {
			ID        uint     `json:"id"`
			Name      string   `json:"name"`
			CompanyID uint     `json:"company_id"`
			Email     string   `json:"email"`
			Phone     string   `json:"phone"`
			Matched   []string `json:"matched"`
		} `json:"contacts"`
		Prospects []struct {
			ID              uint     `json:"id"`
			Name            string   `json:"name"`
			Email           string   `json:"email"`
			Phone           string   `json:"phone"`
			Status          string   `json:"status"`
			ConvertedLeadID *uint    `json:"converted_lead_id"`
			Matched         []string `json:"matched"`
		} `json:"prospects"`
	} `json:"data"`
}

// GET /leads/:id/duplicates: other Leads and Contacts with the same email
// (trimmed, case-insensitive) or normalized phone, the Lead itself, deleted
// rows and a converted Lead's own Deal Contact left out.
func TestLeadDuplicates(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)

	lead := &models.Lead{Name: "Sam Park", Email: "Sam.Park@Example.com", Phone: "+66 81-234-5678", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	require.NoError(t, db.Create(lead).Error)

	byEmail := &models.Lead{Name: "Samuel Park", Email: "  sam.park@example.COM ", Phone: "02 999 9999", Source: models.LeadSourceWebsite, Status: models.LeadStatusContacted}
	byPhone := &models.Lead{Name: "S. Park", Email: "other@example.com", Phone: "081 234 5678", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	byBoth := &models.Lead{Name: "Park S.", Email: "sam.park@example.com", Phone: "0812345678", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	unrelated := &models.Lead{Name: "Someone Else", Email: "else@example.com", Phone: "0899999999", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	deleted := &models.Lead{Name: "Deleted Park", Email: "sam.park@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	for _, l := range []*models.Lead{byEmail, byPhone, byBoth, unrelated, deleted} {
		require.NoError(t, db.Create(l).Error)
	}
	require.NoError(t, db.Delete(deleted).Error)

	contactByPhone := &models.Contact{CompanyID: company.ID, Name: "Sam P.", Email: "sp@corp.example", Phone: "(081) 234-5678", Status: models.StatusActive}
	contactByEmail := &models.Contact{CompanyID: company.ID, Name: "Sam Park", Email: "SAM.PARK@example.com", Status: models.StatusActive}
	contactDeleted := &models.Contact{CompanyID: company.ID, Name: "Old Sam", Email: "sam.park@example.com", Status: models.StatusActive}
	for _, ct := range []*models.Contact{contactByPhone, contactByEmail, contactDeleted} {
		require.NoError(t, db.Create(ct).Error)
	}
	require.NoError(t, db.Delete(contactDeleted).Error)

	get := func(id uint, user *models.User) (*http.Response, leadDuplicatesBody) {
		t.Helper()
		var out leadDuplicatesBody
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads/"+itoa(id)+"/duplicates", nil, user.ID, user.Role), &out)
		return resp, out
	}

	t.Run("matches by email and phone", func(t *testing.T) {
		resp, out := get(lead.ID, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Len(t, out.Data.Leads, 3, "self, unrelated and deleted left out")
		assert.Equal(t, byEmail.ID, out.Data.Leads[0].ID)
		assert.Equal(t, []string{"email"}, out.Data.Leads[0].Matched)
		assert.Equal(t, "Samuel Park", out.Data.Leads[0].Name)
		assert.Equal(t, "Contacted", out.Data.Leads[0].Status)
		assert.Equal(t, byPhone.ID, out.Data.Leads[1].ID)
		assert.Equal(t, []string{"phone"}, out.Data.Leads[1].Matched)
		assert.Equal(t, byBoth.ID, out.Data.Leads[2].ID)
		assert.Equal(t, []string{"email", "phone"}, out.Data.Leads[2].Matched)

		require.Len(t, out.Data.Contacts, 2, "deleted contact left out")
		assert.Equal(t, contactByPhone.ID, out.Data.Contacts[0].ID)
		assert.Equal(t, []string{"phone"}, out.Data.Contacts[0].Matched)
		assert.Equal(t, company.ID, out.Data.Contacts[0].CompanyID)
		assert.Equal(t, contactByEmail.ID, out.Data.Contacts[1].ID)
		assert.Equal(t, []string{"email"}, out.Data.Contacts[1].Matched)
	})

	t.Run("no email and no phone: three empty arrays", func(t *testing.T) {
		bare := &models.Lead{Name: "No Details", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(bare).Error)
		var raw map[string]map[string][]interface{}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/leads/"+itoa(bare.ID)+"/duplicates", nil, rep.ID, rep.Role), &raw)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.NotNil(t, raw["data"]["leads"])
		assert.Empty(t, raw["data"]["leads"])
		assert.NotNil(t, raw["data"]["contacts"])
		assert.Empty(t, raw["data"]["contacts"])
		assert.NotNil(t, raw["data"]["prospects"])
		assert.Empty(t, raw["data"]["prospects"])
	})

	t.Run("a converted Lead's own Deal contact is left out", func(t *testing.T) {
		deal := &models.Deal{CompanyID: company.ID, ContactID: contactByEmail.ID, Title: "Park deal", Value: 1000,
			Stage: models.DealStageQualified, Status: models.DealStatusOpen}
		require.NoError(t, db.Create(deal).Error)
		converted := &models.Lead{Name: "Sam Park", Email: "sam.park@example.com", Source: models.LeadSourceWebsite,
			Status: models.LeadStatusQualified, ConvertedDealID: &deal.ID}
		require.NoError(t, db.Create(converted).Error)

		resp, out := get(converted.ID, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, out.Data.Contacts, "contactByEmail is this person")
		ids := []uint{}
		for _, l := range out.Data.Leads {
			ids = append(ids, l.ID)
			assert.NotEqual(t, converted.ID, l.ID)
		}
		assert.Contains(t, ids, lead.ID)

		// The unconverted Lead still sees that contact.
		_, out = get(lead.ID, rep)
		assert.Len(t, out.Data.Contacts, 2)
		// And the other Lead's row carries converted_deal_id.
		for _, l := range out.Data.Leads {
			if l.ID == converted.ID {
				require.NotNil(t, l.ConvertedDealID)
				assert.Equal(t, deal.ID, *l.ConvertedDealID)
			}
		}
	})

	t.Run("a Contact at the Lead's own Company is left out", func(t *testing.T) {
		// Prospect→Lead Convert creates the Lead and its Contact together.
		own := &models.Lead{Name: "Sam Park", CompanyID: &company.ID, Email: "sam.park@example.com", Phone: "0812345678",
			Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(own).Error)
		other := &models.Company{Name: "Other Corp", Status: models.StatusActive}
		require.NoError(t, db.Create(other).Error)
		elsewhere := &models.Contact{CompanyID: other.ID, Name: "Sam at Other", Phone: "081-234-5678", Status: models.StatusActive}
		require.NoError(t, db.Create(elsewhere).Error)

		resp, out := get(own.ID, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Len(t, out.Data.Contacts, 1, "contactByPhone and contactByEmail are at the Lead's company")
		assert.Equal(t, elsewhere.ID, out.Data.Contacts[0].ID)
		require.NoError(t, db.Delete(elsewhere).Error)
	})

	t.Run("prospects: matched, and this person's own left out", func(t *testing.T) {
		other := &models.Company{Name: "Prospect Corp", Status: models.StatusActive}
		require.NoError(t, db.Create(other).Error)
		match := &models.Prospect{Name: "Sam (prospect)", Email: "SAM.PARK@example.com", Phone: "0812345678", Source: "Website", Status: models.ProspectStatusNew}
		atCompany := &models.Prospect{Name: "Sam at company", CompanyID: &company.ID, Email: "sam.park@example.com", Source: "Website", Status: models.ProspectStatusNew}
		origin := &models.Prospect{Name: "Sam origin", Phone: "081 234 5678", Source: "Website", Status: models.ProspectStatusConverted}
		elsewhere := &models.Prospect{Name: "Sam elsewhere", CompanyID: &other.ID, Phone: "081-234-5678", Source: "Website", Status: models.ProspectStatusNew}
		for _, p := range []*models.Prospect{match, atCompany, origin, elsewhere} {
			require.NoError(t, db.Create(p).Error)
		}
		own := &models.Lead{Name: "Sam Park", CompanyID: &company.ID, Email: "sam.park@example.com", Phone: "0812345678",
			ProspectID: &origin.ID, Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(own).Error)
		convertedInto := &models.Prospect{Name: "Sam converted", Email: "sam.park@example.com", Source: "Website",
			Status: models.ProspectStatusConverted, ConvertedLeadID: &own.ID}
		require.NoError(t, db.Create(convertedInto).Error)

		resp, out := get(own.ID, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		ids := []uint{}
		for _, p := range out.Data.Prospects {
			ids = append(ids, p.ID)
		}
		assert.Equal(t, []uint{match.ID, elsewhere.ID}, ids, "origin, converted-into and same-company left out")
		assert.Equal(t, []string{"email", "phone"}, out.Data.Prospects[0].Matched)
		assert.Equal(t, "New", out.Data.Prospects[0].Status)
		assert.Equal(t, []string{"phone"}, out.Data.Prospects[1].Matched)

		// A Lead without a company sees the same-company Prospect.
		_, out = get(lead.ID, rep)
		ids = []uint{}
		for _, p := range out.Data.Prospects {
			ids = append(ids, p.ID)
		}
		assert.Contains(t, ids, atCompany.ID)
		assert.Contains(t, ids, origin.ID)
		for _, p := range []*models.Prospect{match, atCompany, origin, elsewhere, convertedInto} {
			require.NoError(t, db.Delete(p).Error)
		}
	})

	t.Run("the Lead's linked Contact is left out", func(t *testing.T) {
		other := &models.Company{Name: "Linked Corp", Status: models.StatusActive}
		require.NoError(t, db.Create(other).Error)
		linked := &models.Contact{CompanyID: other.ID, Name: "Sam linked", Email: "sam.park@example.com", Status: models.StatusActive}
		require.NoError(t, db.Create(linked).Error)
		withContact := &models.Lead{Name: "Sam Park", Email: "sam.park@example.com", ContactID: &linked.ID,
			Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(withContact).Error)

		_, out := get(withContact.ID, rep)
		for _, ct := range out.Data.Contacts {
			assert.NotEqual(t, linked.ID, ct.ID)
		}
		_, out = get(lead.ID, rep)
		found := false
		for _, ct := range out.Data.Contacts {
			found = found || ct.ID == linked.ID
		}
		assert.True(t, found, "another Lead still sees it")
		require.NoError(t, db.Delete(linked).Error)
	})

	t.Run("404 for a missing or deleted lead", func(t *testing.T) {
		resp, _ := get(999999, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		resp, _ = get(deleted.ID, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("role gate", func(t *testing.T) {
		for _, role := range models.SalesPipelineRoles {
			user := testutil.CreateUser(t, db, role)
			resp, _ := get(lead.ID, user)
			assert.Equal(t, http.StatusOK, resp.StatusCode, role)
		}
		operation := testutil.CreateUser(t, db, models.RoleOperation)
		resp, _ := get(lead.ID, operation)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
}
