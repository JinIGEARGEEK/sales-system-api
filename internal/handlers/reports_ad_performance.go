package handlers

import (
	"encoding/csv"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// adPerformanceCounts is the part of a row the queries fill.
type adPerformanceCounts struct {
	Spend          float64 `json:"spend"`
	Leads          int64   `json:"leads"`
	QualifiedLeads int64   `json:"qualified_leads"`
	Deals          int64   `json:"deals"`
	WonDeals       int64   `json:"won_deals"`
	WonValue       float64 `json:"won_value"`
	// Derived: null when the divisor is 0.
	CostPerLead    *float64 `json:"cost_per_lead"`
	CostPerWonDeal *float64 `json:"cost_per_won_deal"`
	ROAS           *float64 `json:"roas"`

	// Delivery as the platforms report it; 0 when never recorded. Reach is
	// the sum of each month's reach.
	Impressions int64 `json:"impressions"`
	Reach       int64 `json:"reach"`
	Clicks      int64 `json:"clicks"`
	// CTR is clicks per 100 impressions; CPC spend per click and CPM spend
	// per 1,000 impressions, both over the months that recorded them;
	// Frequency impressions per person reached. Null when the divisor is 0.
	CTR       *float64 `json:"ctr"`
	CPC       *float64 `json:"cpc"`
	CPM       *float64 `json:"cpm"`
	Frequency *float64 `json:"frequency"`

	// The parts of Spend/Impressions whose month has the other number too, so
	// a month without delivery numbers doesn't distort the ratios.
	spendWithClicks      float64
	spendWithImpressions float64
	impressionsWithReach int64
	reachWithImpr        int64
	clicksWithImpr       int64
	imprWithClicks       int64
}

// adPerformanceRow: one ad campaign: spend → leads → won deals → revenue.
type adPerformanceRow struct {
	AdCampaignID uint                    `json:"ad_campaign_id"`
	Name         string                  `json:"name"`
	Platform     models.AdPlatform       `json:"platform"`
	Status       models.AdCampaignStatus `json:"status"`
	adPerformanceCounts
}

type adPerformanceReport struct {
	Rows   []adPerformanceRow  `json:"rows"`
	Totals adPerformanceCounts `json:"totals"`
}

// ratio is a/b satang-rounded, nil when b is 0.
func ratio(a, b float64) *float64 {
	if b == 0 {
		return nil
	}
	v := utils.RoundSatang(a / b)
	return &v
}

// derive rounds the money and fills the cost/ROAS figures.
func (r *adPerformanceCounts) derive() {
	r.Spend, r.WonValue = utils.RoundSatang(r.Spend), utils.RoundSatang(r.WonValue)
	r.CostPerLead = ratio(r.Spend, float64(r.Leads))
	r.CostPerWonDeal = ratio(r.Spend, float64(r.WonDeals))
	r.ROAS = ratio(r.WonValue, r.Spend)
	r.CTR = ratio(100*float64(r.clicksWithImpr), float64(r.imprWithClicks))
	r.CPC = ratio(r.spendWithClicks, float64(r.Clicks))
	r.CPM = ratio(1000*r.spendWithImpressions, float64(r.Impressions))
	r.Frequency = ratio(float64(r.impressionsWithReach), float64(r.reachWithImpr))
}

// addDelivery adds o's delivery numbers to r.
func (r *adPerformanceCounts) addDelivery(o adPerformanceCounts) {
	r.Impressions += o.Impressions
	r.Reach += o.Reach
	r.Clicks += o.Clicks
	r.spendWithClicks += o.spendWithClicks
	r.spendWithImpressions += o.spendWithImpressions
	r.impressionsWithReach += o.impressionsWithReach
	r.reachWithImpr += o.reachWithImpr
	r.clicksWithImpr += o.clicksWithImpr
	r.imprWithClicks += o.imprWithClicks
}

// monthDelivery is one month's delivery numbers, paired up for the ratios.
func monthDelivery(s models.AdSpend) adPerformanceCounts {
	var r adPerformanceCounts
	if s.Impressions != nil {
		r.Impressions = *s.Impressions
		r.spendWithImpressions = s.Amount
	}
	if s.Reach != nil {
		r.Reach = *s.Reach
		if s.Impressions != nil {
			r.impressionsWithReach, r.reachWithImpr = r.Impressions, r.Reach
		}
	}
	if s.Clicks != nil {
		r.Clicks = *s.Clicks
		r.spendWithClicks = s.Amount
		if s.Impressions != nil {
			r.clicksWithImpr, r.imprWithClicks = r.Clicks, r.Impressions
		}
	}
	return r
}

// spendMonthBounds turns the report window into the inclusive 'YYYY-MM'
// bounds of the months it touches ("" = unbounded): a month's spend counts
// when any of its days is in range.
func spendMonthBounds(window utils.DateRange) (from, to string) {
	if window.From != nil {
		from = window.From.Format("2006-01")
	}
	if window.ToExclusive != nil {
		to = window.ToExclusive.Add(-time.Nanosecond).Format("2006-01")
	}
	return from, to
}

// fetchAdPerformance: shared by AdPerformance and its CSV export.
//
// leads = Prospects created in the window with the campaign, plus Leads
// created in the window with it that didn't come from a Prospect conversion
// (prospect_id IS NULL), so a converted Prospect isn't counted twice.
// qualified_leads = those direct Leads, and the Leads those Prospects
// converted into, that reached Qualified (leadQualifiedSQL, the
// source-performance rule). deals/won_deals/won_value = Deals with the
// campaign created in the window.
func (h *ReportHandler) fetchAdPerformance(c *fiber.Ctx, window utils.DateRange) (adPerformanceReport, error) {
	report := adPerformanceReport{Rows: []adPerformanceRow{}}

	campaignsQ := h.DB.Model(&models.AdCampaign{})
	if v := c.Query("platform"); v != "" {
		campaignsQ = campaignsQ.Where("platform = ?", v)
	}
	var campaigns []models.AdCampaign
	if err := campaignsQ.Find(&campaigns).Error; err != nil {
		return report, err
	}
	if len(campaigns) == 0 {
		report.Totals.derive()
		return report, nil
	}
	ids := make([]uint, len(campaigns))
	for i, cmp := range campaigns {
		ids[i] = cmp.ID
	}

	type agg struct {
		ID        uint
		Count     int64
		Qualified int64
		Won       int64
		WonValue  float64
	}
	byID := map[uint]*adPerformanceRow{}
	for _, cmp := range campaigns {
		row := adPerformanceRow{AdCampaignID: cmp.ID, Name: cmp.Name, Platform: cmp.Platform, Status: cmp.Status}
		report.Rows = append(report.Rows, row)
	}
	for i := range report.Rows {
		byID[report.Rows[i].AdCampaignID] = &report.Rows[i]
	}

	// Spend and delivery: months overlapping the window.
	fromMonth, toMonth := spendMonthBounds(window)
	spendQ := h.DB.Model(&models.AdSpend{}).Where("ad_campaign_id IN ?", ids)
	if fromMonth != "" {
		spendQ = spendQ.Where("month >= ?", fromMonth)
	}
	if toMonth != "" {
		spendQ = spendQ.Where("month <= ?", toMonth)
	}
	var spend []models.AdSpend
	if err := spendQ.Find(&spend).Error; err != nil {
		return report, err
	}
	for _, s := range spend {
		r := byID[s.AdCampaignID]
		r.Spend += s.Amount
		r.addDelivery(monthDelivery(s))
	}

	qualified, qualifiedArgs := leadQualifiedSQL(h.DB, "leads")

	// Prospects, qualified through the Lead they converted into.
	prospectQ := h.DB.Table("prospects").
		Select("prospects.ad_campaign_id AS id, COUNT(*) AS count, COUNT(*) FILTER (WHERE "+qualified+") AS qualified", qualifiedArgs...).
		Joins("LEFT JOIN leads ON leads.id = prospects.converted_lead_id AND leads.deleted_at IS NULL").
		Where("prospects.deleted_at IS NULL AND prospects.ad_campaign_id IN ?", ids).
		Group("prospects.ad_campaign_id")
	prospectQ = window.Apply(prospectQ, "prospects.created_at")
	var prospects []agg
	if err := prospectQ.Scan(&prospects).Error; err != nil {
		return report, err
	}
	for _, p := range prospects {
		byID[p.ID].Leads += p.Count
		byID[p.ID].QualifiedLeads += p.Qualified
	}

	// Leads entered directly (not converted from a Prospect).
	leadQ := h.DB.Table("leads").
		Select("leads.ad_campaign_id AS id, COUNT(*) AS count, COUNT(*) FILTER (WHERE "+qualified+") AS qualified", qualifiedArgs...).
		Where("leads.deleted_at IS NULL AND leads.prospect_id IS NULL AND leads.ad_campaign_id IN ?", ids).
		Group("leads.ad_campaign_id")
	leadQ = window.Apply(leadQ, "leads.created_at")
	var leads []agg
	if err := leadQ.Scan(&leads).Error; err != nil {
		return report, err
	}
	for _, l := range leads {
		byID[l.ID].Leads += l.Count
		byID[l.ID].QualifiedLeads += l.Qualified
	}

	dealQ := h.DB.Table("deals").
		Select("deals.ad_campaign_id AS id, COUNT(*) AS count, COUNT(*) FILTER (WHERE deals.status = ?) AS won, COALESCE(SUM(deals.value) FILTER (WHERE deals.status = ?), 0) AS won_value",
			models.DealStatusWon, models.DealStatusWon).
		Where("deals.deleted_at IS NULL AND deals.ad_campaign_id IN ?", ids).
		Group("deals.ad_campaign_id")
	dealQ = window.Apply(dealQ, "deals.created_at")
	var deals []agg
	if err := dealQ.Scan(&deals).Error; err != nil {
		return report, err
	}
	for _, d := range deals {
		byID[d.ID].Deals += d.Count
		byID[d.ID].WonDeals += d.Won
		byID[d.ID].WonValue += d.WonValue
	}

	t := &report.Totals
	for i := range report.Rows {
		r := &report.Rows[i]
		r.derive()
		t.Spend += r.Spend
		t.Leads += r.Leads
		t.QualifiedLeads += r.QualifiedLeads
		t.Deals += r.Deals
		t.WonDeals += r.WonDeals
		t.WonValue += r.WonValue
		t.addDelivery(r.adPerformanceCounts)
	}
	t.derive()
	sort.SliceStable(report.Rows, func(i, j int) bool {
		a, b := report.Rows[i], report.Rows[j]
		if a.Spend != b.Spend {
			return a.Spend > b.Spend
		}
		if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
			return la < lb
		}
		return a.AdCampaignID < b.AdCampaignID
	})
	return report, nil
}

