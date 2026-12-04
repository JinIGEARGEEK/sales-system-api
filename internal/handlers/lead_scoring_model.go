package handlers

import (
	"reflect"
	"sort"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// LeadScoringModelHandler serves the lead score's configuration as a whole
// (FR-CRM-006/007; formula in internal/scoring): part weights and full
// points, Recency tiers, decay, band style and thresholds (AppSettings),
// plus the active criteria and the known event types. Read by every sales
// pipeline role (the Leads pages and the Lead Scoring guide show the live
// numbers); written by Admins only.
type LeadScoringModelHandler struct {
	DB *gorm.DB
}

func NewLeadScoringModelHandler(db *gorm.DB) *LeadScoringModelHandler {
	return &LeadScoringModelHandler{DB: db}
}

type partNumbers struct {
	Fit      int `json:"fit"`
	Behavior int `json:"behavior"`
	Intent   int `json:"intent"`
	Recency  int `json:"recency,omitempty"`
}

type stageThresholds struct {
	Warm int `json:"warm"`
	Mql  int `json:"mql"`
	Sql  int `json:"sql"`
	Hot  int `json:"hot"`
}

type gradeThresholds struct {
	C int `json:"c"`
	B int `json:"b"`
	A int `json:"a"`
}

// leadScoringModel is the body of GET /leads/scoring-model and PUT
// /admin/lead-scoring-model (minus criteria/event_types on the PUT).
type leadScoringModel struct {
	Weights         partNumbers         `json:"weights"`
	FullPoints      partNumbers         `json:"full_points"`
	RecencyTiers    models.RecencyTiers `json:"recency_tiers"`
	DecayPercent    int                 `json:"decay_percent"`
	DecayPeriodDays int                 `json:"decay_period_days"`
	BandStyle       string              `json:"band_style"`
	Stages          stageThresholds     `json:"stage_thresholds"`
	Grades          gradeThresholds     `json:"grade_thresholds"`
}

type leadScoringModelResponse struct {
	leadScoringModel
	Criteria   []models.LeadScoringCriterion `json:"criteria"`
	EventTypes []leadEventTypeInfo           `json:"event_types"`
}

type leadEventTypeInfo struct {
	Type     models.LeadEventType  `json:"type"`
	Track    models.LeadScoreTrack `json:"track"`
	Negative bool                  `json:"negative"`
}

func modelFromSettings(s models.AppSettings) leadScoringModel {
	return leadScoringModel{
		Weights:         partNumbers{s.LeadScoreFitWeight, s.LeadScoreBehaviorWeight, s.LeadScoreIntentWeight, s.LeadScoreRecencyWeight},
		FullPoints:      partNumbers{Fit: s.LeadScoreFitFullPoints, Behavior: s.LeadScoreBehaviorFullPoints, Intent: s.LeadScoreIntentFullPoints},
		RecencyTiers:    s.LeadScoreRecencyTiers,
		DecayPercent:    s.LeadScoreDecayPercent,
		DecayPeriodDays: s.LeadScoreDecayPeriodDays,
		BandStyle:       s.LeadScoreBandStyle,
		Stages:          stageThresholds{s.LeadScoreWarmThreshold, s.LeadScoringMqlThreshold, s.LeadScoreSqlThreshold, s.LeadScoreHotThreshold},
		Grades:          gradeThresholds{s.LeadScoreGradeCThreshold, s.LeadScoreGradeBThreshold, s.LeadScoreGradeAThreshold},
	}
}

func (h *LeadScoringModelHandler) load() (leadScoringModelResponse, error) {
	criteria := []models.LeadScoringCriterion{}
	if err := h.DB.Where("is_active = ?", true).Order("id ASC").Find(&criteria).Error; err != nil {
		return leadScoringModelResponse{}, err
	}
	events := make([]leadEventTypeInfo, 0, len(models.LeadEventTypes))
	for t, spec := range models.LeadEventTypes {
		events = append(events, leadEventTypeInfo{Type: t, Track: spec.Track, Negative: spec.Negative})
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Type < events[j].Type })
	return leadScoringModelResponse{modelFromSettings(utils.GetAppSettings(h.DB)), criteria, events}, nil
}

// Get godoc
// @Summary Get the lead scoring model (Sales pipeline roles)
// @Description The lead score's configuration: part weights (percent, sum 100), full points per criteria part, Recency tiers, decay, band style and thresholds, the active criteria (each with its category/track) and the known lead event types.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Success 200 {object} leadScoringModelResponse
// @Router /leads/scoring-model [get]
func (h *LeadScoringModelHandler) Get(c *fiber.Ctx) error {
	out, err := h.load()
	if err != nil {
		return utils.Internal(c, "Failed to load lead scoring model")
	}
	return utils.OK(c, out)
}

