package apitests

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/database"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

// Lead.contact_id, the Contact/Prospect duplicates endpoints, "Not a
// duplicate" and the Lead merge.

func getDuplicates(t *testing.T, app *fiber.App, kind string, id uint, user *models.User) (*http.Response, leadDuplicatesBody) {
	t.Helper()
	var out leadDuplicatesBody
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/"+kind+"/"+itoa(id)+"/duplicates", nil, user.ID, user.Role), &out)
	return resp, out
}

type dupIDs struct{ leads, contacts, prospects []uint }

func idsOf(out leadDuplicatesBody) dupIDs {
	ids := dupIDs{leads: []uint{}, contacts: []uint{}, prospects: []uint{}}
	for _, l := range out.Data.Leads {
		ids.leads = append(ids.leads, l.ID)
	}
	for _, c := range out.Data.Contacts {
		ids.contacts = append(ids.contacts, c.ID)
	}
	for _, p := range out.Data.Prospects {
		ids.prospects = append(ids.prospects, p.ID)
	}
	return ids
}

func TestContactDuplicates(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	home := seedNamedCompany(t, db, models.Company{Name: "Home Co"})
	other := seedNamedCompany(t, db, models.Company{Name: "Other Co"})

	contact := &models.Contact{CompanyID: home.ID, Name: "Ann Lee", Email: "ann@example.com", Phone: "081 111 2222", Status: models.StatusActive}
	sameElsewhere := &models.Contact{CompanyID: other.ID, Name: "Ann L.", Email: "ANN@example.com", Status: models.StatusActive}
	sameHome := &models.Contact{CompanyID: home.ID, Name: "Ann again", Phone: "+66 81-111-2222", Status: models.StatusActive}
	for _, c := range []*models.Contact{contact, sameElsewhere, sameHome} {
		require.NoError(t, db.Create(c).Error)
	}

	leadLinked := &models.Lead{Name: "Ann linked", Email: "ann@example.com", ContactID: &contact.ID, Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	leadAtHome := &models.Lead{Name: "Ann home", CompanyID: &home.ID, Email: "ann@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	leadOther := &models.Lead{Name: "Ann other", CompanyID: &other.ID, Phone: "0811112222", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	leadNoCompany := &models.Lead{Name: "Ann free", Email: "ann@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	for _, l := range []*models.Lead{leadLinked, leadAtHome, leadOther, leadNoCompany} {
		require.NoError(t, db.Create(l).Error)
	}
	deal := &models.Deal{CompanyID: other.ID, ContactID: contact.ID, Title: "Ann deal", Stage: models.DealStageQualified, Status: models.DealStatusOpen}
	require.NoError(t, db.Create(deal).Error)
	leadConverted := &models.Lead{Name: "Ann converted", Email: "ann@example.com", ConvertedDealID: &deal.ID, Source: models.LeadSourceWebsite, Status: models.LeadStatusQualified}
	require.NoError(t, db.Create(leadConverted).Error)

	prospectHome := &models.Prospect{Name: "Ann P home", CompanyID: &home.ID, Email: "ann@example.com", Source: "Website", Status: models.ProspectStatusNew}
	prospectFree := &models.Prospect{Name: "Ann P", Email: "ann@example.com", Source: "Website", Status: models.ProspectStatusNew}
	prospectToLinked := &models.Prospect{Name: "Ann P conv", Email: "ann@example.com", Source: "Website", Status: models.ProspectStatusConverted, ConvertedLeadID: &leadLinked.ID}
	for _, p := range []*models.Prospect{prospectHome, prospectFree, prospectToLinked} {
		require.NoError(t, db.Create(p).Error)
	}

	resp, out := getDuplicates(t, app, "contacts", contact.ID, rep)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	ids := idsOf(out)
	assert.Equal(t, []uint{sameElsewhere.ID, sameHome.ID}, ids.contacts, "Contacts at any Company")
	assert.Equal(t, []uint{leadOther.ID, leadNoCompany.ID}, ids.leads, "linked, same-company and Deal-on-this-contact Leads left out")
	assert.Equal(t, []uint{prospectFree.ID}, ids.prospects)
	assert.Equal(t, []string{"phone"}, out.Data.Leads[0].Matched)
	assert.Equal(t, []string{"email"}, out.Data.Prospects[0].Matched)

	t.Run("no email and no phone", func(t *testing.T) {
		bare := seedContact(t, db, home.ID)
		require.NoError(t, db.Model(bare).Updates(map[string]interface{}{"email": "", "phone": ""}).Error)
		var raw map[string]map[string][]interface{}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/contacts/"+itoa(bare.ID)+"/duplicates", nil, rep.ID, rep.Role), &raw)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		for _, k := range []string{"leads", "contacts", "prospects"} {
			assert.NotNil(t, raw["data"][k], k)
			assert.Empty(t, raw["data"][k], k)
		}
	})

	t.Run("404 and role gate", func(t *testing.T) {
		resp, _ := getDuplicates(t, app, "contacts", 999999, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		op := testutil.CreateUser(t, db, models.RoleOperation)
		resp, _ = getDuplicates(t, app, "contacts", contact.ID, op)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
}

func TestProspectDuplicates(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	home := seedNamedCompany(t, db, models.Company{Name: "Home Co"})
	other := seedNamedCompany(t, db, models.Company{Name: "Other Co"})

	ownContact := &models.Contact{CompanyID: other.ID, Name: "Bo own", Email: "bo@example.com", Status: models.StatusActive}
	homeContact := &models.Contact{CompanyID: home.ID, Name: "Bo home", Email: "bo@example.com", Status: models.StatusActive}
	otherContact := &models.Contact{CompanyID: other.ID, Name: "Bo other", Phone: "0822223333", Status: models.StatusActive}
	for _, c := range []*models.Contact{ownContact, homeContact, otherContact} {
		require.NoError(t, db.Create(c).Error)
	}
	convertedLead := &models.Lead{Name: "Bo lead", CompanyID: &other.ID, ContactID: &ownContact.ID, Email: "bo@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	require.NoError(t, db.Create(convertedLead).Error)

	prospect := &models.Prospect{Name: "Bo", CompanyID: &home.ID, Email: "bo@example.com", Phone: "082-222-3333", Source: "Website",
		Status: models.ProspectStatusConverted, ConvertedLeadID: &convertedLead.ID}
	require.NoError(t, db.Create(prospect).Error)
	fromProspect := &models.Lead{Name: "Bo from", ProspectID: &prospect.ID, Email: "bo@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	homeLead := &models.Lead{Name: "Bo home lead", CompanyID: &home.ID, Phone: "0822223333", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	freeLead := &models.Lead{Name: "Bo free", Email: "BO@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	for _, l := range []*models.Lead{fromProspect, homeLead, freeLead} {
		require.NoError(t, db.Create(l).Error)
	}
	sameProspect := &models.Prospect{Name: "Bo again", CompanyID: &home.ID, Email: "bo@example.com", Source: "Website", Status: models.ProspectStatusNew}
	require.NoError(t, db.Create(sameProspect).Error)

	resp, out := getDuplicates(t, app, "prospects", prospect.ID, rep)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	ids := idsOf(out)
	assert.Equal(t, []uint{sameProspect.ID}, ids.prospects, "same-type candidates at its own company still count")
	assert.Equal(t, []uint{freeLead.ID}, ids.leads)
	assert.Equal(t, []uint{otherContact.ID}, ids.contacts, "converted Lead's Contact and same-company Contacts left out")
	assert.Equal(t, "New", out.Data.Prospects[0].Status)

	resp, _ = getDuplicates(t, app, "prospects", 999999, rep)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func postDismiss(t *testing.T, app *fiber.App, kind string, id uint, body interface{}, user *models.User) (*http.Response, mergeOut) {
	t.Helper()
	var out mergeOut
	resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/"+kind+"/"+itoa(id)+"/duplicates/dismiss", body, user.ID, user.Role), &out)
	return resp, out
}

func TestDismissDuplicate(t *testing.T) {
	app, db := testutil.App(t)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	company := seedCompany(t, db)

	lead := &models.Lead{Name: "Cy", Email: "cy@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	other := &models.Lead{Name: "Cy 2", Email: "cy@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	for _, l := range []*models.Lead{lead, other} {
		require.NoError(t, db.Create(l).Error)
	}
	contact := &models.Contact{CompanyID: company.ID, Name: "Cy", Email: "cy@example.com", Status: models.StatusActive}
	require.NoError(t, db.Create(contact).Error)
	prospect := &models.Prospect{Name: "Cy", Email: "cy@example.com", Source: "Website", Status: models.ProspectStatusNew}
	require.NoError(t, db.Create(prospect).Error)

	_, out := getDuplicates(t, app, "leads", lead.ID, rep)
	require.Equal(t, dupIDs{leads: []uint{other.ID}, contacts: []uint{contact.ID}, prospects: []uint{prospect.ID}}, idsOf(out))

	t.Run("dismissed both ways, idempotent, audited once", func(t *testing.T) {
		var ok struct {
			Data struct {
				Dismissed bool `json:"dismissed"`
			} `json:"data"`
		}
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/duplicates/dismiss",
			map[string]interface{}{"kind": "contact", "id": contact.ID}, rep.ID, rep.Role), &ok)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.True(t, ok.Data.Dismissed)
		// Repeat, and the same pair from the other side.
		resp, _ = postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "contact", "id": contact.ID}, rep)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		resp, _ = postDismiss(t, app, "contacts", contact.ID, map[string]interface{}{"kind": "lead", "id": lead.ID}, rep)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var n int64
		require.NoError(t, db.Model(&models.DuplicateDismissal{}).Count(&n).Error)
		assert.EqualValues(t, 1, n)
		require.NoError(t, db.Model(&models.AuditLogEntry{}).Where("action = ?", "duplicate_dismissed").Count(&n).Error)
		assert.EqualValues(t, 1, n)

		_, out := getDuplicates(t, app, "leads", lead.ID, rep)
		assert.Empty(t, out.Data.Contacts)
		assert.Len(t, out.Data.Leads, 1)
		_, out = getDuplicates(t, app, "contacts", contact.ID, rep)
		assert.Equal(t, []uint{other.ID}, idsOf(out).leads, "symmetric")

		// Same-type pair, dismissed from the higher id.
		resp, _ = postDismiss(t, app, "leads", other.ID, map[string]interface{}{"kind": "lead", "id": lead.ID}, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_, out = getDuplicates(t, app, "leads", lead.ID, rep)
		assert.Empty(t, out.Data.Leads)
		// Prospect side.
		resp, _ = postDismiss(t, app, "prospects", prospect.ID, map[string]interface{}{"kind": "lead", "id": lead.ID}, rep)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_, out = getDuplicates(t, app, "leads", lead.ID, rep)
		assert.Empty(t, out.Data.Prospects)
		_, out = getDuplicates(t, app, "prospects", prospect.ID, rep)
		assert.Equal(t, []uint{other.ID}, idsOf(out).leads)
	})

	t.Run("422 and 404", func(t *testing.T) {
		resp, out := postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "deal", "id": 1}, rep)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, []string{"invalid"}, out.Error.Fields["kind"])
		resp, out = postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "lead"}, rep)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, []string{"required"}, out.Error.Fields["id"])
		resp, out = postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "lead", "id": lead.ID}, rep)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, []string{"self"}, out.Error.Fields["id"])
		resp, _ = postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "prospect", "id": 999999}, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		resp, _ = postDismiss(t, app, "contacts", 999999, map[string]interface{}{"kind": "lead", "id": lead.ID}, rep)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		op := testutil.CreateUser(t, db, models.RoleOperation)
		resp, _ = postDismiss(t, app, "leads", lead.ID, map[string]interface{}{"kind": "lead", "id": other.ID}, op)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
}

