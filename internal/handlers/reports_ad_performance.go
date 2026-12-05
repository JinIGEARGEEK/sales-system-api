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
}

// adPerformanceRow — one ad campaign: spend → leads → won deals → revenue.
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

// fetchAdPerformance — shared by AdPerformance and its CSV export.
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
		Spend     float64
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

	// Spend: months overlapping the window.
	fromMonth, toMonth := spendMonthBounds(window)
	spendQ := h.DB.Model(&models.AdSpend{}).Select("ad_campaign_id AS id, COALESCE(SUM(amount), 0) AS spend").
		Where("ad_campaign_id IN ?", ids).Group("ad_campaign_id")
	if fromMonth != "" {
		spendQ = spendQ.Where("month >= ?", fromMonth)
	}
	if toMonth != "" {
		spendQ = spendQ.Where("month <= ?", toMonth)
	}
	var spend []agg
	if err := spendQ.Scan(&spend).Error; err != nil {
		return report, err
	}
	for _, s := range spend {
		byID[s.ID].Spend = s.Spend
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
// @Description Per live ad campaign (platform filter optional), in the date window: spend (monthly spend of every month the window touches; all months without a window), leads (Potential Customers created with the campaign + Leads created with it that did not come from a Potential Customer conversion), qualified_leads (of those, reached the Qualified Lead stage or converted to a Deal; a Potential Customer counts through the Lead it became), deals (Deals with the campaign created in the window), won_deals, won_value (pre-VAT), cost_per_lead, cost_per_won_deal and roas (won_value / spend), null when the divisor is 0. Every campaign is listed, zeros included, by spend desc then name; totals add the rows up. Money is satang-rounded. date_from/date_to are YYYY-MM-DD, inclusive; malformed or reversed → 422.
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
	header := []string{"Campaign", "Platform", "Status", "Spend", "Leads", "Qualified Leads", "Deals", "Won Deals", "Won Value", "Cost per Lead", "Cost per Won Deal", "ROAS"}
	line := func(name, platform, status string, r adPerformanceCounts) []string {
		return []string{
			name, platform, status, strconv.FormatFloat(r.Spend, 'f', 2, 64),
			strconv.FormatInt(r.Leads, 10), strconv.FormatInt(r.QualifiedLeads, 10),
			strconv.FormatInt(r.Deals, 10), strconv.FormatInt(r.WonDeals, 10),
			strconv.FormatFloat(r.WonValue, 'f', 2, 64),
			optionalMoney(r.CostPerLead), optionalMoney(r.CostPerWonDeal), optionalMoney(r.ROAS),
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
