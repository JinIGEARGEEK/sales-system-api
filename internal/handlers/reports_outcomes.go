package handlers

import (
	"math"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// reports_outcomes.go — the Deal Outcome Factors reports (GET
// /reports/outcomes, GET /reports/outcome-competitors). Same gate, filters
// and closed-in-window rule as fetchWinLossReasons. Each closed Deal counts
// once, through its newest review whose result equals the Deal's status; a
// Deal without one is "unreviewed".

// outcomeDealRow is one closed Deal with its matching review (nil when unreviewed).
type outcomeDealRow struct {
	ID         uint
	Status     models.DealStatus
	Value      float64
	LostReason *string
	Review     *models.OutcomeReview `gorm:"-"`
}

// fetchOutcomeDeals loads the closed Deals in the report's window/filters
// with their matching newest review.
func (h *ReportHandler) fetchOutcomeDeals(c *fiber.Ctx) ([]outcomeDealRow, error) {
	window, err := dateRangeQuery(c)
	if err != nil {
		return nil, err
	}
	query := h.DB.Model(&models.Deal{}).Where("deals.status IN ('won', 'lost')")
	if v := c.Query("assigned_to"); v != "" {
		query = query.Where("deals.assigned_to = ?", v)
	}
	windows := newDealWindows(window, "")
	query = anyOf(windows.won, windows.lost).apply(query)
	if v := c.Query("company_tag"); v != "" {
		query = query.Joins("JOIN companies ON companies.id = deals.company_id").
			Where("companies.tags && ARRAY[?]::text[]", v)
	}
	rows := []outcomeDealRow{}
	if err := query.Select("deals.id, deals.status, deals.value, deals.lost_reason").
		Order("deals.id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rows, nil
	}
	ids := make([]uint, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	// Newest review per (deal, result).
	reviews := []models.OutcomeReview{}
	if err := h.DB.Raw(`SELECT DISTINCT ON (entity_id, result) * FROM outcome_reviews
		WHERE entity_type = ? AND entity_id IN ? AND result IN ?
		ORDER BY entity_id, result, created_at DESC, id DESC`,
		models.OutcomeEntityDeal, ids, []string{models.OutcomeResultWon, models.OutcomeResultLost}).
		Scan(&reviews).Error; err != nil {
		return nil, err
	}
	type key struct {
		id     uint
		result string
	}
	byKey := make(map[key]*models.OutcomeReview, len(reviews))
	for i := range reviews {
		reviews[i].Normalize()
		byKey[key{reviews[i].EntityID, reviews[i].Result}] = &reviews[i]
	}
	for i := range rows {
		rows[i].Review = byKey[key{rows[i].ID, string(rows[i].Status)}]
	}
	return rows, nil
}

type outcomeReasonRow struct {
	Reason string  `json:"reason"`
	Count  int64   `json:"count"`
	Value  float64 `json:"value"`
}

type outcomePricing struct {
	WonDueToPricing  int64 `json:"won_due_to_pricing"`
	LostDueToPricing int64 `json:"lost_due_to_pricing"`
}

type outcomeFactorRow struct {
	Factor string           `json:"factor"`
	Won    map[string]int64 `json:"won"`
	Lost   map[string]int64 `json:"lost"`
}

type outcomesReport struct {
	Won          int64              `json:"won"`
	Lost         int64              `json:"lost"`
	WinRate      float64            `json:"win_rate"`
	LostRate     float64            `json:"lost_rate"`
	ReviewedWon  int64              `json:"reviewed_won"`
	ReviewedLost int64              `json:"reviewed_lost"`
	WonValue     float64            `json:"won_value"`
	LostValue    float64            `json:"lost_value"`
	AvgValueWon  float64            `json:"avg_value_won"`
	AvgValueLost float64            `json:"avg_value_lost"`
	WonReasons   []outcomeReasonRow `json:"won_reasons"`
	LostReasons  []outcomeReasonRow `json:"lost_reasons"`
	Pricing      outcomePricing     `json:"pricing"`
	Factors      []outcomeFactorRow `json:"factors"`
}

// round1 rounds to one decimal place.
func round1(v float64) float64 { return math.Round(v*10) / 10 }

// percentOf is part/total as a percentage, one decimal; 0 when total is 0.
func percentOf(part, total int64) float64 {
	if total == 0 {
		return 0
	}
	return round1(float64(part) / float64(total) * 100)
}

// reviewHasAny reports whether a review's primary or other reasons include any of reasons.
func reviewHasAny(r *models.OutcomeReview, reasons []string) bool {
	if models.InOutcomeList(reasons, r.PrimaryReason) {
		return true
	}
	for _, o := range r.OtherReasons {
		if models.InOutcomeList(reasons, o) {
			return true
		}
	}
	return false
}

// sortedReasonRows turns a reason → row map into rows, count DESC, then
// value DESC, then reason.
func sortedReasonRows(m map[string]*outcomeReasonRow) []outcomeReasonRow {
	out := make([]outcomeReasonRow, 0, len(m))
	for _, r := range m {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

func buildOutcomesReport(rows []outcomeDealRow) outcomesReport {
	rep := outcomesReport{}
	wonReasons := map[string]*outcomeReasonRow{}
	lostReasons := map[string]*outcomeReasonRow{}
	factorCounts := map[string]map[string]map[string]int64{} // factor → result → rating → n
	bump := func(m map[string]*outcomeReasonRow, reason string, value float64) {
		row, ok := m[reason]
		if !ok {
			row = &outcomeReasonRow{Reason: reason}
			m[reason] = row
		}
		row.Count++
		row.Value += value
	}
	for _, d := range rows {
		won := d.Status == models.DealStatusWon
		if won {
			rep.Won++
			rep.WonValue += d.Value
		} else {
			rep.Lost++
			rep.LostValue += d.Value
		}
		r := d.Review
		if r == nil {
			switch {
			case won:
				bump(wonReasons, "unreviewed", d.Value)
			case d.LostReason != nil && *d.LostReason != "":
				bump(lostReasons, "legacy_"+*d.LostReason, d.Value)
			default:
				bump(lostReasons, "unreviewed", d.Value)
			}
			continue
		}
		result := models.OutcomeResultLost
		if won {
			rep.ReviewedWon++
			result = models.OutcomeResultWon
			bump(wonReasons, r.PrimaryReason, d.Value)
			if reviewHasAny(r, models.OutcomeWonPricingReasons) {
				rep.Pricing.WonDueToPricing++
			}
		} else {
			rep.ReviewedLost++
			bump(lostReasons, r.PrimaryReason, d.Value)
			if reviewHasAny(r, models.OutcomeLostPricingReasons) {
				rep.Pricing.LostDueToPricing++
			}
		}
		for factor, rating := range r.Factors {
			if factorCounts[factor] == nil {
				factorCounts[factor] = map[string]map[string]int64{}
			}
			if factorCounts[factor][result] == nil {
				factorCounts[factor][result] = map[string]int64{}
			}
			factorCounts[factor][result][rating]++
		}
	}
	closed := rep.Won + rep.Lost
	rep.WinRate = percentOf(rep.Won, closed)
	rep.LostRate = percentOf(rep.Lost, closed)
	if rep.Won > 0 {
		rep.AvgValueWon = rep.WonValue / float64(rep.Won)
	}
	if rep.Lost > 0 {
		rep.AvgValueLost = rep.LostValue / float64(rep.Lost)
	}
	rep.WonReasons = sortedReasonRows(wonReasons)
	rep.LostReasons = sortedReasonRows(lostReasons)
	rep.Factors = make([]outcomeFactorRow, 0, len(models.OutcomeFactorKeys))
	for _, f := range models.OutcomeFactorKeys {
		row := outcomeFactorRow{Factor: f, Won: map[string]int64{}, Lost: map[string]int64{}}
		for rating, n := range factorCounts[f][models.OutcomeResultWon] {
			row.Won[rating] = n
		}
		for rating, n := range factorCounts[f][models.OutcomeResultLost] {
			row.Lost[rating] = n
		}
		rep.Factors = append(rep.Factors, row)
	}
	return rep
}

// Outcomes godoc
// @Summary Deal outcome factors report (Admin/Sales Manager only)
// @Description Closed Deals in the window (won by won_at, lost by entering the Lost lane), each counted once through its newest review whose result equals its status. Win/lost rates (percent, 1 decimal), reviewed counts, values and averages; won_reasons/lost_reasons by primary reason (count DESC) with an "unreviewed" row for won Deals without a review, and "legacy_<lost_reason>" (or "unreviewed") for lost ones; pricing = reviewed Deals whose primary or other reasons include a pricing reason; factors = every factor key with its rating counts per result (ratings with count > 0 only).
// @Tags reports
// @Security BearerAuth
// @Produce json
// @Param assigned_to query string false "Filter by assigned Sales Rep user ID"
// @Param date_from query string false "ISO date lower bound (YYYY-MM-DD), filters on when the Deal closed"
// @Param date_to query string false "ISO date upper bound (YYYY-MM-DD, inclusive), filters on when the Deal closed"
// @Param company_tag query string false "Filter by Company tag"
// @Success 200 {object} handlers.outcomesReport
// @Failure 422 {object} map[string]interface{} "Malformed date_from/date_to, or date_to before date_from"
// @Failure 500 {object} map[string]interface{} "Failed to compute outcomes"
// @Router /reports/outcomes [get]
func (h *ReportHandler) Outcomes(c *fiber.Ctx) error {
	rows, err := h.fetchOutcomeDeals(c)
	if err != nil {
		return reportError(c, err, "Failed to compute outcomes")
	}
	return utils.OK(c, buildOutcomesReport(rows))
}

type outcomeCompetitorReason struct {
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}

type outcomeCompetitorRow struct {
	Competitor     string                    `json:"competitor"`
	Wins           int64                     `json:"wins"`
	Losses         int64                     `json:"losses"`
	LostValue      float64                   `json:"lost_value"`
	TopLossReasons []outcomeCompetitorReason `json:"top_loss_reasons"`
}

// buildOutcomeCompetitors groups reviewed Deals by competitor_name
// (trimmed, case-insensitive; shown in the newest review's spelling).
func buildOutcomeCompetitors(rows []outcomeDealRow) []outcomeCompetitorRow {
	type group struct {
		row         outcomeCompetitorRow
		newest      *models.OutcomeReview
		lossReasons map[string]int64
	}
	groups := map[string]*group{}
	for _, d := range rows {
		r := d.Review
		if r == nil {
			continue
		}
		name := strings.TrimSpace(r.CompetitorName)
		if name == "" {
			continue
		}
		k := strings.ToLower(name)
		g, ok := groups[k]
		if !ok {
			g = &group{lossReasons: map[string]int64{}}
			groups[k] = g
		}
		if g.newest == nil || r.CreatedAt.After(g.newest.CreatedAt) ||
			(r.CreatedAt.Equal(g.newest.CreatedAt) && r.ID > g.newest.ID) {
			g.newest = r
			g.row.Competitor = name
		}
		if d.Status == models.DealStatusWon {
			g.row.Wins++
			continue
		}
		g.row.Losses++
		g.row.LostValue += d.Value
		g.lossReasons[r.PrimaryReason]++
	}
	out := make([]outcomeCompetitorRow, 0, len(groups))
	for _, g := range groups {
		reasons := make([]outcomeCompetitorReason, 0, len(g.lossReasons))
		for reason, n := range g.lossReasons {
			reasons = append(reasons, outcomeCompetitorReason{Reason: reason, Count: n})
		}
		sort.Slice(reasons, func(i, j int) bool {
			if reasons[i].Count != reasons[j].Count {
				return reasons[i].Count > reasons[j].Count
			}
			return reasons[i].Reason < reasons[j].Reason
		})
		if len(reasons) > 3 {
			reasons = reasons[:3]
		}
		g.row.TopLossReasons = reasons
		out = append(out, g.row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Losses != out[j].Losses {
			return out[i].Losses > out[j].Losses
		}
		if out[i].Wins != out[j].Wins {
			return out[i].Wins > out[j].Wins
		}
		return strings.ToLower(out[i].Competitor) < strings.ToLower(out[j].Competitor)
	})
	return out
}

// OutcomeCompetitors godoc
// @Summary Competitor win/loss report (Admin/Sales Manager only)
// @Description Reviewed closed Deals (newest review matching the Deal's status, same window/filters as /reports/outcomes) grouped by competitor_name — trimmed, case-insensitive, shown in the newest spelling; blank names excluded. wins/losses = won/lost Deals naming it, lost_value = their lost value, top_loss_reasons = top 3 primary reasons of those losses (count DESC). Sorted by losses DESC, wins DESC, name.
// @Tags reports
// @Security BearerAuth
// @Produce json
// @Param assigned_to query string false "Filter by assigned Sales Rep user ID"
// @Param date_from query string false "ISO date lower bound (YYYY-MM-DD), filters on when the Deal closed"
// @Param date_to query string false "ISO date upper bound (YYYY-MM-DD, inclusive), filters on when the Deal closed"
// @Param company_tag query string false "Filter by Company tag"
// @Success 200 {array} handlers.outcomeCompetitorRow
// @Failure 422 {object} map[string]interface{} "Malformed date_from/date_to, or date_to before date_from"
// @Failure 500 {object} map[string]interface{} "Failed to compute competitor outcomes"
// @Router /reports/outcome-competitors [get]
func (h *ReportHandler) OutcomeCompetitors(c *fiber.Ctx) error {
	rows, err := h.fetchOutcomeDeals(c)
	if err != nil {
		return reportError(c, err, "Failed to compute competitor outcomes")
	}
	return utils.OK(c, buildOutcomeCompetitors(rows))
}
