package apitests

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/testutil"
)

func seedAdCampaign(t *testing.T, db *gorm.DB, name, utm string) *models.AdCampaign {
	t.Helper()
	cmp := &models.AdCampaign{Name: name, Platform: models.AdPlatformFacebook, UTMCampaign: utm, Status: models.AdCampaignStatusActive}
	require.NoError(t, db.Create(cmp).Error)
	return cmp
}

type adCampaignOut struct {
	Data models.AdCampaign `json:"data"`
}

// Attribution on Prospect/Lead/Deal (2026-12-05).
func TestAdAttribution_Fields(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	spring := seedAdCampaign(t, db, "Spring sale", "spring_2026")
	deleted := seedAdCampaign(t, db, "Old", "old")
	require.NoError(t, db.Delete(deleted).Error)

	call := func(method, path string, body interface{}, out interface{}) int {
		t.Helper()
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, admin.ID, admin.Role), out).StatusCode
	}

	var lead struct {
		Data models.Lead `json:"data"`
	}
	t.Run("create stores and trims, explicit id", func(t *testing.T) {
		require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/leads", map[string]interface{}{
			"name": "Ann", "source": "Website", "ad_campaign_id": spring.ID,
			"utm_source": " facebook ", "utm_medium": "paid_social", "utm_campaign": "spring_2026",
			"utm_content": "video", "utm_term": "crm", "click_id": "fbclid123",
		}, &lead))
		assert.Equal(t, spring.ID, *lead.Data.AdCampaignID)
		assert.Equal(t, "facebook", lead.Data.UTMSource)
		assert.Equal(t, "fbclid123", lead.Data.ClickID)
	})

	t.Run("PUT without the keys keeps them", func(t *testing.T) {
		var out struct {
			Data models.Lead `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, call(http.MethodPut, "/api/v1/leads/"+itoa(lead.Data.ID), map[string]interface{}{
			"name": "Ann B", "source": "Website", "status": lead.Data.Status,
		}, &out))
		require.NotNil(t, out.Data.AdCampaignID)
		assert.Equal(t, spring.ID, *out.Data.AdCampaignID)
		assert.Equal(t, "facebook", out.Data.UTMSource)
		assert.Equal(t, "crm", out.Data.UTMTerm)
	})

	t.Run("a link to a since-deleted campaign doesn't block saving", func(t *testing.T) {
		require.NoError(t, db.Model(&models.Lead{}).Where("id = ?", lead.Data.ID).Update("ad_campaign_id", deleted.ID).Error)
		require.Equal(t, fiber.StatusOK, call(http.MethodPut, "/api/v1/leads/"+itoa(lead.Data.ID), map[string]interface{}{
			"name": "Ann B", "source": "Website", "status": lead.Data.Status, "ad_campaign_id": deleted.ID,
		}, nil), "unchanged id")
		require.NoError(t, db.Model(&models.Lead{}).Where("id = ?", lead.Data.ID).Update("ad_campaign_id", spring.ID).Error)
	})

	t.Run("PUT with null / empty clears", func(t *testing.T) {
		var out struct {
			Data models.Lead `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, call(http.MethodPut, "/api/v1/leads/"+itoa(lead.Data.ID), map[string]interface{}{
			"name": "Ann B", "source": "Website", "status": lead.Data.Status,
			"ad_campaign_id": nil, "utm_campaign": "", "utm_source": nil,
		}, &out))
		assert.Nil(t, out.Data.AdCampaignID)
		assert.Equal(t, "", out.Data.UTMCampaign)
		assert.Equal(t, "", out.Data.UTMSource)
		assert.Equal(t, "paid_social", out.Data.UTMMedium, "omitted key kept")
	})

	t.Run("invalid or deleted ad_campaign_id is 422", func(t *testing.T) {
		var errOut struct {
			Error struct {
				Fields map[string][]string `json:"fields"`
			} `json:"error"`
		}
		assert.Equal(t, fiber.StatusUnprocessableEntity, call(http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "X", "source": "Social Media", "ad_campaign_id": 9999,
		}, &errOut))
		assert.Equal(t, []string{"invalid"}, errOut.Error.Fields["ad_campaign_id"])
		assert.Equal(t, fiber.StatusUnprocessableEntity, call(http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "X", "source": "Social Media", "ad_campaign_id": deleted.ID,
		}, nil))
		assert.Equal(t, fiber.StatusUnprocessableEntity, call(http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "X", "source": "Social Media", "utm_term": strings.Repeat("a", 256),
		}, nil))
	})

	t.Run("auto-links by utm_campaign", func(t *testing.T) {
		var out struct {
			Data models.Prospect `json:"data"`
		}
		require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "Bo", "source": "Social Media", "utm_campaign": " SPRING_2026 ",
		}, &out))
		require.NotNil(t, out.Data.AdCampaignID)
		assert.Equal(t, spring.ID, *out.Data.AdCampaignID)

		// A deleted campaign's utm never links.
		require.Equal(t, fiber.StatusCreated, call(http.MethodPost, "/api/v1/prospects", map[string]interface{}{
			"name": "Cy", "source": "Social Media", "utm_campaign": "old",
		}, &out))
		assert.Nil(t, out.Data.AdCampaignID)

		deal := seedDeal(t, db, nil)
		var dealOut struct {
			Data models.Deal `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, call(http.MethodPut, "/api/v1/deals/"+itoa(deal.ID), map[string]interface{}{
			"company_id": deal.CompanyID, "contact_id": deal.ContactID, "title": deal.Title, "value": deal.Value,
			"stage": deal.Stage, "utm_campaign": "spring_2026",
		}, &dealOut))
		require.NotNil(t, dealOut.Data.AdCampaignID)
		assert.Equal(t, spring.ID, *dealOut.Data.AdCampaignID)
	})

	t.Run("conversions carry attribution over", func(t *testing.T) {
		prospect := seedProspect(t, db, nil)
		require.NoError(t, db.Model(prospect).Updates(map[string]interface{}{
			"ad_campaign_id": spring.ID, "utm_source": "facebook", "utm_campaign": "spring_2026", "click_id": "fb1",
		}).Error)
		var conv struct {
			Data struct {
				Lead models.Lead `json:"lead"`
			} `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, call(http.MethodPost, "/api/v1/prospects/"+itoa(prospect.ID)+"/convert", map[string]interface{}{}, &conv))
		require.NotNil(t, conv.Data.Lead.AdCampaignID)
		assert.Equal(t, spring.ID, *conv.Data.Lead.AdCampaignID)
		assert.Equal(t, "facebook", conv.Data.Lead.UTMSource)
		assert.Equal(t, "fb1", conv.Data.Lead.ClickID)

		var dealConv struct {
			Data struct {
				Deal models.Deal `json:"deal"`
			} `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, call(http.MethodPost, "/api/v1/leads/"+itoa(conv.Data.Lead.ID)+"/convert", map[string]interface{}{
			"deal": map[string]interface{}{"title": "Ad deal", "value": 100, "utm_term": "override"},
		}, &dealConv))
		require.NotNil(t, dealConv.Data.Deal.AdCampaignID)
		assert.Equal(t, spring.ID, *dealConv.Data.Deal.AdCampaignID)
		assert.Equal(t, "spring_2026", dealConv.Data.Deal.UTMCampaign)
		assert.Equal(t, "fb1", dealConv.Data.Deal.ClickID)
		assert.Equal(t, "override", dealConv.Data.Deal.UTMTerm, "a key sent in deal wins")
	})

	t.Run("lists filter by ad_campaign_id", func(t *testing.T) {
		for _, path := range []string{"/api/v1/prospects", "/api/v1/leads", "/api/v1/deals"} {
			ids := listIDs(t, app, path+"?ad_campaign_id="+itoa(spring.ID), admin.ID, admin.Role)
			assert.NotEmpty(t, ids, path)
			var count int64
			table := strings.TrimPrefix(path, "/api/v1/")
			require.NoError(t, db.Table(table).Where("deleted_at IS NULL AND ad_campaign_id = ?", spring.ID).Count(&count).Error)
			assert.Len(t, ids, int(count), path)
			assert.Empty(t, listIDs(t, app, path+"?ad_campaign_id=abc", admin.ID, admin.Role), path)
		}
	})
}

func TestAdCampaigns_CRUDAndRoles(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)
	rep := testutil.CreateUser(t, db, models.RoleSalesRep)
	production := testutil.CreateUser(t, db, models.RoleProduction)
	operation := testutil.CreateUser(t, db, models.RoleOperation)

	as := func(u *models.User, method, path string, body interface{}, out interface{}) int {
		t.Helper()
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, u.ID, u.Role), out).StatusCode
	}
	body := map[string]interface{}{
		"name": "Brand FB", "platform": "facebook", "utm_campaign": "Brand_FB", "start_date": "2026-11-01",
		"end_date": "2026-12-31", "budget": 10000.567, "notes": "x",
	}

	var created adCampaignOut
	require.Equal(t, fiber.StatusCreated, as(marketing, http.MethodPost, "/api/v1/ad-campaigns", body, &created))
	assert.Equal(t, models.AdCampaignStatusActive, created.Data.Status)
	assert.Equal(t, "2026-11-01", *created.Data.StartDate)
	assert.Equal(t, 10000.57, *created.Data.Budget)
	id := itoa(created.Data.ID)

	t.Run("roles", func(t *testing.T) {
		assert.Equal(t, fiber.StatusOK, as(rep, http.MethodGet, "/api/v1/ad-campaigns", nil, nil))
		assert.Equal(t, fiber.StatusOK, as(rep, http.MethodGet, "/api/v1/ad-campaigns/"+id, nil, nil))
		assert.Equal(t, fiber.StatusForbidden, as(rep, http.MethodPost, "/api/v1/ad-campaigns", body, nil))
		assert.Equal(t, fiber.StatusForbidden, as(rep, http.MethodPut, "/api/v1/ad-campaigns/"+id+"/spend", map[string]interface{}{"month": "2026-11", "amount": 1}, nil))
		assert.Equal(t, fiber.StatusForbidden, as(rep, http.MethodDelete, "/api/v1/ad-campaigns/"+id, nil, nil))
		for _, u := range []*models.User{production, operation} {
			assert.Equal(t, fiber.StatusForbidden, as(u, http.MethodGet, "/api/v1/ad-campaigns", nil, nil))
			assert.Equal(t, fiber.StatusForbidden, as(u, http.MethodGet, "/api/v1/ad-campaigns/"+id, nil, nil))
		}
	})

	t.Run("utm_campaign unique case-insensitively", func(t *testing.T) {
		dup := map[string]interface{}{"name": "Other", "platform": "google", "utm_campaign": " brand_fb "}
		var errOut struct {
			Error struct {
				Fields      map[string][]string `json:"fields"`
				DuplicateOf []uint              `json:"duplicate_of"`
			} `json:"error"`
		}
		assert.Equal(t, fiber.StatusConflict, as(marketing, http.MethodPost, "/api/v1/ad-campaigns", dup, &errOut))
		assert.Equal(t, []string{"duplicate"}, errOut.Error.Fields["utm_campaign"])
		assert.Equal(t, []uint{created.Data.ID}, errOut.Error.DuplicateOf)
		// Its own value on update is fine.
		assert.Equal(t, fiber.StatusOK, as(marketing, http.MethodPut, "/api/v1/ad-campaigns/"+id, body, nil))
	})

	t.Run("validation", func(t *testing.T) {
		bad := func(patch map[string]interface{}) int {
			b := map[string]interface{}{"name": "V", "platform": "google"}
			for k, v := range patch {
				b[k] = v
			}
			return as(marketing, http.MethodPost, "/api/v1/ad-campaigns", b, nil)
		}
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"start_date": "2026-12-02", "end_date": "2026-12-01"}))
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"name": " "}))
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"platform": "myspace"}))
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"budget": -1}))
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"status": "paused"}))
		assert.Equal(t, fiber.StatusUnprocessableEntity, bad(map[string]interface{}{"start_date": "soon"}))
		assert.Equal(t, fiber.StatusCreated, bad(map[string]interface{}{"start_date": "2026-12-01", "end_date": "2026-12-01"}))
	})

	t.Run("update, list filters and order, audit", func(t *testing.T) {
		upd := map[string]interface{}{"name": "Brand FB 2", "platform": "facebook", "utm_campaign": "Brand_FB", "status": "ended"}
		var out adCampaignOut
		require.Equal(t, fiber.StatusOK, as(marketing, http.MethodPut, "/api/v1/ad-campaigns/"+id, upd, &out))
		assert.Equal(t, models.AdCampaignStatusEnded, out.Data.Status)
		assert.Nil(t, out.Data.Budget, "full update")

		var list struct {
			Data []models.AdCampaign `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, as(rep, http.MethodGet, "/api/v1/ad-campaigns", nil, &list))
		require.Len(t, list.Data, 2)
		assert.Equal(t, models.AdCampaignStatusActive, list.Data[0].Status, "active first")
		require.Equal(t, fiber.StatusOK, as(rep, http.MethodGet, "/api/v1/ad-campaigns?search=brand&status=ended&platform=facebook", nil, &list))
		require.Len(t, list.Data, 1)

		var audits int64
		db.Model(&models.AuditLogEntry{}).Where("entity_type = 'ad_campaign' AND entity_id = ? AND action IN ('created','updated')", created.Data.ID).Count(&audits)
		assert.GreaterOrEqual(t, audits, int64(2))
	})

	t.Run("delete is soft and keeps record links", func(t *testing.T) {
		lead := seedLead(t, db, nil)
		require.NoError(t, db.Model(lead).Update("ad_campaign_id", created.Data.ID).Error)
		assert.Equal(t, fiber.StatusNoContent, as(marketing, http.MethodDelete, "/api/v1/ad-campaigns/"+id, nil, nil))
		assert.Equal(t, fiber.StatusNotFound, as(marketing, http.MethodGet, "/api/v1/ad-campaigns/"+id, nil, nil))
		var reloaded models.Lead
		require.NoError(t, db.First(&reloaded, lead.ID).Error)
		require.NotNil(t, reloaded.AdCampaignID)
		var audits int64
		db.Model(&models.AuditLogEntry{}).Where("entity_type = 'ad_campaign' AND entity_id = ? AND action = 'deleted'", created.Data.ID).Count(&audits)
		assert.EqualValues(t, 1, audits)
		// The utm is free again.
		assert.Equal(t, fiber.StatusCreated, as(marketing, http.MethodPost, "/api/v1/ad-campaigns", body, nil))
	})
}