func TestLeadMerge(t *testing.T) {
	app, db := testutil.App(t)
	manager := testutil.CreateUser(t, db, models.RoleSalesManager)
	company := seedCompany(t, db)

	target := &models.Lead{Name: "Dee", Email: "dee@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew, Tags: pq.StringArray{"vip"}}
	s1 := &models.Lead{Name: "Dee 1", Email: "other@example.com", Phone: "0833334444", CompanyID: &company.ID, JobTitle: "CTO",
		IsDecisionMaker: true, Notes: "from s1", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew, Tags: pq.StringArray{"hot"}}
	s2 := &models.Lead{Name: "Dee 2", Phone: "0899999999", JobTitle: "CEO", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	for _, l := range []*models.Lead{target, s1, s2} {
		require.NoError(t, db.Create(l).Error)
	}
	activity := &models.Activity{RelatedType: models.RelatedTypeLead, RelatedID: s1.ID, Type: "note", Subject: "Called"}
	require.NoError(t, db.Create(activity).Error)
	task := &models.Task{RelatedType: models.RelatedTypeLead, RelatedID: s2.ID, Title: "Follow up", Status: models.TaskStatusPending}
	require.NoError(t, db.Create(task).Error)
	event := &models.LeadEvent{LeadID: s1.ID, Type: "demo_request", Source: "manual"}
	require.NoError(t, db.Create(event).Error)
	prospect := &models.Prospect{Name: "Dee P", Source: "Website", Status: models.ProspectStatusConverted, ConvertedLeadID: &s2.ID}
	require.NoError(t, db.Create(prospect).Error)
	require.NoError(t, db.Create(&models.DuplicateDismissal{AType: models.DuplicateKindLead, AID: s1.ID, BType: models.DuplicateKindProspect, BID: prospect.ID}).Error)

	t.Run("roles", func(t *testing.T) {
		for _, role := range []models.Role{models.RoleSalesRep, models.RoleMarketing, models.RoleOperation} {
			u := testutil.CreateUser(t, db, role)
			resp, _ := postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{s1.ID}}, u)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode, role)
		}
	})

	t.Run("validation", func(t *testing.T) {
		resp, out := postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{}}, manager)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.NotEmpty(t, out.Error.Fields["source_ids"])
		resp, _ = postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{target.ID}}, manager)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		resp, _ = postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{s1.ID, s1.ID}}, manager)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		resp, _ = postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{999999}}, manager)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		deal := seedDeal(t, db, nil)
		converted := &models.Lead{Name: "Dee conv", Source: models.LeadSourceWebsite, Status: models.LeadStatusQualified, ConvertedDealID: &deal.ID}
		require.NoError(t, db.Create(converted).Error)
		resp, out = postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{s1.ID, converted.ID}}, manager)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
		assert.Equal(t, []string{"converted"}, out.Error.Fields["source_ids"])
		var live int64
		require.NoError(t, db.Model(&models.Lead{}).Where("id = ?", s1.ID).Count(&live).Error)
		assert.EqualValues(t, 1, live, "rolled back")
	})

	t.Run("moves, fills, conflicts, deletes", func(t *testing.T) {
		resp, out := postMerge(t, app, "leads", target.ID, map[string]interface{}{"source_ids": []uint{s1.ID, s2.ID}}, manager)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.EqualValues(t, 1, out.Data.Moved["activities"])
		assert.EqualValues(t, 1, out.Data.Moved["tasks"])
		assert.EqualValues(t, 1, out.Data.Moved["lead_events"])
		assert.EqualValues(t, 1, out.Data.Moved["prospects"])
		assert.EqualValues(t, 0, out.Data.Moved["attachments"])
		assert.EqualValues(t, 4, out.Data.Moved["total"])
		assert.Contains(t, out.Data.Filled, "phone")
		assert.Contains(t, out.Data.Filled, "company_id")
		assert.Contains(t, out.Data.Filled, "job_title")
		assert.Contains(t, out.Data.Filled, "is_decision_maker")
		assert.Contains(t, out.Data.Filled, "tags")
		assert.NotContains(t, out.Data.Filled, "email")
		assert.ElementsMatch(t, []mergeConflictOut{
			{Field: "email", SourceID: s1.ID, Value: "other@example.com"},
			{Field: "phone", SourceID: s2.ID, Value: "0899999999"},
		}, out.Data.Conflicts)
		assert.Equal(t, "dee@example.com", out.Data.Target["email"])
		assert.Equal(t, "0833334444", out.Data.Target["phone"])
		assert.Equal(t, "CTO", out.Data.Target["job_title"], "first source wins")
		assert.Equal(t, "Dee", out.Data.Target["name"])
		assert.ElementsMatch(t, []interface{}{"vip", "hot"}, out.Data.Target["tags"])

		var moved models.Activity
		require.NoError(t, db.First(&moved, activity.ID).Error)
		assert.Equal(t, target.ID, moved.RelatedID)
		var p models.Prospect
		require.NoError(t, db.First(&p, prospect.ID).Error)
		assert.Equal(t, target.ID, *p.ConvertedLeadID)
		var n int64
		require.NoError(t, db.Model(&models.Lead{}).Where("id IN ?", []uint{s1.ID, s2.ID}).Count(&n).Error)
		assert.Zero(t, n, "sources soft-deleted")
		require.NoError(t, db.Model(&models.DuplicateDismissal{}).Count(&n).Error)
		assert.Zero(t, n, "sources' dismissals dropped")
		require.NoError(t, db.Model(&models.AuditLogEntry{}).Where("entity_type = ? AND action = ?", "lead", "merged_into").Count(&n).Error)
		assert.EqualValues(t, 2, n)
		require.NoError(t, db.Model(&models.AuditLogEntry{}).Where("entity_type = ? AND entity_id = ? AND action = ?", "lead", target.ID, "merged").Count(&n).Error)
		assert.EqualValues(t, 1, n)
	})

	t.Run("a converted target is fine", func(t *testing.T) {
		deal := seedDeal(t, db, nil)
		convTarget := &models.Lead{Name: "Conv", Source: models.LeadSourceWebsite, Status: models.LeadStatusQualified, ConvertedDealID: &deal.ID}
		src := &models.Lead{Name: "Src", Email: "src@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(convTarget).Error)
		require.NoError(t, db.Create(src).Error)
		resp, out := postMerge(t, app, "leads", convTarget.ID, map[string]interface{}{"source_ids": []uint{src.ID}}, manager)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "src@example.com", out.Data.Target["email"])
	})
}