// AdPerformance godoc
// @Summary Ad performance report (Admin/Sales Manager/Marketing)
// @Description Per live ad campaign (platform filter optional), in the date window: spend (monthly spend of every month the window touches; all months without a window), leads (Potential Customers created with the campaign + Leads created with it that did not come from a Potential Customer conversion), qualified_leads (of those, reached the Qualified Lead stage or converted to a Deal; a Potential Customer counts through the Lead it became), deals (Deals with the campaign created in the window), won_deals, won_value (pre-VAT), cost_per_lead, cost_per_won_deal and roas (won_value / spend), null when the divisor is 0. Delivery as the platforms report it: impressions, reach (each month's reach added up) and clicks, with ctr (clicks per 100 impressions), cpc, cpm and frequency (impressions per person reached); each ratio uses only the months that recorded both numbers, null when there are none. Every campaign is listed, zeros included, by spend desc then name; totals add the rows up. Money is satang-rounded. date_from/date_to are YYYY-MM-DD, inclusive; malformed or reversed → 422.
// @Tags reports
// @Security BearerAuth
// @Produce json
// @Param date_from query string false "Inclusive lower bound (YYYY-MM-DD)"
// @Param date_to query string false "Inclusive upper bound (YYYY-MM-DD)"
// @Param platform query string false "facebook, google, tiktok, line, linkedin or other"
// @Success 200 {object} handlers.adPerformanceReport
// @Failure 422 {object} map[string]interface{} "Malformed or reversed date range"
// @Router /reports/ad-performance [get]
func (h *ReportHandler) AdPerformance(c *fiber.Ctx) error {
	window, err := dateRangeQuery(c)
	if err != nil {
		return reportError(c, err, "")
	}
	report, err := h.fetchAdPerformance(c, window)
	if err != nil {
		return utils.Internal(c, "Failed to compute ad performance")
	}
	return utils.OK(c, report)
}

