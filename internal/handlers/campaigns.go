package handlers

import (
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

type CampaignHandler struct {
	DB *gorm.DB
}

func NewCampaignHandler(db *gorm.DB) *CampaignHandler {
	return &CampaignHandler{DB: db}
}

// List — GET /campaigns. Newest first.
func (h *CampaignHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.Campaign{})
	var ok bool
	if query, ok = applyUpdatedSince(c, query, "campaigns"); !ok {
		return nil
	}

	var total int64
	query.Count(&total)

	var campaigns []models.Campaign
	if err := query.Order("created_at DESC").Limit(perPage).Offset(offset).Find(&campaigns).Error; err != nil {
		return utils.Internal(c, "Failed to list campaigns")
	}
	return utils.List(c, campaigns, page, perPage, total)
}

type campaignForm struct {
	Name string              `json:"name"`
	Type models.CampaignType `json:"type"`
}

// Create — POST /campaigns.
func (h *CampaignHandler) Create(c *fiber.Ctx) error {
	var form campaignForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" {
		return utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
	}
	if !models.IsValidCampaignType(form.Type) {
		return utils.ValidationError(c, "type is invalid", map[string][]string{"type": {"invalid"}})
	}

	actorID := middleware.CurrentUserID(c)
	campaign := models.Campaign{Name: form.Name, Type: form.Type, CreatedBy: &actorID}
	if err := h.DB.Create(&campaign).Error; err != nil {
		return utils.Internal(c, "Failed to create campaign")
	}
	webhooks.Emit(h.DB, models.EventCampaignCreated, campaign)
	return utils.Created(c, campaign)
}

// campaignTargetForm is one (related_type, related_id) pair this campaign's
// Tasks should be created against — Company, Lead, or Contact (see
// models.ValidCampaignTargetTypes; Deal/Prospect aren't valid targets).
type campaignTargetForm struct {
	RelatedType models.ActivityRelatedType `json:"related_type"`
	RelatedID   uint                       `json:"related_id"`
}