// Prospect → Lead Convert links the Lead to the Contact it resolved, Lead →
// Deal Convert reuses it, and a Contact merge repoints it.
func TestLeadContactLink(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	company := seedCompany(t, db)
	call := func(method, path string, body interface{}, out interface{}) int {
		t.Helper()
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out).StatusCode
	}

	prospect := &models.Prospect{Name: "Eve", CompanyID: &company.ID, Email: "eve@example.com", Phone: "0844445555", Source: "Website", Status: models.ProspectStatusEngaging}
	require.NoError(t, db.Create(prospect).Error)
	var conv struct {
		Data struct {
			Lead    models.Lead    `json:"lead"`
			Contact models.Contact `json:"contact"`
		} `json:"data"`
	}
	require.Equal(t, http.StatusOK, call(http.MethodPost, "/api/v1/prospects/"+itoa(prospect.ID)+"/convert", map[string]interface{}{}, &conv))
	require.NotNil(t, conv.Data.Lead.ContactID)
	assert.Equal(t, conv.Data.Contact.ID, *conv.Data.Lead.ContactID)
	leadID, contactID := conv.Data.Lead.ID, conv.Data.Contact.ID

	t.Run("contact_id is always in the JSON and server-written only", func(t *testing.T) {
		var raw map[string]map[string]interface{}
		require.Equal(t, http.StatusOK, call(http.MethodGet, "/api/v1/leads/"+itoa(seedLead(t, db, nil).ID), nil, &raw))
		v, ok := raw["data"]["contact_id"]
		assert.True(t, ok)
		assert.Nil(t, v)

		var created struct {
			Data models.Lead `json:"data"`
		}
		require.Equal(t, http.StatusCreated, call(http.MethodPost, "/api/v1/leads?allow_duplicate=true", map[string]interface{}{
			"name": "Other", "source": "Website", "contact_id": contactID,
		}, &created))
		assert.Nil(t, created.Data.ContactID)

		require.Equal(t, http.StatusOK, call(http.MethodPatch, "/api/v1/leads/"+itoa(leadID), map[string]interface{}{"contact_id": nil, "notes": "x"}, nil))
		var lead models.Lead
		require.NoError(t, db.First(&lead, leadID).Error)
		require.NotNil(t, lead.ContactID)
		assert.Equal(t, contactID, *lead.ContactID)
	})

	t.Run("Lead Convert reuses the linked Contact", func(t *testing.T) {
		// The email changed since, so email matching alone wouldn't find it.
		require.NoError(t, db.Model(&models.Lead{}).Where("id = ?", leadID).Update("email", "eve.new@example.com").Error)
		var dealConv struct {
			Data struct {
				Deal    models.Deal    `json:"deal"`
				Contact models.Contact `json:"contact"`
			} `json:"data"`
		}
		require.Equal(t, http.StatusOK, call(http.MethodPost, "/api/v1/leads/"+itoa(leadID)+"/convert", map[string]interface{}{
			"deal": map[string]interface{}{"title": "Eve deal", "value": 100},
		}, &dealConv))
		assert.Equal(t, contactID, dealConv.Data.Contact.ID)
		assert.Equal(t, contactID, dealConv.Data.Deal.ContactID)
	})

	t.Run("a linked Contact at another Company isn't reused", func(t *testing.T) {
		other := seedNamedCompany(t, db, models.Company{Name: "Elsewhere"})
		elsewhere := seedContact(t, db, other.ID)
		lead := &models.Lead{Name: "Fay", CompanyID: &company.ID, ContactID: &elsewhere.ID, Email: "fay@example.com", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(lead).Error)
		var dealConv struct {
			Data struct {
				Contact models.Contact `json:"contact"`
			} `json:"data"`
		}
		require.Equal(t, http.StatusOK, call(http.MethodPost, "/api/v1/leads/"+itoa(lead.ID)+"/convert", map[string]interface{}{
			"deal": map[string]interface{}{"title": "Fay deal", "value": 1},
		}, &dealConv))
		assert.NotEqual(t, elsewhere.ID, dealConv.Data.Contact.ID)
		assert.Equal(t, company.ID, dealConv.Data.Contact.CompanyID)
	})

	t.Run("Contact merge repoints leads.contact_id", func(t *testing.T) {
		target := seedContact(t, db, company.ID)
		var out mergeOut
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodPost, "/api/v1/contacts/"+itoa(target.ID)+"/merge",
			map[string]interface{}{"source_ids": []uint{contactID}}, admin.ID, admin.Role), &out)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.EqualValues(t, 1, out.Data.Moved["leads_linked"])
		var lead models.Lead
		require.NoError(t, db.First(&lead, leadID).Error)
		assert.Equal(t, target.ID, *lead.ContactID)
	})
}

