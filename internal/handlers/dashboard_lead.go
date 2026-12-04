package handlers

import (
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// dashboard_lead.go — Lead stats for the dashboard's Sales tab, mirroring
// dashboard_prospect.go's Marketing-tab pattern exactly (own filter/handler,
// SourceBreakdown reused from the existing lead-source-conversion report).

type leadStatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

type LeadDashboardSummary struct {
	TotalLeads        int64                  `json:"total_leads"`
	NewLeads          int64                  `json:"new_leads"`
	QualifiedLeads    int64                  `json:"qualified_leads"`
	DisqualifiedLeads int64                  `json:"disqualified_leads"`
	StatusBreakdown   []leadStatusCount      `json:"status_breakdown"`
	SourceBreakdown   []leadSourceConversion `json:"source_breakdown"`
}

// leadSummaryFilter — same date_from/date_to/assigned_to params as
// GET /reports/lead-source-conversion (fetchLeadSourceConversion, reused
// directly below for SourceBreakdown). Returns a fresh query each call so
// each aggregate below applies its own filter without the others bleeding in.
// window is parsed once up front (dateRangeQuery), so a bad date is a 422.
func (h *DashboardHandler) leadSummaryFilter(c *fiber.Ctx, window utils.DateRange) *gorm.DB {
	query := h.DB.Model(&models.Lead{})
	if v := c.Query("assigned_to"); v != "" {
		query = query.Where("assigned_to = ?", v)
	}
	return window.Apply(query, "created_at")
}

// LeadSummary — GET /dashboard/lead-summary?assigned_to=&date_from=&date_to=
// Not RequireRoles-gated at the route — any authenticated role, same
// openness as GET /dashboard/summary and /dashboard/prospect-summary; the
// frontend decides which role sees which dashboard tab.
func (h *DashboardHandler) LeadSummary(c *fiber.Ctx) error {
	window, err := dateRangeQuery(c)
	if err != nil {
		return reportError(c, err, "")
	}
	var total int64
	h.leadSummaryFilter(c, window).Count(&total)

	var statusRows []leadStatusCount
	if err := h.leadSummaryFilter(c, window).
		Select("status, count(*) as count").
		Group("status").
		Scan(&statusRows).Error; err != nil {
		return utils.Internal(c, "Failed to compute lead status breakdown")
	}

	// By meaning, not name — statuses are Admin-configurable (LeadStage).
	newStage := string(utils.DefaultLeadStage(h.DB))
	qualifiedStage := string(utils.QualifiedLeadStage(h.DB))
	disqualifiedStage := string(utils.DisqualifiedLeadStage(h.DB))
	var newCount, qualifiedCount, disqualifiedCount int64
	for _, row := range statusRows {
		switch row.Status {
		case newStage:
			newCount = row.Count
		case qualifiedStage:
			qualifiedCount = row.Count
		case disqualifiedStage:
			disqualifiedCount = row.Count
		}
	}

	sourceBreakdown, err := (&ReportHandler{DB: h.DB}).fetchLeadSourceConversion(c)
	if err != nil {
		return utils.Internal(c, "Failed to compute lead source breakdown")
	}

	return utils.OK(c, LeadDashboardSummary{
		TotalLeads:        total,
		NewLeads:          newCount,
		QualifiedLeads:    qualifiedCount,
		DisqualifiedLeads: disqualifiedCount,
		StatusBreakdown:   statusRows,
		SourceBreakdown:   sourceBreakdown,
	})
}