// validateModel returns field errors for a model body (empty = valid).
func validateModel(m *leadScoringModel) map[string][]string {
	fields := map[string][]string{}
	bad := func(field, code string) { fields[field] = []string{code} }
	w := m.Weights
	for name, v := range map[string]int{"weights.fit": w.Fit, "weights.behavior": w.Behavior, "weights.intent": w.Intent, "weights.recency": w.Recency} {
		if v < 0 || v > 100 {
			bad(name, "out_of_range")
		}
	}
	if len(fields) == 0 && w.Fit+w.Behavior+w.Intent+w.Recency != 100 {
		for _, name := range []string{"weights.fit", "weights.behavior", "weights.intent", "weights.recency"} {
			bad(name, "sum_not_100")
		}
	}
	for name, v := range map[string]int{"full_points.fit": m.FullPoints.Fit, "full_points.behavior": m.FullPoints.Behavior, "full_points.intent": m.FullPoints.Intent} {
		if v < 1 || v > 10000 {
			bad(name, "out_of_range")
		}
	}
	m.FullPoints.Recency = 0
	if len(m.RecencyTiers) == 0 || len(m.RecencyTiers) > 8 {
		bad("recency_tiers", "count")
	} else {
		sort.Slice(m.RecencyTiers, func(i, j int) bool { return m.RecencyTiers[i].WithinDays < m.RecencyTiers[j].WithinDays })
		for i, t := range m.RecencyTiers {
			if t.WithinDays < 1 || t.WithinDays > 3650 || t.Score < 0 || t.Score > 100 ||
				(i > 0 && t.WithinDays == m.RecencyTiers[i-1].WithinDays) {
				bad("recency_tiers", "invalid")
			}
		}
	}
	if m.DecayPercent < 0 || m.DecayPercent > 100 {
		bad("decay_percent", "out_of_range")
	}
	if m.DecayPeriodDays < 1 || m.DecayPeriodDays > 365 {
		bad("decay_period_days", "out_of_range")
	}
	if m.BandStyle != models.BandStyleStages && m.BandStyle != models.BandStyleGrades {
		bad("band_style", "invalid")
	}
	st := m.Stages
	if !ascendingThresholds(st.Warm, st.Mql, st.Sql, st.Hot) {
		bad("stage_thresholds", "not_ascending")
	}
	g := m.Grades
	if !ascendingThresholds(g.C, g.B, g.A) {
		bad("grade_thresholds", "not_ascending")
	}
	return fields
}

// ascendingThresholds reports 0 < t[0] < t[1] < … ≤ 100.
func ascendingThresholds(t ...int) bool {
	prev := 0
	for _, v := range t {
		if v <= prev {
			return false
		}
		prev = v
	}
	return prev <= 100
}

// Update godoc
// @Summary Update the lead scoring model (Admin only)
// @Description Full replace of the model (every field required). weights: 0–100 each, summing to 100; full_points (fit/behavior/intent) 1–10000; recency_tiers: 1–8 of {within_days 1–3650 (distinct), score 0–100}; decay_percent 0–100; decay_period_days 1–365; band_style "stages" or "grades"; stage_thresholds 0 < warm < mql < sql < hot ≤ 100; grade_thresholds 0 < c < b < a ≤ 100. Every open Lead is rescored. Audited as settings/updated.
// @Tags admin/settings
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body leadScoringModel true "Scoring model"
// @Success 200 {object} leadScoringModelResponse
// @Failure 422 {object} map[string]interface{} "Invalid model (error.fields)"
// @Router /admin/lead-scoring-model [put]
func (h *LeadScoringModelHandler) Update(c *fiber.Ctx) error {
	var form leadScoringModel
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := validateModel(&form); len(fields) > 0 {
		return utils.ValidationError(c, "Invalid lead scoring model", fields)
	}

	settings := utils.GetAppSettings(h.DB)
	before := modelFromSettings(settings)
	changed := !reflect.DeepEqual(before, form)

	columns := map[string]interface{}{
		"lead_score_fit_weight": form.Weights.Fit, "lead_score_behavior_weight": form.Weights.Behavior,
		"lead_score_intent_weight": form.Weights.Intent, "lead_score_recency_weight": form.Weights.Recency,
		"lead_score_fit_full_points": form.FullPoints.Fit, "lead_score_behavior_full_points": form.FullPoints.Behavior,
		"lead_score_intent_full_points": form.FullPoints.Intent,
		"lead_score_recency_tiers":      form.RecencyTiers,
		"lead_score_decay_percent":      form.DecayPercent, "lead_score_decay_period_days": form.DecayPeriodDays,
		"lead_score_band_style":     form.BandStyle,
		"lead_score_warm_threshold": form.Stages.Warm, "lead_scoring_mql_threshold": form.Stages.Mql,
		"lead_score_sql_threshold": form.Stages.Sql, "lead_score_hot_threshold": form.Stages.Hot,
		"lead_score_grade_c_threshold": form.Grades.C, "lead_score_grade_b_threshold": form.Grades.B,
		"lead_score_grade_a_threshold": form.Grades.A,
	}
	err := utils.SaveWithAudit(h.DB, func(tx *gorm.DB) error {
		return tx.Model(&models.AppSettings{}).Where("id = ?", settings.ID).Updates(columns).Error
	}, changed, "settings", settings.ID, "updated",
		models.JSONMap{"lead_scoring_model": before}, models.JSONMap{"lead_scoring_model": form}, middleware.CurrentUserID(c))
	if err != nil {
		return utils.Internal(c, "Failed to update lead scoring model")
	}
	if changed {
		rescoreAllLeads(h.DB)
	}

	out, err := h.load()
	if err != nil {
		return utils.Internal(c, "Failed to load lead scoring model")
	}
	return utils.OK(c, out)
}