func TestBackfillLeadContactIDs(t *testing.T) {
	_, db := testutil.App(t)
	company := seedCompany(t, db)
	other := seedNamedCompany(t, db, models.Company{Name: "Other"})
	prospect := seedProspect(t, db, &company.ID)

	deletedMatch := &models.Contact{CompanyID: company.ID, Name: "Old", Email: "gus@example.com", Status: models.StatusActive}
	byPhone := &models.Contact{CompanyID: company.ID, Name: "By phone", Phone: "+66 85 555 6666", Status: models.StatusActive}
	byEmail := &models.Contact{CompanyID: company.ID, Name: "By email", Email: " GUS@example.com", Status: models.StatusActive}
	elsewhere := &models.Contact{CompanyID: other.ID, Name: "Elsewhere", Email: "hal@example.com", Status: models.StatusActive}
	for _, c := range []*models.Contact{deletedMatch, byPhone, byEmail, elsewhere} {
		require.NoError(t, db.Create(c).Error)
	}
	require.NoError(t, db.Delete(deletedMatch).Error)

	mk := func(email, phone string, prospectID, companyID *uint) *models.Lead {
		l := &models.Lead{Name: "L", Email: email, Phone: phone, ProspectID: prospectID, CompanyID: companyID, Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
		require.NoError(t, db.Create(l).Error)
		return l
	}
	emailFirst := mk("gus@example.com", "0855556666", &prospect.ID, &company.ID)
	phoneOnly := mk("", "085-555-6666", &prospect.ID, &company.ID)
	noProspect := mk("gus@example.com", "", nil, &company.ID)
	wrongCompany := mk("hal@example.com", "", &prospect.ID, &company.ID)
	alreadySet := mk("gus@example.com", "", &prospect.ID, &company.ID)
	require.NoError(t, db.Model(alreadySet).Update("contact_id", elsewhere.ID).Error)

	require.NoError(t, database.BackfillLeadContactIDs(db))
	get := func(l *models.Lead) *uint {
		var got models.Lead
		require.NoError(t, db.First(&got, l.ID).Error)
		return got.ContactID
	}
	require.NotNil(t, get(emailFirst))
	assert.Equal(t, byEmail.ID, *get(emailFirst), "email beats phone, deleted Contacts skipped")
	require.NotNil(t, get(phoneOnly))
	assert.Equal(t, byPhone.ID, *get(phoneOnly))
	assert.Nil(t, get(noProspect))
	assert.Nil(t, get(wrongCompany))
	assert.Equal(t, elsewhere.ID, *get(alreadySet), "never overwritten")

	before := rowVersion(t, db, "leads", emailFirst.ID)
	require.NoError(t, database.BackfillLeadContactIDs(db))
	assert.Equal(t, before, rowVersion(t, db, "leads", emailFirst.ID), "re-run writes nothing")
}