// optionalMoney formats a nullable figure for CSV ("" for null).
func optionalMoney(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', 2, 64)
}

// AdPerformanceExport godoc
// @Summary Export the ad performance report as CSV (Admin/Sales Manager/Marketing)
// @Description CSV download of GET /reports/ad-performance (same params), one line per campaign plus a Total line. Null cost/ROAS figures are blank.
// @Tags reports
// @Security BearerAuth
// @Produce text/csv
// @Param date_from query string false "Inclusive lower bound (YYYY-MM-DD)"
// @Param date_to query string false "Inclusive upper bound (YYYY-MM-DD)"
// @Param platform query string false "Platform filter"
// @Success 200 {file} file "CSV export"
// @Failure 422 {object} map[string]interface{} "Malformed or reversed date range"
// @Router /reports/ad-performance/export [get]
func (h *ReportHandler) AdPerformanceExport(c *fiber.Ctx) error {
	window, err := dateRangeQuery(c)
	if err != nil {
		return reportError(c, err, "")
	}
	report, err := h.fetchAdPerformance(c, window)
	if err != nil {
		return utils.Internal(c, "Failed to export ad performance")
	}
	header := []string{"Campaign", "Platform", "Status", "Spend", "Leads", "Qualified Leads", "Deals", "Won Deals", "Won Value", "Cost per Lead", "Cost per Won Deal", "ROAS",
		"Impressions", "Reach", "Clicks", "CTR (%)", "CPC", "CPM", "Frequency"}
	line := func(name, platform, status string, r adPerformanceCounts) []string {
		return []string{
			name, platform, status, strconv.FormatFloat(r.Spend, 'f', 2, 64),
			strconv.FormatInt(r.Leads, 10), strconv.FormatInt(r.QualifiedLeads, 10),
			strconv.FormatInt(r.Deals, 10), strconv.FormatInt(r.WonDeals, 10),
			strconv.FormatFloat(r.WonValue, 'f', 2, 64),
			optionalMoney(r.CostPerLead), optionalMoney(r.CostPerWonDeal), optionalMoney(r.ROAS),
			strconv.FormatInt(r.Impressions, 10), strconv.FormatInt(r.Reach, 10), strconv.FormatInt(r.Clicks, 10),
			optionalMoney(r.CTR), optionalMoney(r.CPC), optionalMoney(r.CPM), optionalMoney(r.Frequency),
		}
	}
	return streamCSV(c, "ad-performance.csv", header, func(w *csv.Writer) error {
		for _, r := range report.Rows {
			if err := writeCSVRow(w, line(r.Name, string(r.Platform), string(r.Status), r.adPerformanceCounts)); err != nil {
				return err
			}
		}
		return writeCSVRow(w, line("Total", "", "", report.Totals))
	})
}