type campaignBulkCreateTasksForm struct {
	Targets     []campaignTargetForm `json:"targets"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	DueDate     time.Time            `json:"due_date"`
	Priority    models.TaskPriority  `json:"priority"`
	AssignedTo  *uint                `json:"assigned_to"`
}

// dedupeCampaignTargets drops duplicate (related_type, related_id) pairs,
// preserving first-seen order — same rationale as utils.DedupeUints, but
// keyed on the composite pair since a Lead and a Company can legitimately
// share a numeric id.
func dedupeCampaignTargets(targets []campaignTargetForm) []campaignTargetForm {
	seen := make(map[campaignTargetForm]bool, len(targets))
	out := make([]campaignTargetForm, 0, len(targets))
	for _, t := range targets {
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// withoutOptedOut drops Lead/Contact targets whose marketing_consent is
// false (an explicit opt-out). Companies carry no consent of their own.
func (h *CampaignHandler) withoutOptedOut(targets []campaignTargetForm) ([]campaignTargetForm, error) {
	ids := map[models.ActivityRelatedType][]uint{}
	for _, t := range targets {
		if t.RelatedType == models.RelatedTypeLead || t.RelatedType == models.RelatedTypeContact {
			ids[t.RelatedType] = append(ids[t.RelatedType], t.RelatedID)
		}
	}
	optedOut := map[campaignTargetForm]bool{}
	for relatedType, table := range map[models.ActivityRelatedType]string{models.RelatedTypeLead: "leads", models.RelatedTypeContact: "contacts"} {
		if len(ids[relatedType]) == 0 {
			continue
		}
		var found []uint
		if err := h.DB.Table(table).Where("id IN ? AND marketing_consent = false", ids[relatedType]).Pluck("id", &found).Error; err != nil {
			return nil, err
		}
		for _, id := range found {
			optedOut[campaignTargetForm{RelatedType: relatedType, RelatedID: id}] = true
		}
	}
	out := make([]campaignTargetForm, 0, len(targets))
	for _, t := range targets {
		if !optedOut[t] {
			out = append(out, t)
		}
	}
	return out, nil
}

// BulkCreateTasks — POST /campaigns/:id/tasks. Creates one Task per target,
// tagged with this campaign, in a single batch insert. Works identically
// whether :id is a campaign just created for this call or an existing one
// with tasks already on it — that's how "add to existing campaign" works,
// no separate endpoint needed. Writes one summary audit-log entry for the
// whole batch rather than one per task, since these tasks don't exist yet
// for a per-row before/after diff.
func (h *CampaignHandler) BulkCreateTasks(c *fiber.Ctx) error {
	var campaign models.Campaign
	if err := utils.FindByID(c, h.DB, &campaign, "Campaign not found"); err != nil {
		return nil
	}

	var form campaignBulkCreateTasksForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if len(form.Targets) == 0 {
		return utils.ValidationError(c, "targets is required", map[string][]string{"targets": {"required"}})
	}
	// Dedup so a caller-supplied duplicate (type, id) pair can't create two
	// identical tasks for the same target.
	form.Targets = dedupeCampaignTargets(form.Targets)
	for _, target := range form.Targets {
		if !models.IsValidCampaignTargetType(target.RelatedType) {
			return utils.ValidationError(c, "targets contains an invalid related_type", map[string][]string{"targets": {"invalid"}})
		}
	}
	if form.Title == "" {
		return utils.ValidationError(c, "title is required", map[string][]string{"title": {"required"}})
	}
	// PDPA: Leads/Contacts who opted out of marketing never get campaign
	// outreach, whichever client sent them. The CRM already leaves them out
	// and says so; this keeps the rule for API clients and stale screens.
	targets, err := h.withoutOptedOut(form.Targets)
	if err != nil {
		return utils.Internal(c, "Failed to check marketing consent")
	}
	if len(targets) == 0 {
		return utils.ValidationError(c, "every target opted out of marketing", map[string][]string{"targets": {"opted_out"}})
	}
	form.Targets = targets
	// The Admin-set run size limit (AppSettings.CampaignMaxTargets).
	if limit := utils.GetAppSettings(h.DB).CampaignMaxTargets; limit > 0 && len(form.Targets) > limit {
		return utils.ValidationError(c, fmt.Sprintf("a campaign run takes at most %d targets", limit), map[string][]string{"targets": {"too_many"}})
	}
	if !models.IsValidTaskPriority(form.Priority) {
		return utils.ValidationError(c, "priority is invalid", map[string][]string{"priority": {"invalid"}})
	}
	// Anyone running a campaign may give its tasks to any active sales user
	// (2026-12-05); the assignee is in the run's audit row below.
	if err := validateAssignee(h.DB, form.AssignedTo); err != nil {
		return respondAssigneeErr(c, err)
	}

	priority := form.Priority
	if priority == "" {
		priority = models.TaskPriorityMedium
	}
	desc, ok := cleanDescription(c, form.Description, "")
	if !ok {
		return nil
	}
	form.Description = desc

	actorID := middleware.CurrentUserID(c)
	tasks := make([]models.Task, 0, len(form.Targets))
	for _, target := range form.Targets {
		tasks = append(tasks, models.Task{
			RelatedType: target.RelatedType,
			RelatedID:   target.RelatedID,
			Title:       form.Title,
			Description: form.Description,
			DueDate:     form.DueDate,
			Status:      models.TaskStatusPending,
			Priority:    priority,
			AssignedTo:  form.AssignedTo,
			CampaignID:  &campaign.ID,
		})
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		// Single batch insert (GORM batches a slice Create into one/few
		// statements) instead of one round trip per target — matters once a
		// campaign targets hundreds of records.
		if err := tx.Create(&tasks).Error; err != nil {
			return err
		}
		after := models.JSONMap{"campaign_id": campaign.ID, "task_count": len(tasks), "assigned_to": form.AssignedTo}
		return utils.WriteAuditLog(tx, "campaign", campaign.ID, "bulk_created_campaign_tasks", nil, after, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to bulk create campaign tasks")
	}
	return utils.NoContent(c)
}

// Progress — GET /campaigns/:id/progress. total/done/pending count this
// campaign's Tasks; converted counts distinct targets among those tasks'
// related_ids that have since won a Deal (created at or after the campaign
// started). A task's target maps to the deal-bearing Company differently per
// related_type — Company tasks match deals.company_id directly, Lead/Contact
// tasks match through their own company_id — so each branch gets its own
// EXISTS clause (same shape as applyCompanyFilters' has_won_deal, adapted
// per target type), unioned into one count. Trashed Deals, and trashed
// Leads/Contacts a Task still points at, don't count (raw EXISTS subqueries
// get no soft-delete scoping, so each checks deleted_at itself).
func (h *CampaignHandler) Progress(c *fiber.Ctx) error {
	var campaign models.Campaign
	if err := utils.FindByID(c, h.DB, &campaign, "Campaign not found"); err != nil {
		return nil
	}

	var total, done int64
	tasksQuery := h.DB.Model(&models.Task{}).Where("campaign_id = ?", campaign.ID)
	tasksQuery.Count(&total)
	tasksQuery.Session(&gorm.Session{}).Where("status = ?", models.TaskStatusDone).Count(&done)
	// TaskStatus only ever has two values (pending/done), so pending is
	// always total-done — no need for a third Count() round trip.
	pending := total - done

	var converted int64
	convertedQuery := h.DB.Model(&models.Task{}).
		Where("campaign_id = ?", campaign.ID).
		Where(`(
			(tasks.related_type = ? AND EXISTS (SELECT 1 FROM deals WHERE deals.company_id = tasks.related_id AND deals.status = ? AND deals.created_at >= ? AND deals.deleted_at IS NULL))
			OR (tasks.related_type = ? AND EXISTS (SELECT 1 FROM leads JOIN deals ON deals.company_id = leads.company_id AND deals.deleted_at IS NULL WHERE leads.id = tasks.related_id AND leads.deleted_at IS NULL AND deals.status = ? AND deals.created_at >= ?))
			OR (tasks.related_type = ? AND EXISTS (SELECT 1 FROM contacts JOIN deals ON deals.company_id = contacts.company_id AND deals.deleted_at IS NULL WHERE contacts.id = tasks.related_id AND contacts.deleted_at IS NULL AND deals.status = ? AND deals.created_at >= ?))
		)`,
			models.RelatedTypeCompany, models.DealStatusWon, campaign.CreatedAt,
			models.RelatedTypeLead, models.DealStatusWon, campaign.CreatedAt,
			models.RelatedTypeContact, models.DealStatusWon, campaign.CreatedAt,
		)
	// Postgres' COUNT(DISTINCT a, b) isn't valid multi-column syntax (it
	// needs a row expression), so distinct on a single concatenated
	// "type:id" key instead — cheap since related_type is only ever a
	// handful of short values.
	if err := convertedQuery.Distinct("tasks.related_type || ':' || tasks.related_id::text").Count(&converted).Error; err != nil {
		return utils.Internal(c, "Failed to compute campaign progress")
	}

	outcomes, err := h.outcomeCounts(campaign.ID)
	if err != nil {
		return utils.Internal(c, "Failed to compute campaign progress")
	}
	resp := fiber.Map{
		"total":     total,
		"done":      done,
		"pending":   pending,
		"converted": converted,
		"outcomes":  outcomes,
	}
	// Deal counts and values are only for callers who could read the deals
	// themselves; the rest of the progress stays open to every role.
	if canReadDeals(c) {
		deals, err := h.dealTotals(campaign)
		if err != nil {
			return utils.Internal(c, "Failed to compute campaign progress")
		}
		resp["open_deals"] = deals.OpenDeals
		resp["pipeline_value"] = deals.PipelineValue
		resp["won_deals"] = deals.WonDeals
		resp["won_value"] = deals.WonValue
	}
	return utils.OK(c, resp)
}

// canReadDeals mirrors the /deals access rules: the caller's role must be in
// SalesPipelineRoles (Operation has no deal access), and an /open request's
// API key must also hold deals:read.
func canReadDeals(c *fiber.Ctx) bool {
	role := middleware.CurrentRole(c)
	allowed := false
	for _, r := range models.SalesPipelineRoles {
		if r == role {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	if _, isAPIKey := middleware.CurrentAPIKeyID(c); isAPIKey {
		return middleware.HasScope(c, models.ScopeDealsRead)
	}
	return true
}

// outcomeCounts tallies this campaign's done Tasks by Outcome — every valid
// outcome is present (0 when none), so clients needn't default missing keys.
// Done tasks without an outcome aren't counted here.
func (h *CampaignHandler) outcomeCounts(campaignID uint) (map[models.TaskOutcome]int64, error) {
	var rows []struct {
		Outcome models.TaskOutcome
		Count   int64
	}
	err := h.DB.Model(&models.Task{}).
		Select("outcome, COUNT(*) AS count").
		Where("campaign_id = ? AND status = ? AND outcome IS NOT NULL", campaignID, models.TaskStatusDone).
		Group("outcome").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[models.TaskOutcome]int64, len(models.ValidTaskOutcomes))
	for _, o := range models.ValidTaskOutcomes {
		counts[o] = 0
	}
	for _, row := range rows {
		if _, ok := counts[row.Outcome]; ok {
			counts[row.Outcome] = row.Count
		}
	}
	return counts, nil
}

type campaignDealTotals struct {
	OpenDeals     int64
	PipelineValue float64
	WonDeals      int64
	WonValue      float64
}

// dealTotals sums the Deals this campaign's targets opened since it started:
// count and pre-VAT value of the ones still open (pipeline) and the ones Won
// (revenue). A Deal belongs to the campaign when its Company is a target's
// Company (the same matching `converted` uses) or it was converted from a
// targeted Lead. Each Deal counts once, however many targets point at it
// (e.g. a Company and one of its Contacts), so value is never double counted.
func (h *CampaignHandler) dealTotals(campaign models.Campaign) (campaignDealTotals, error) {
	var totals campaignDealTotals

	var companyIDs []uint
	err := h.DB.Raw(`
		SELECT related_id FROM tasks WHERE campaign_id = ? AND related_type = ?
		UNION
		SELECT leads.company_id FROM tasks JOIN leads ON leads.id = tasks.related_id
			WHERE tasks.campaign_id = ? AND tasks.related_type = ? AND leads.deleted_at IS NULL AND leads.company_id IS NOT NULL
		UNION
		SELECT contacts.company_id FROM tasks JOIN contacts ON contacts.id = tasks.related_id
			WHERE tasks.campaign_id = ? AND tasks.related_type = ? AND contacts.deleted_at IS NULL AND contacts.company_id IS NOT NULL`,
		campaign.ID, models.RelatedTypeCompany,
		campaign.ID, models.RelatedTypeLead,
		campaign.ID, models.RelatedTypeContact,
	).Scan(&companyIDs).Error
	if err != nil {
		return totals, err
	}
	var leadIDs []uint
	if err := h.DB.Model(&models.Task{}).
		Where("campaign_id = ? AND related_type = ?", campaign.ID, models.RelatedTypeLead).
		Distinct().Pluck("related_id", &leadIDs).Error; err != nil {
		return totals, err
	}
	if len(companyIDs) == 0 && len(leadIDs) == 0 {
		return totals, nil
	}

	var rows []struct {
		Status models.DealStatus
		Count  int64
		Value  float64
	}
	query := h.DB.Model(&models.Deal{}).
		Select("status, COUNT(*) AS count, COALESCE(SUM(value), 0) AS value").
		Where("created_at >= ?", campaign.CreatedAt).
		Where("status IN ?", []models.DealStatus{models.DealStatusOpen, models.DealStatusWon})
	switch {
	case len(companyIDs) > 0 && len(leadIDs) > 0:
		query = query.Where("(company_id IN ? OR lead_id IN ?)", companyIDs, leadIDs)
	case len(companyIDs) > 0:
		query = query.Where("company_id IN ?", companyIDs)
	default:
		query = query.Where("lead_id IN ?", leadIDs)
	}
	if err := query.Group("status").Scan(&rows).Error; err != nil {
		return totals, err
	}
	for _, row := range rows {
		switch row.Status {
		case models.DealStatusOpen:
			totals.OpenDeals, totals.PipelineValue = row.Count, row.Value
		case models.DealStatusWon:
			totals.WonDeals, totals.WonValue = row.Count, row.Value
		}
	}
	return totals, nil
}