func TestAdCampaigns_Spend(t *testing.T) {
	app, db := testutil.App(t)
	marketing := testutil.CreateUser(t, db, models.RoleMarketing)
	fb := seedAdCampaign(t, db, "FB Leads", "fb_leads")
	gg := seedAdCampaign(t, db, "Google Search", "")
	as := func(method, path string, body interface{}, out interface{}) int {
		t.Helper()
		return doJSON(t, app, testutil.AuthRequest(t, method, path, body, marketing.ID, marketing.Role), out).StatusCode
	}
	spendOf := func(id uint) map[string]float64 {
		var rows []models.AdSpend
		require.NoError(t, db.Where("ad_campaign_id = ?", id).Find(&rows).Error)
		out := map[string]float64{}
		for _, r := range rows {
			out[r.Month] = r.Amount
		}
		return out
	}

	t.Run("upsert and delete", func(t *testing.T) {
		var out adCampaignOut
		require.Equal(t, fiber.StatusOK, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-10", "amount": 1000.555}, &out))
		require.Equal(t, fiber.StatusOK, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-11", "amount": 500}, &out))
		require.Equal(t, fiber.StatusOK, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-11", "amount": 700}, &out))
		require.Len(t, out.Data.Spend, 2)
		assert.Equal(t, "2026-11", out.Data.Spend[0].Month, "newest first")
		assert.Equal(t, 700.0, out.Data.Spend[0].Amount)
		assert.Equal(t, 1700.56, out.Data.TotalSpend)

		assert.Equal(t, fiber.StatusUnprocessableEntity, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-13", "amount": 1}, nil))
		assert.Equal(t, fiber.StatusUnprocessableEntity, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-12", "amount": -1}, nil))
		assert.Equal(t, fiber.StatusUnprocessableEntity, as(http.MethodPut, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend", map[string]interface{}{"month": "2026-12"}, nil))

		var list struct {
			Data []models.AdCampaign `json:"data"`
		}
		require.Equal(t, fiber.StatusOK, as(http.MethodGet, "/api/v1/ad-campaigns", nil, &list))
		for _, c := range list.Data {
			if c.ID == fb.ID {
				assert.Equal(t, 1700.56, c.TotalSpend)
			}
		}

		assert.Equal(t, fiber.StatusNoContent, as(http.MethodDelete, "/api/v1/ad-campaigns/"+itoa(fb.ID)+"/spend/2026-10", nil, nil))
		assert.Equal(t, map[string]float64{"2026-11": 700}, spendOf(fb.ID))
	})

	t.Run("import", func(t *testing.T) {
		rows := map[string]interface{}{"rows": []map[string]interface{}{
			{"campaign": "FB_LEADS", "date": "2026-11-01", "amount": 100.10},
			{"campaign": "fb_leads", "date": "2026-11-15", "amount": 200.20},
			{"campaign": " google search ", "date": "2026-12", "amount": "1,000"},
			{"campaign": "Google Search", "date": "2026-12-03T10:00:00+07:00", "amount": 50},
			{"campaign": "nope", "date": "2026-11-01", "amount": 1},
			{"campaign": "fb_leads", "date": "yesterday", "amount": 1},
			{"campaign": "fb_leads", "date": "2026-11-02", "amount": -5},
		}}
		var out struct {
			Data struct {
				MonthsUpdated int `json:"months_updated"`
				RowsUsed      int `json:"rows_used"`
				Skipped       []struct {
					Row    int    `json:"row"`
					Reason string `json:"reason"`
				} `json:"skipped"`
			} `json:"data"`
		}
		for i := 0; i < 2; i++ { // the second run is idempotent: sums replace
			require.Equal(t, fiber.StatusOK, as(http.MethodPost, "/api/v1/ad-campaigns/spend/import", rows, &out))
			assert.Equal(t, 2, out.Data.MonthsUpdated)
			assert.Equal(t, 4, out.Data.RowsUsed)
			require.Len(t, out.Data.Skipped, 3)
			assert.Equal(t, 5, out.Data.Skipped[0].Row)
			assert.Equal(t, "unknown_campaign", out.Data.Skipped[0].Reason)
			assert.Equal(t, "invalid_date", out.Data.Skipped[1].Reason)
			assert.Equal(t, "invalid_amount", out.Data.Skipped[2].Reason)
			assert.Equal(t, map[string]float64{"2026-11": 300.30}, spendOf(fb.ID))
			assert.Equal(t, map[string]float64{"2026-12": 1050}, spendOf(gg.ID))
		}

		assert.Equal(t, fiber.StatusUnprocessableEntity, as(http.MethodPost, "/api/v1/ad-campaigns/spend/import", map[string]interface{}{"rows": []interface{}{}}, nil))
		big := make([]map[string]interface{}, 5001)
		for i := range big {
			big[i] = map[string]interface{}{"campaign": "fb_leads", "date": "2026-11", "amount": 1}
		}
		assert.Equal(t, fiber.StatusUnprocessableEntity, as(http.MethodPost, "/api/v1/ad-campaigns/spend/import", map[string]interface{}{"rows": big}, nil))
	})
}

func TestAdPerformanceReport(t *testing.T) {
	app, db := testutil.App(t)
	admin := testutil.CreateUser(t, db, models.RoleAdmin)
	fb := seedAdCampaign(t, db, "FB", "fb")
	gg := &models.AdCampaign{Name: "Google", Platform: models.AdPlatformGoogle, Status: models.AdCampaignStatusActive}
	require.NoError(t, db.Create(gg).Error)
	idle := seedAdCampaign(t, db, "Idle", "")

	at := func(day string) time.Time {
		d, err := time.ParseInLocation("2006-01-02", day, time.Local)
		require.NoError(t, err)
		return d.Add(12 * time.Hour)
	}
	// Spend: Oct (out of range), Nov + Dec (in range for 2026-11-15..2026-12-10).
	for _, s := range []models.AdSpend{
		{AdCampaignID: fb.ID, Month: "2026-10", Amount: 999},
		{AdCampaignID: fb.ID, Month: "2026-11", Amount: 1000},
		{AdCampaignID: fb.ID, Month: "2026-12", Amount: 500},
	} {
		require.NoError(t, db.Create(&s).Error)
	}

	// A prospect converted into a lead (counted once, qualified via its lead).
	qualifiedLead := &models.Lead{Name: "From prospect", Source: models.LeadSourceWebsite, Status: models.LeadStatusQualified}
	qualifiedLead.AdCampaignID = &fb.ID
	qualifiedLead.CreatedAt = at("2026-11-20")
	require.NoError(t, db.Create(qualifiedLead).Error)
	p1 := &models.Prospect{Name: "P1", Source: "Social Media", Status: models.ProspectStatusConverted, ConvertedLeadID: &qualifiedLead.ID}
	p1.AdCampaignID = &fb.ID
	p1.CreatedAt = at("2026-11-16")
	require.NoError(t, db.Create(p1).Error)
	require.NoError(t, db.Model(qualifiedLead).Update("prospect_id", p1.ID).Error)
	// A plain prospect in range, one out of range.
	for _, day := range []string{"2026-11-30", "2026-10-01"} {
		p := &models.Prospect{Name: "P", Source: "Social Media", Status: models.ProspectStatusNew}
		p.AdCampaignID = &fb.ID
		p.CreatedAt = at(day)
		require.NoError(t, db.Create(p).Error)
	}
	// A direct lead in range, not qualified.
	direct := &models.Lead{Name: "Direct", Source: models.LeadSourceWebsite, Status: models.LeadStatusNew}
	direct.AdCampaignID = &fb.ID
	direct.CreatedAt = at("2026-12-01")
	require.NoError(t, db.Create(direct).Error)
	// Deals: one won in range, one open in range, one won out of range.
	company := seedCompany(t, db)
	contact := seedContact(t, db, company.ID)
	for _, d := range []struct {
		status models.DealStatus
		value  float64
		day    string
	}{{models.DealStatusWon, 6000, "2026-12-05"}, {models.DealStatusOpen, 100, "2026-11-20"}, {models.DealStatusWon, 7777, "2026-09-01"}} {
		deal := &models.Deal{CompanyID: company.ID, ContactID: contact.ID, Title: "D", Value: d.value, Stage: models.DealStageLead, Status: d.status}
		deal.AdCampaignID = &fb.ID
		deal.CreatedAt = at(d.day)
		require.NoError(t, db.Create(deal).Error)
	}
	// Google: a won deal but no spend.
	gDeal := &models.Deal{CompanyID: company.ID, ContactID: contact.ID, Title: "G", Value: 300, Stage: models.DealStageLead, Status: models.DealStatusWon}
	gDeal.AdCampaignID = &gg.ID
	gDeal.CreatedAt = at("2026-11-20")
	require.NoError(t, db.Create(gDeal).Error)

	type row struct {
		AdCampaignID   uint     `json:"ad_campaign_id"`
		Name           string   `json:"name"`
		Spend          float64  `json:"spend"`
		Leads          int64    `json:"leads"`
		QualifiedLeads int64    `json:"qualified_leads"`
		Deals          int64    `json:"deals"`
		WonDeals       int64    `json:"won_deals"`
		WonValue       float64  `json:"won_value"`
		CostPerLead    *float64 `json:"cost_per_lead"`
		CostPerWonDeal *float64 `json:"cost_per_won_deal"`
		ROAS           *float64 `json:"roas"`
	}
	var out struct {
		Data struct {
			Rows   []row `json:"rows"`
			Totals row   `json:"totals"`
		} `json:"data"`
	}
	path := "/api/v1/reports/ad-performance?date_from=2026-11-15&date_to=2026-12-10"
	require.Equal(t, fiber.StatusOK, doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, path, nil, admin.ID, admin.Role), &out).StatusCode)
	require.Len(t, out.Data.Rows, 3, "every campaign, zeros included")
	r := out.Data.Rows[0]
	assert.Equal(t, fb.ID, r.AdCampaignID, "highest spend first")
	assert.Equal(t, 1500.0, r.Spend)
	assert.EqualValues(t, 3, r.Leads, "2 prospects + 1 direct lead; the converted lead isn't counted again")
	assert.EqualValues(t, 1, r.QualifiedLeads)
	assert.EqualValues(t, 2, r.Deals)
	assert.EqualValues(t, 1, r.WonDeals)
	assert.Equal(t, 6000.0, r.WonValue)
	assert.Equal(t, 500.0, *r.CostPerLead)
	assert.Equal(t, 1500.0, *r.CostPerWonDeal)
	assert.Equal(t, 4.0, *r.ROAS)

	assert.Equal(t, gg.ID, out.Data.Rows[1].AdCampaignID, "zero spend: by name")
	assert.Nil(t, out.Data.Rows[1].ROAS)
	assert.Nil(t, out.Data.Rows[1].CostPerLead)
	assert.Equal(t, 300.0, out.Data.Rows[1].WonValue)
	assert.Equal(t, idle.ID, out.Data.Rows[2].AdCampaignID)

	tot := out.Data.Totals
	assert.Equal(t, 1500.0, tot.Spend)
	assert.EqualValues(t, 3, tot.Leads)
	assert.EqualValues(t, 2, tot.WonDeals)
	assert.Equal(t, 6300.0, tot.WonValue)
	assert.Equal(t, 750.0, *tot.CostPerWonDeal)
	assert.Equal(t, 4.2, *tot.ROAS)

	// No window: every month and every record.
	require.Equal(t, fiber.StatusOK, doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/ad-performance?platform=facebook", nil, admin.ID, admin.Role), &out).StatusCode)
	require.Len(t, out.Data.Rows, 2)
	assert.Equal(t, 2499.0, out.Data.Rows[0].Spend)
	assert.EqualValues(t, 4, out.Data.Rows[0].Leads)
	assert.EqualValues(t, 2, out.Data.Rows[0].WonDeals)

	t.Run("bad range is 422", func(t *testing.T) {
		resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/ad-performance?date_from=2026-12-10&date_to=2026-11-01", nil, admin.ID, admin.Role), nil)
		assert.Equal(t, fiber.StatusUnprocessableEntity, resp.StatusCode)
	})

	t.Run("roles", func(t *testing.T) {
		for role, want := range map[models.Role]int{
			models.RoleMarketing: fiber.StatusOK, models.RoleSalesManager: fiber.StatusOK,
			models.RoleSalesRep: fiber.StatusForbidden, models.RoleProduction: fiber.StatusForbidden, models.RoleOperation: fiber.StatusForbidden,
		} {
			u := testutil.CreateUser(t, db, role)
			for _, p := range []string{"/api/v1/reports/ad-performance", "/api/v1/reports/ad-performance/export"} {
				resp := doJSON(t, app, testutil.AuthRequest(t, http.MethodGet, p, nil, u.ID, u.Role), nil)
				assert.Equal(t, want, resp.StatusCode, string(role)+" "+p)
			}
		}
	})

	t.Run("export is CSV with a total line", func(t *testing.T) {
		resp, err := app.Test(testutil.AuthRequest(t, http.MethodGet, strings.Replace(path, "ad-performance?", "ad-performance/export?", 1), nil, admin.ID, admin.Role), -1)
		require.NoError(t, err)
		require.Equal(t, fiber.StatusOK, resp.StatusCode)
		assert.Contains(t, resp.Header.Get("Content-Type"), "text/csv")
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		require.Len(t, lines, 5)
		assert.True(t, strings.HasPrefix(lines[0], "Campaign,Platform"))
		assert.True(t, strings.HasPrefix(lines[1], "FB,facebook,active,1500.00,3,1,2,1,6000.00,500.00,1500.00,4.00"), lines[1])
		assert.True(t, strings.HasPrefix(lines[4], "Total,,,1500.00"), lines[4])
	})
}

// Marketing and Sales Rep reach their own Prospect-source report; it used to
// be registered after the manager-only /reports group, whose middleware
// 403'd them (fixed 2026-12-05).
func TestProspectSourceReport_OpenToMarketing(t *testing.T) {
	app, db := testutil.App(t)
	for _, role := range []models.Role{models.RoleMarketing, models.RoleSalesRep} {
		user := testutil.CreateUser(t, db, role)
		for _, path := range []string{"/api/v1/reports/prospect-source-conversion", "/api/v1/reports/prospect-source-conversion/export"} {
			req := testutil.AuthRequest(t, http.MethodGet, path, nil, user.ID, user.Role)
			assert.Equal(t, http.StatusOK, doJSON(t, app, req, nil).StatusCode, "%s %s", role, path)
		}
	}
	prod := testutil.CreateUser(t, db, models.RoleProduction)
	req := testutil.AuthRequest(t, http.MethodGet, "/api/v1/reports/prospect-source-conversion", nil, prod.ID, prod.Role)
	assert.Equal(t, http.StatusForbidden, doJSON(t, app, req, nil).StatusCode)
}