// adPerformanceMonth is one bar of the ads chart.
type adPerformanceMonth struct {
	Month    string  `json:"month"`
	Spend    float64 `json:"spend"`
	Leads    int64   `json:"leads"`
	WonDeals int64   `json:"won_deals"`
	WonValue float64 `json:"won_value"`
}

// AdPerformanceMonthly godoc
// @Summary Ad spend and results per month (Admin/Sales Manager/Marketing)
// @Description The totals of GET /reports/ad-performance for each of the last months calendar months (1 to 12, default 6), oldest first, the current month included: [{month: 'YYYY-MM', spend, leads, won_deals, won_value}]. platform narrows it.
// @Tags reports
// @Security BearerAuth
// @Produce json
// @Param months query int false "1 to 12 (default 6)"
// @Param platform query string false "Platform filter"
// @Success 200 {array} handlers.adPerformanceMonth
// @Router /reports/ad-performance/monthly [get]
func (h *ReportHandler) AdPerformanceMonthly(c *fiber.Ctx) error {
	months := c.QueryInt("months", 6)
	if months < 1 || months > 12 {
		months = 6
	}
	now := time.Now().In(time.Local)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).AddDate(0, 1-months, 0)
	out := make([]adPerformanceMonth, months)
	for i := range out {
		from, to := first.AddDate(0, i, 0), first.AddDate(0, i+1, 0)
		report, err := h.fetchAdPerformance(c, utils.DateRange{From: &from, ToExclusive: &to})
		if err != nil {
			return utils.Internal(c, "Failed to compute ad performance")
		}
		t := report.Totals
		out[i] = adPerformanceMonth{Month: from.Format("2006-01"), Spend: t.Spend, Leads: t.Leads, WonDeals: t.WonDeals, WonValue: t.WonValue}
	}
	return utils.OK(c, out)
}
