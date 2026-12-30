package handlers

import (
	"errors"
	"log"
	"net/mail"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/alerts"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/scoring"
	"github.com/igeargeek/sales-system-api/internal/utils"
	"github.com/igeargeek/sales-system-api/internal/webhooks"
)

// validateExternalEmail rejects a syntactically invalid, non-empty email on
// a Lead or Prospect. It's an external contact's address, so unlike a
// User's (utils.IsValidCompanyEmail) any domain is fine; the format still
// matters because ImportHandler.ImportContacts dedupes on it.
//
// Returns utils.ErrHandled (see its doc) if invalid, nil if valid.
func validateExternalEmail(c *fiber.Ctx, email string) error {
	if email == "" {
		return nil
	}
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
		_ = utils.ValidationError(c, "email is not a valid address", map[string][]string{"email": {"invalid"}})
		return utils.ErrHandled
	}
	return nil
}

type LeadHandler struct {
	DB *gorm.DB
}

func NewLeadHandler(db *gorm.DB) *LeadHandler {
	return &LeadHandler{DB: db}
}

// List godoc
// @Summary List leads (Sales pipeline roles)
// @Description Paginated, filterable list of Leads. Admin/Sales Rep/Sales Manager only.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param status query string false "Filter by lead status"
// @Param source query string false "Filter by lead source"
// @Param assigned_to query string false "Filter by assigned Sales Rep user ID, or the word unassigned"
// @Param company_id query int false "Filter by Company ID"
// @Param tag query string false "Filter by tag (case-insensitive)"
// @Param score_band query string false "Filter by score band, one or a comma list (e.g. hot,sql)"
// @Param search query string false "Search by name, email, or company name"
// @Param sort query string false "Sort field, prefix with - for descending (created_at, name, position, company_name, score, status; e.g. -score for highest score first, status for the configured Lead status order, newest first in each)"
// @Param exclude_converted query bool false "Exclude leads already converted to a Deal"
// @Param only_converted query bool false "Only leads already converted to a Deal"
// @Param page query int false "Page number (default 1)"
// @Param per_page query int false "Items per page (default 20, max 200)"
// @Success 200 {object} map[string]interface{} "Paginated lead list (data, page, per_page, total)"
// @Router /leads [get]
func (h *LeadHandler) List(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.Lead{})

	query, needsCompanyJoin, sortField := applyLeadLikeFilters(query, c, "leads", "converted_deal_id")
	var ok bool
	if query, ok = applyUpdatedSince(c, query, "leads"); !ok {
		return nil
	}

	var total int64
	query.Count(&total)

	var leads []models.Lead
	query = applyLeadLikeSort(query, c, "leads", needsCompanyJoin, sortField)
	if err := query.Limit(perPage).Offset(offset).Find(&leads).Error; err != nil {
		return utils.Internal(c, "Failed to list leads")
	}
	return utils.List(c, leads, page, perPage, total)
}

// StatusCounts godoc
// @Summary Count leads per status (Sales pipeline roles)
// @Description Lead counts keyed by status under the same filters as GET /leads, minus status itself: the Leads list's status-pill counts. A status with no Leads is omitted. Admin/Sales Rep/Sales Manager/Marketing only.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param source query string false "Filter by lead source"
// @Param assigned_to query string false "Filter by assigned user ID, or the word unassigned"
// @Param company_id query int false "Filter by Company ID"
// @Param tag query string false "Filter by tag (case-insensitive)"
// @Param search query string false "Search by name, email, or company name"
// @Param exclude_converted query bool false "Exclude leads already converted to a Deal"
// @Param only_converted query bool false "Only leads already converted to a Deal"
// @Success 200 {object} map[string]int64 "data: count per status, e.g. New: 12, Contacted: 4"
// @Router /leads/status-counts [get]
func (h *LeadHandler) StatusCounts(c *fiber.Ctx) error {
	query, _, _ := applyLeadLikeScopeFilters(h.DB.Model(&models.Lead{}), c, "leads", "converted_deal_id")
	var rows []leadStatusCount
	if err := query.Select("leads.status, count(*) as count").Group("leads.status").Scan(&rows).Error; err != nil {
		return utils.Internal(c, "Failed to count leads by status")
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.Status] = row.Count
	}
	return utils.OK(c, counts)
}

type leadForm struct {
	Name      string `json:"name"`
	CompanyID *uint  `json:"company_id"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// LineID: trimmed, blank = null, ≤ maxLineIDLen; kept on update when
	// the key is omitted (newer than existing clients).
	LineID *string           `json:"line_id"`
	Source models.LeadSource `json:"source"`
	Status models.LeadStatus `json:"status"`
	// DisqualifiedReason; see resolveLeadDisqualifiedReason: kept while
	// the Lead stays disqualified and the key is omitted, cleared when it
	// leaves the disqualified stage.
	DisqualifiedReason *string `json:"disqualified_reason"`
	Notes              string  `json:"notes"`
	AssignedTo         *uint   `json:"assigned_to"`
	// Classification: FR-CRM-007. Only "sql" is honored as an explicit
	// manual override (a rep marking a Lead "sales-ready"); any other value
	// (including empty) falls back to the auto-computed mql/none result from
	// computeAndClassify, so a client can't accidentally set "mql" directly.
	Classification   models.LeadClassification   `json:"classification"`
	BusinessUnit     *models.BusinessUnit        `json:"business_unit"`
	BusinessUnitItem *string                     `json:"business_unit_item"`
	ReferredByType   *models.ActivityRelatedType `json:"referred_by_type"`
	ReferredByID     *uint                       `json:"referred_by_id"`
	// Lead-scoring Fit inputs and the manual Sales Ready mark: pointers so
	// an omitted field keeps the stored value on PUT (older clients don't
	// send them). sales_ready: false clears a mark; classification "sql"
	// still sets one.
	JobTitle         *string `json:"job_title"`
	IsDecisionMaker  *bool   `json:"is_decision_maker"`
	Location         *string `json:"location"`
	BudgetIdentified *bool   `json:"budget_identified"`
	SalesReady       *bool   `json:"sales_ready"`
	// Ad attribution (optional; omitted keeps it on update).
	attributionForm
}

// applyScoringInputs copies the optional scoring fields present in the form.
func (f *leadForm) applyScoringInputs(lead *models.Lead) {
	if f.JobTitle != nil {
		lead.JobTitle = strings.TrimSpace(*f.JobTitle)
	}
	if f.IsDecisionMaker != nil {
		lead.IsDecisionMaker = *f.IsDecisionMaker
	}
	if f.Location != nil {
		lead.Location = strings.TrimSpace(*f.Location)
	}
	if f.BudgetIdentified != nil {
		lead.BudgetIdentified = *f.BudgetIdentified
	}
	if f.SalesReady != nil {
		lead.SalesReady = *f.SalesReady
	}
	if f.Classification == models.LeadClassificationSQL {
		lead.SalesReady = true
	}
}

// validateReferredBy enforces both-or-neither on ReferredByType/ReferredByID:
// a Lead's referrer is always an existing Company or Contact, never a
// Deal/Prospect, per models.IsValidReferrerType (activity.go, next to
// ActivityRelatedType's own definition: the broader enum this borrows from),
// and, once type is known, that the referenced row actually exists.
func validateReferredBy(c *fiber.Ctx, db *gorm.DB, referredByType *models.ActivityRelatedType, referredByID *uint) error {
	if referredByType == nil && referredByID == nil {
		return nil
	}
	if referredByType == nil || referredByID == nil {
		_ = utils.ValidationError(c, "referred_by_type and referred_by_id must both be set or both omitted", map[string][]string{"referred_by_type": {"required_with_referred_by_id"}})
		return utils.ErrHandled
	}
	if !models.IsValidReferrerType(*referredByType) {
		_ = utils.ValidationError(c, "referred_by_type must be company or contact", map[string][]string{"referred_by_type": {"invalid"}})
		return utils.ErrHandled
	}
	var existsErr error
	if *referredByType == models.RelatedTypeCompany {
		existsErr = db.First(&models.Company{}, *referredByID).Error
	} else {
		existsErr = db.First(&models.Contact{}, *referredByID).Error
	}
	if existsErr != nil {
		_ = utils.NotFound(c, "Referred-by company/contact not found")
		return utils.ErrHandled
	}
	return nil
}

// validateLeadCompanyID checks that an explicitly-set (optional) company_id
// exists (404 "Company not found", like projects.go's Company lookup). Note
// Contact create/update answer the same case with a 422 on company_id.
func validateLeadCompanyID(c *fiber.Ctx, db *gorm.DB, companyID *uint) error {
	if companyID == nil {
		return nil
	}
	if err := db.First(&models.Company{}, *companyID).Error; err != nil {
		_ = utils.NotFound(c, "Company not found")
		return utils.ErrHandled
	}
	return nil
}

// validateLeadStatus writes a 422 and returns utils.ErrHandled for a status
// that isn't an active LeadStage (Admin → Pipeline Config). Empty is allowed
// through; each caller decides what it means (Create: the default stage,
// Update: keep, UpdateStatus: required).
func validateLeadStatus(c *fiber.Ctx, db *gorm.DB, status models.LeadStatus) error {
	if utils.IsActiveLeadStage(db, string(status)) {
		return nil
	}
	_ = utils.ValidationError(c, "status must be an active Lead status", map[string][]string{"status": {"invalid"}})
	return utils.ErrHandled
}

// resolveLeadDisqualifiedReason is the Lead's disqualified_reason once its
// final status is known (Create, Update and UpdateStatus share it). A
// non-empty value outside models.ValidLeadDisqualifyReasons is a 422
// (fields.disqualified_reason ["invalid"]) whatever the status. Outside the
// disqualified stage (utils.DisqualifiedLeadStage) the reason is always nil,
// so leaving Disqualified wipes it. In it: a sent value is stored, a sent
// null or "" clears it, and an omitted key (sent == false) keeps stored.
// Never required: the Kanban drag and bulk tools don't send it.
//
// Returns utils.ErrHandled once a 422 is written: the caller should
// `return nil`, like the validateX helpers.
func resolveLeadDisqualifiedReason(c *fiber.Ctx, db *gorm.DB, value *string, sent bool, status models.LeadStatus, stored *string) (*string, error) {
	var reason *string
	if value != nil {
		if v := strings.TrimSpace(*value); v != "" {
			if !models.IsValidLeadDisqualifyReason(models.LeadDisqualifyReason(v)) {
				_ = utils.ValidationError(c, "disqualified_reason is not a valid reason", map[string][]string{"disqualified_reason": {"invalid"}})
				return nil, utils.ErrHandled
			}
			reason = &v
		}
	}
	if status != utils.DisqualifiedLeadStage(db) {
		return nil, nil
	}
	if !sent {
		return stored, nil
	}
	return reason, nil
}

// Create godoc
// @Summary Create a lead (Sales pipeline roles)
// @Description Admin/Sales Rep/Sales Manager only. A Sales Rep cannot assign the new lead to another rep; assigned_to must be an active user in a sales role. If assigned_to is omitted, the lead is auto-assigned round-robin among active Sales Reps by current open-record load. A lead whose email (case-insensitive) or phone (digits only, +66 read as 0) matches an existing lead is a 409 unless allow_duplicate=true.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body leadForm true "Lead fields"
// @Param allow_duplicate query bool false "true creates the lead even if another has the same email or phone"
// @Success 201 {object} models.Lead
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 403 {object} map[string]interface{} "Cannot assign a lead to another sales rep"
// @Failure 409 {object} map[string]interface{} "Another lead has the same email or phone (error.fields, error.duplicate_of)"
// @Failure 422 {object} map[string]interface{} "status is not an active Lead status (GET /admin/lead-stages), or assigned_to is not an active sales user"
// @Router /leads [post]
func (h *LeadHandler) Create(c *fiber.Ctx) error {
	var form leadForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Name == "" {
		return utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
	}
	if !utils.IsActiveLeadSource(h.DB, string(form.Source)) {
		return utils.ValidationError(c, "source is not a valid active lead source", map[string][]string{"source": {"invalid"}})
	}
	if err := validateLeadStatus(c, h.DB, form.Status); err != nil {
		return nil
	}
	if err := validateExternalEmail(c, form.Email); err != nil {
		return nil
	}
	if !models.IsValidBusinessUnit(form.BusinessUnit) {
		return utils.ValidationError(c, "business_unit must be Project or Product", map[string][]string{"business_unit": {"invalid"}})
	}
	if err := validateReferredBy(c, h.DB, form.ReferredByType, form.ReferredByID); err != nil {
		return nil
	}
	if err := validateLeadCompanyID(c, h.DB, form.CompanyID); err != nil {
		return nil
	}
	if err := validateAssignee(h.DB, form.AssignedTo); err != nil {
		return respondAssigneeErr(c, err)
	}
	if err := rejectDuplicate(c, h.DB, &models.Lead{}, "lead", form.Email, form.Phone); err != nil {
		return nil
	}

	// Auto-assign only when the caller picked no owner; other write paths
	// never auto-assign.
	if form.AssignedTo == nil {
		if autoID, err := h.pickAutoAssignee(); err != nil {
			return utils.Internal(c, "Failed to auto-assign lead")
		} else if autoID != nil {
			form.AssignedTo = autoID
		}
	}

	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}
	notes, ok := cleanRichField(c, "notes", form.Notes, "")
	if !ok {
		return nil
	}
	attribution, err := resolveAttribution(c, h.DB, form.attributionForm, nil, true, models.AdAttribution{})
	if err != nil {
		return nil
	}
	lead := models.Lead{
		Name: form.Name, CompanyID: form.CompanyID, Email: form.Email, Phone: form.Phone, LineID: lineID,
		Source: form.Source, Status: form.Status, Notes: notes, AssignedTo: form.AssignedTo,
		BusinessUnit: form.BusinessUnit, BusinessUnitItem: form.BusinessUnitItem,
		ReferredByType: form.ReferredByType, ReferredByID: form.ReferredByID,
		AdAttribution: attribution,
	}
	if lead.Status == "" {
		lead.Status = utils.DefaultLeadStage(h.DB)
	}
	// Same rule as Update; only kept if the Lead is created Disqualified.
	if lead.DisqualifiedReason, err = resolveLeadDisqualifiedReason(c, h.DB, form.DisqualifiedReason, true, lead.Status, nil); err != nil {
		return nil
	}
	form.applyScoringInputs(&lead)
	if err := h.score(&lead); err != nil {
		return utils.Internal(c, "Failed to score lead")
	}
	lead.Position = leadLanes.next(h.DB, lead.Status)
	if err := h.DB.Create(&lead).Error; err != nil {
		return utils.Internal(c, "Failed to create lead")
	}
	auditOwnerOnCreate(h.DB, "lead", lead.ID, lead.AssignedTo, middleware.CurrentUserID(c))
	if err := notifyLeadAssigned(h.DB, lead, nil, middleware.CurrentUserID(c)); err != nil {
		// The Lead is saved; a missing alert must not fail the request.
		log.Printf("notify lead %d assignment: %v", lead.ID, err)
	}
	h.rescoreCompanies(lead.ID, lead.CompanyID)
	webhooks.Emit(h.DB, models.EventLeadCreated, lead)
	return utils.Created(c, lead)
}

// score recomputes the Lead's score (internal/scoring) in memory and sets
// its band and classification: FR-CRM-006/007.
func (h *LeadHandler) score(lead *models.Lead) error {
	_, err := scoring.Score(h.DB, lead, time.Now())
	return err
}

// rescoreCompanies rescores the other open Leads of the given Companies
// after a Lead joined or left them ("people from the same company" counts
// them). The Lead's own write already succeeded, so a failure is logged.
func (h *LeadHandler) rescoreCompanies(leadID uint, companyIDs ...*uint) {
	seen := map[uint]bool{}
	for _, id := range companyIDs {
		if id == nil || seen[*id] {
			continue
		}
		seen[*id] = true
		if err := scoring.RefreshCompany(h.DB, *id, time.Now()); err != nil {
			log.Printf("leads: rescore company %d after lead %d: %v", *id, leadID, err)
		}
	}
}

// pickAutoAssignee implements round-robin lead assignment via a stateless
// least-open-load strategy: among active Sales Reps, pick whoever currently
// owns the fewest open (non-closed) Leads+Deals. This is equivalent in
// steady-state to strict round robin (every assignment goes to whoever is
// "next up" by load) but needs no new cursor/counter table; it's derived
// live from existing assignment data, which also makes it self-healing if
// leads are reassigned/deleted/bulk-reassigned outside the rotation.
// Returns (nil, nil) if there are no active Sales Reps to assign to.
func (h *LeadHandler) pickAutoAssignee() (*uint, error) {
	var reps []models.User
	if err := h.DB.Where("role = ? AND is_active = ?", models.RoleSalesRep, true).
		Order("id").Find(&reps).Error; err != nil {
		return nil, err
	}
	if len(reps) == 0 {
		return nil, nil
	}

	type loadRow struct {
		UserID uint
		Cnt    int64
	}
	load := make(map[uint]int64, len(reps))
	for _, r := range reps {
		load[r.ID] = 0
	}

	var leadLoads []loadRow
	if err := h.DB.Model(&models.Lead{}).
		Select("assigned_to as user_id, count(*) as cnt").
		Where("assigned_to IS NOT NULL AND status NOT IN ?",
			// Qualified/Disqualified are done; a parked Lead (Nurturing) is
			// kept for later, not active work.
			utils.InactiveWorkLeadStages(h.DB)).
		Group("assigned_to").Scan(&leadLoads).Error; err != nil {
		return nil, err
	}
	for _, lr := range leadLoads {
		if _, ok := load[lr.UserID]; ok {
			load[lr.UserID] += lr.Cnt
		}
	}

	var dealLoads []loadRow
	if err := h.DB.Model(&models.Deal{}).
		Select("assigned_to as user_id, count(*) as cnt").
		Where("assigned_to IS NOT NULL AND status = ?", models.DealStatusOpen).
		Group("assigned_to").Scan(&dealLoads).Error; err != nil {
		return nil, err
	}
	for _, dr := range dealLoads {
		if _, ok := load[dr.UserID]; ok {
			load[dr.UserID] += dr.Cnt
		}
	}

	best := reps[0]
	bestLoad := load[best.ID]
	for _, r := range reps[1:] {
		if load[r.ID] < bestLoad {
			best, bestLoad = r, load[r.ID]
		}
	}
	id := best.ID
	return &id, nil
}

// Get godoc
// @Summary Get a lead
// @Description Any authenticated role (deliberately open, e.g. reachable from Prospect conversion).
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} models.Lead
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id} [get]
func (h *LeadHandler) Get(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	return utils.OK(c, lead)
}

// ScoreBreakdown godoc
// @Summary Explain a Lead's score (Sales pipeline roles)
// @Description FR-CRM-007: the Lead's score recomputed live (internal/scoring): score (rounded) and score_exact, band and band_style, classification and sales_ready, parts (fit, behavior, intent, recency; each with its raw points, full points, 0–100 score, weight, weighted contribution and the matched criteria, count = matching occurrences), marketing_score, sales_score, last_engaged_at and days_since_engaged. Readable without Admin access to /admin/lead-scoring-criteria.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} map[string]interface{} "scoring.Result plus band_style, classification, sales_ready"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/score-breakdown [get]
func (h *LeadHandler) ScoreBreakdown(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	model, err := scoring.LoadModel(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to compute score breakdown")
	}
	signals, err := scoring.LoadSignals(h.DB, &lead)
	if err != nil {
		return utils.Internal(c, "Failed to compute score breakdown")
	}
	result := scoring.Compute(model, &lead, signals, time.Now())
	return utils.OK(c, fiber.Map{
		"score":              result.Total,
		"score_exact":        result.Exact,
		"band":               result.Band,
		"band_style":         model.BandStyle,
		"classification":     scoring.Classification(result.Band, lead.SalesReady),
		"sales_ready":        lead.SalesReady,
		"parts":              result.Parts,
		"marketing_score":    result.MarketingScore,
		"sales_score":        result.SalesScore,
		"last_engaged_at":    result.LastEngagedAt,
		"days_since_engaged": result.DaysSinceEngaged,
	})
}

// Update godoc
// @Summary Update a lead (Sales pipeline roles)
// @Description Admin/Sales Rep/Sales Manager, and only if the caller owns the lead or has manager-level write access. Reassigning to another rep is likewise restricted. Omitting classification leaves an existing manual "sql" override in place rather than letting it be auto-recomputed away; omitting status keeps the stored one. An unchanged source is not re-validated against the active Lead sources (a Prospect-converted Lead may carry a Prospect source). disqualified_reason (no_budget, no_need, no_authority, bad_timing, competitor, unreachable, not_a_fit, duplicate, other; optional) is kept only while the final status is the disqualified stage: sent = stored, null or "" = cleared, omitted = kept; any other status clears it.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body leadForm true "Lead fields"
// @Success 200 {object} models.Lead
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "status is not an active Lead status (GET /admin/lead-stages), a changed assigned_to is not an active sales user, or disqualified_reason is not a valid reason"
// @Router /leads/{id} [put]
func (h *LeadHandler) Update(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	if !CanWrite(c, lead.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to update this lead")
	}

	var form leadForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	// An unchanged source isn't re-validated, so a Lead converted from a
	// Prospect (carrying a source from the retired Prospect-only list, like
	// "Marketing Campaign") or one whose source was since deactivated stays
	// editable.
	if form.Source != lead.Source && !utils.IsActiveLeadSource(h.DB, string(form.Source)) {
		return utils.ValidationError(c, "source is not a valid active lead source", map[string][]string{"source": {"invalid"}})
	}
	// Same for an unchanged status: one an Admin deactivated since doesn't
	// block editing the rest of the Lead.
	if form.Status != lead.Status {
		if err := validateLeadStatus(c, h.DB, form.Status); err != nil {
			return nil
		}
	}
	if err := validateExternalEmail(c, form.Email); err != nil {
		return nil
	}
	if !models.IsValidBusinessUnit(form.BusinessUnit) {
		return utils.ValidationError(c, "business_unit must be Project or Product", map[string][]string{"business_unit": {"invalid"}})
	}
	if err := validateReferredBy(c, h.DB, form.ReferredByType, form.ReferredByID); err != nil {
		return nil
	}
	if err := validateLeadCompanyID(c, h.DB, form.CompanyID); err != nil {
		return nil
	}
	// Only a changed owner is checked: the form resends the stored one on
	// every save, and a since-deactivated owner shouldn't block other edits.
	if !utils.UintPtrEqual(form.AssignedTo, lead.AssignedTo) {
		if err := validateAssignee(h.DB, form.AssignedTo); err != nil {
			return respondAssigneeErr(c, err)
		}
	}

	// Captured before the mutation: the form resubmits the full Lead on
	// every save, so this is how a real status change is told apart.
	oldStatus := lead.Status
	oldAssignee := lead.AssignedTo
	oldCompanyID := lead.CompanyID
	if form.Status == "" {
		form.Status = lead.Status // omitted keeps the stored status, not ""
	}
	disqualifiedReason, err := resolveLeadDisqualifiedReason(c, h.DB, form.DisqualifiedReason, bodyHas(c, "disqualified_reason"), form.Status, lead.DisqualifiedReason)
	if err != nil {
		return nil
	}

	lineID, err := optionalText(c, "line_id", form.LineID, maxLineIDLen)
	if err != nil {
		return nil
	}
	notes, ok := cleanRichField(c, "notes", form.Notes, lead.Notes)
	if !ok {
		return nil
	}
	// Omitted attribution keys keep the stored values.
	keys, _ := bodyKeys(c)
	attribution, err := resolveAttribution(c, h.DB, form.attributionForm, keys, false, lead.AdAttribution)
	if err != nil {
		return nil
	}
	lead.AdAttribution = attribution
	lead.Name, lead.CompanyID, lead.Email, lead.Phone = form.Name, form.CompanyID, form.Email, form.Phone
	if bodyHas(c, "line_id") {
		lead.LineID = lineID
	}
	lead.Source, lead.Status, lead.Notes, lead.AssignedTo = form.Source, form.Status, notes, form.AssignedTo
	lead.DisqualifiedReason = disqualifiedReason
	lead.BusinessUnit, lead.BusinessUnitItem = form.BusinessUnit, form.BusinessUnitItem
	lead.ReferredByType, lead.ReferredByID = form.ReferredByType, form.ReferredByID
	if oldStatus != lead.Status {
		lead.MarkStageEntered(string(oldStatus))
		// No drag geometry on the edit form: append to the new lane's end.
		lead.Position = leadLanes.next(h.DB, lead.Status)
	}

	// Omitted scoring fields and an omitted sales_ready keep their stored
	// values (a manual Sales Ready mark survives an ordinary edit).
	form.applyScoringInputs(&lead)
	if err := h.score(&lead); err != nil {
		return utils.Internal(c, "Failed to score lead")
	}

	// Logs a company-scoped Activity when status actually changed, so
	// Company.last_activity_at reflects that the customer was contacted:
	// mirrors ProspectHandler.Update/DealHandler.Update's same treatment.
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&lead).Error; err != nil {
			return err
		}
		if err := auditOwnerChange(tx, "lead", lead.ID, oldAssignee, lead.AssignedTo, middleware.CurrentUserID(c)); err != nil {
			return err
		}
		if err := notifyLeadAssigned(tx, lead, oldAssignee, middleware.CurrentUserID(c)); err != nil {
			return err
		}
		return utils.LogStatusChangeActivity(tx, "Lead", oldStatus, lead.Status, lead.CompanyID, oldCompanyID, middleware.CurrentUserID(c))
	})
	if err != nil {
		return utils.Internal(c, "Failed to update lead")
	}
	if !utils.UintPtrEqual(oldCompanyID, lead.CompanyID) {
		h.rescoreCompanies(lead.ID, oldCompanyID, lead.CompanyID)
	}
	webhooks.Emit(h.DB, models.EventLeadUpdated, lead)
	alerts.ResolveFor(h.DB, models.RelatedTypeLead, lead.ID)
	if oldStatus != lead.Status {
		alerts.ResolveFor(h.DB, models.RelatedTypeCompany, idsOf(lead.CompanyID, oldCompanyID)...)
	}
	return utils.OK(c, lead)
}

type leadStatusForm struct {
	Status models.LeadStatus `json:"status"`
	// Position is the Kanban drag-drop's computed insertion point within the
	// destination Status lane (a pointer so an omitted field, e.g. the mobile
	// dropdown-move, is distinguishable from an explicit 0); see
	// Lead.Position's doc comment (models/lead.go).
	Position *float64 `json:"position"`
	// DisqualifiedReason (optional); see resolveLeadDisqualifiedReason:
	// stored when moving into the disqualified stage, kept there when
	// omitted, cleared on any move out of it.
	DisqualifiedReason *string `json:"disqualified_reason"`
	// OutcomeReview (optional) is the qualification review captured with a
	// move INTO the Qualified- or Disqualified-flagged stage, created in the
	// same transaction with result qualified/disqualified (outcomes.go).
	// Into Disqualified with no disqualified_reason, the review's
	// primary_reason becomes it. Ignored on any other move.
	OutcomeReview *outcomeReviewForm `json:"outcome_review"`
}

// UpdateStatus godoc
// @Summary Move a lead to a new status (Kanban drag-and-drop) (Sales pipeline roles)
// @Description Dedicated narrow-PATCH endpoint for the Kanban drag-and-drop quick-move: unlike the full-record `PUT /leads/:id`, this only ever touches status/position, so a drag-move never risks blanking out the rest of the record. Mirrors DealHandler.UpdateStage. disqualified_reason (optional) is stored when the new status is the disqualified stage (null or "" clears it, omitted keeps it); a move to any other status clears it. Optional outcome_review (a review's editable fields, no result): on a move INTO the Qualified- or Disqualified-flagged stage it is validated (422, field keys prefixed "outcome_review.") and created in the same transaction with result qualified/disqualified, plus an outcome_reviewed audit row; into Disqualified without disqualified_reason, the review's primary_reason becomes it. Ignored on any other move.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body leadStatusForm true "New status/position, optional disqualified_reason"
// @Success 200 {object} models.Lead
// @Header 200 {string} X-Lane-Rebalanced "\"true\" when the destination lane was renumbered to 1..n: refetch the lane, its other cards' positions changed"
// @Failure 400 {object} map[string]interface{} "status is required"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "status is not an active Lead status (GET /admin/lead-stages), position out of range (±1e9), disqualified_reason is not a valid reason, or an invalid outcome_review (outcome_review.<field>)"
// @Router /leads/{id}/status [patch]
func (h *LeadHandler) UpdateStatus(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	if !CanWrite(c, lead.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to update this lead")
	}

	var form leadStatusForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if form.Status == "" {
		return utils.ValidationError(c, "status is required", map[string][]string{"status": {"required"}})
	}
	if err := validateLeadStatus(c, h.DB, form.Status); err != nil {
		return nil
	}
	if err := validateCardPosition(c, form.Position); err != nil {
		return nil
	}
	// The qualification review, when the move goes into the Qualified or
	// Disqualified stage and one was sent.
	var review *models.OutcomeReview
	if form.OutcomeReview != nil && form.Status != lead.Status {
		if result := leadOutcomeState(h.DB, form.Status); result != "" {
			var ok bool
			if review, ok = captureOutcomeReview(c, form.OutcomeReview, models.OutcomeEntityLead, result); !ok {
				return nil
			}
		}
	}
	disqualifiedReason, err := resolveLeadDisqualifiedReason(c, h.DB, form.DisqualifiedReason, bodyHas(c, "disqualified_reason"), form.Status, lead.DisqualifiedReason)
	if err != nil {
		return nil
	}
	if review != nil && review.Result == models.OutcomeResultDisqualified && disqualifiedReason == nil {
		reason := review.PrimaryReason
		disqualifiedReason = &reason
	}

	rebalanced, err := h.moveToStatus(&lead, leadMove{
		Status: form.Status, Position: form.Position, DisqualifiedReason: disqualifiedReason, Review: review,
	}, middleware.CurrentUserID(c))
	if err != nil {
		return utils.Internal(c, "Failed to update lead status")
	}
	if rebalanced {
		c.Set(LaneRebalancedHeader, "true")
	}
	return utils.OK(c, lead)
}

// leadMove is one validated status move.
type leadMove struct {
	Status             models.LeadStatus
	Position           *float64 // nil appends to the new lane's end
	DisqualifiedReason *string
	Review             *models.OutcomeReview
}

// moveToStatus saves a status move with everything that goes with it: card
// position, stage_entered_at, score, the outcome review, the Company's
// activity, the lead.updated webhook and the alert Tasks it settles. Shared
// by UpdateStatus and the move a logged first contact makes
// (lead_first_contact.go). The caller has checked access and the status.
func (h *LeadHandler) moveToStatus(lead *models.Lead, move leadMove, actorID uint) (rebalanced bool, err error) {
	oldStatus := lead.Status
	lead.Status = move.Status
	lead.DisqualifiedReason = move.DisqualifiedReason
	lead.Position = leadLanes.placeOnMove(h.DB, move.Position, oldStatus != lead.Status, lead.Status, lead.Position)
	if oldStatus != lead.Status {
		lead.MarkStageEntered(string(oldStatus))
	}
	// Status is an Intent signal: rescore before saving.
	if err := h.score(lead); err != nil {
		return false, err
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(lead).Error; err != nil {
			return err
		}
		var err error
		if rebalanced, err = leadLanes.rebalanceIfCrowded(tx, lead.Status, lead.ID, &lead.Position); err != nil {
			return err
		}
		if move.Review != nil {
			parent := &outcomeParent{EntityType: models.OutcomeEntityLead, ID: lead.ID, Lead: lead}
			if err := createOutcomeReview(tx, parent, move.Review, actorID); err != nil {
				return err
			}
		}
		return utils.LogStatusChangeActivity(tx, "Lead", oldStatus, lead.Status, lead.CompanyID, lead.CompanyID, actorID)
	})
	if err != nil {
		return false, err
	}
	webhooks.Emit(h.DB, models.EventLeadUpdated, *lead)
	alerts.ResolveFor(h.DB, models.RelatedTypeLead, lead.ID)
	if oldStatus != lead.Status {
		alerts.ResolveFor(h.DB, models.RelatedTypeCompany, idsOf(lead.CompanyID)...)
	}
	return rebalanced, nil
}

// Delete godoc
// @Summary Delete a lead (Sales pipeline roles)
// @Description Admin/Sales Rep/Sales Manager, and only if the caller owns the lead or has manager-level write access. Soft-delete: recoverable via Restore/Trash.
// @Tags leads
// @Security BearerAuth
// @Param id path int true "Lead ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not authorized to delete this lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id} [delete]
func (h *LeadHandler) Delete(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	if !CanWrite(c, lead.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to delete this lead")
	}
	actorID := middleware.CurrentUserID(c)
	if err := utils.GenericSoftDelete(h.DB, &lead, actorID); err != nil {
		return utils.Internal(c, "Failed to delete lead")
	}
	return utils.NoContent(c)
}

// Trash godoc
// @Summary List deleted leads (Admin/Sales Manager only)
// @Description Returns soft-deleted Leads.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param search query string false "Search by name"
// @Success 200 {object} map[string]interface{} "Paginated lead list (data, page, per_page, total)"
// @Router /leads/trash [get]
func (h *LeadHandler) Trash(c *fiber.Ctx) error {
	return utils.GenericTrash[models.Lead](c, h.DB, "Failed to list deleted leads", "name")
}

// Restore godoc
// @Summary Restore a deleted lead (Admin/Sales Manager only)
// @Description Un-does a soft-delete.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} models.Lead
// @Failure 404 {object} map[string]interface{} "Deleted lead not found"
// @Router /leads/{id}/restore [post]
func (h *LeadHandler) Restore(c *fiber.Ctx) error {
	return utils.GenericRestore[models.Lead](c, h.DB, "Deleted lead not found", "Failed to restore lead")
}

// BulkReassign godoc
// @Summary Bulk-reassign leads (Admin/Sales Manager only)
// @Description Reassigns every listed Lead to a new owner in one transaction.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkReassignForm true "Lead IDs and new assignee"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /leads/bulk-reassign [patch]
func (h *LeadHandler) BulkReassign(c *fiber.Ctx) error {
	return bulkReassignEntity(c, h.DB, "lead",
		func(l *models.Lead) *uint { return l.AssignedTo },
		func(l *models.Lead, v *uint) { l.AssignedTo = v })
}

// BulkTag godoc
// @Summary Bulk-tag leads (Admin/Sales Manager only)
// @Description Adds ("add", default) or replaces ("set") tags on every listed Lead in one transaction.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkTagForm true "Lead IDs, tags, and mode (add/set)"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /leads/bulk-tag [patch]
func (h *LeadHandler) BulkTag(c *fiber.Ctx) error {
	if err := bulkTagEntity(c, h.DB, "lead",
		func(l *models.Lead) *uint { return l.AssignedTo },
		func(l *models.Lead) []string { return []string(l.Tags) },
		func(l *models.Lead, tags []string) { l.Tags = tags }); err != nil {
		return err
	}
	// Tags can be Intent signals ("has_tag" criteria): rescore what changed.
	// The tags are already saved, so a scoring failure is logged, not a 500;
	// the daily refresh catches it up.
	if c.Response().StatusCode() == fiber.StatusNoContent {
		var form bulkTagForm
		if err := c.BodyParser(&form); err == nil {
			if err := scoring.RefreshIDs(h.DB, form.IDs, time.Now()); err != nil {
				log.Printf("leads: rescore after bulk tag: %v", err)
			}
		}
	}
	return nil
}

// BulkArchive godoc
// @Summary Bulk-archive leads (Admin/Sales Manager only)
// @Description Soft-deletes every listed Lead (same as Delete), in one transaction.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body bulkIDsForm true "Lead IDs"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{} "ids is required"
// @Router /leads/bulk-archive [patch]
func (h *LeadHandler) BulkArchive(c *fiber.Ctx) error {
	return bulkArchiveEntity(c, h.DB, "lead", func(l *models.Lead) *uint { return l.AssignedTo })
}

type convertRequest struct {
	CompanyID *uint `json:"company_id"`
	// CompanyName names the Company when Convert has to create one (no
	// company_id, and the Lead has no live Company); see
	// resolveOrCreateCompany.
	CompanyName string     `json:"company_name"`
	ContactID   *uint      `json:"contact_id"`
	Deal        dealFields `json:"deal"`
}

// Convert godoc
// @Summary Convert a lead to a deal (Sales pipeline roles)
// @Description Admin/Sales Rep/Sales Manager, and only if the caller owns the lead or has manager-level write access. Converts a Lead into a Deal, reusing or creating the linked Company/Contact as needed: FR-CRM-004, api-system-spec.md §3. deal.custom_fields (optional) is type-checked like Deal Create's, but required custom fields aren't enforced here. The new deal gets Deal Create's validation: value >= 0, a valid expected_close_date, an active stage/channel, a valid business_unit, lost_reason on a Lost stage, the signed-contract gate on a Won stage, and status following the stage's Won/Lost flags. A Sales Rep cannot assign the deal to another rep. An explicit company_id/contact_id must exist, and the contact must belong to that company. Without contact_id, the Lead's own linked Contact (contact_id) is reused when it is live and in the resolved company, else a Contact in the company with the same email (case-insensitive). A created Company is named company_name, else the Lead's soft-deleted Company's name, else the Lead's name. Fails if the lead was already converted, including by a concurrent request. The Lead's status becomes the qualified stage (disqualified_reason cleared) and converted_deal_id is set.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body convertRequest true "Optional company_id/company_name/contact_id overrides and the new deal's fields"
// @Success 200 {object} map[string]interface{} "deal, company, and contact objects"
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 403 {object} map[string]interface{} "Not authorized to convert this lead, or cannot assign a deal to another sales rep"
// @Failure 404 {object} map[string]interface{} "Lead, company or contact not found"
// @Failure 409 {object} map[string]interface{} "Lead has already been converted"
// @Failure 422 {object} map[string]interface{} "Validation error (value, expected_close_date, stage/channel/business_unit, lost_reason, signed contract required, contact not in company)"
// @Router /leads/{id}/convert [post]
func (h *LeadHandler) Convert(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	if !CanWrite(c, lead.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to convert this lead")
	}
	// Fast path only: the authoritative check is the locked re-read inside
	// the transaction below.
	if lead.ConvertedDealID != nil {
		return utils.Conflict(c, "Lead has already been converted")
	}

	var req convertRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if req.Deal.Stage == "" {
		// "Qualified" by default; the first open stage if an Admin has
		// renamed or retired it. Resolved before validation so the Won/Lost
		// gates below see the stage the deal will actually get.
		req.Deal.Stage = models.DealStageQualified
		if !utils.IsActivePipelineStage(h.DB, string(req.Deal.Stage)) {
			req.Deal.Stage = utils.DefaultPipelineStage(h.DB)
		}
	}

	// Deal Create's checks, so a converted deal can't skip any of them.
	form := dealForm{dealFields: req.Deal}
	to, err := validateNewDealForm(c, h.DB, form)
	if err != nil {
		return nil
	}
	customFields, err := convertDealCustomFields(c, h.DB)
	if err != nil {
		return nil
	}
	// The Lead's ad attribution carries over; a key sent in `deal` wins.
	attribution, err := resolveAttribution(c, h.DB, req.Deal.attributionForm, nestedBodyKeys(c, "deal"), false, lead.AdAttribution)
	if err != nil {
		return nil
	}

	var company models.Company
	var contact models.Contact
	var deal models.Deal

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		// Locked re-read + re-check: two concurrent Converts both passed the
		// pre-check above; the second waits here and then sees the first's
		// ConvertedDealID instead of creating a second Deal.
		if err := lockForConvert(tx, &lead, lead.ID); err != nil {
			return err
		}
		if lead.ConvertedDealID != nil {
			return errAlreadyConverted
		}

		// An explicit req.CompanyID wins over the Lead's own company (the
		// usual case); see resolveOrCreateCompany.
		var err error
		company, err = resolveOrCreateCompany(tx, req.CompanyID, lead.CompanyID, newCompanyNames{explicit: req.CompanyName, contact: lead.Name})
		if err != nil {
			return err
		}
		// Without an explicit contact_id, the Contact the Lead is linked to
		// (Lead.contact_id, set by Prospect Convert) is this person when it's
		// still live and at the resolved Company; else match/create by email.
		explicitContact := req.ContactID
		if explicitContact == nil && lead.ContactID != nil {
			var linked models.Contact
			err := tx.Select("id", "company_id").First(&linked, *lead.ContactID).Error
			switch {
			case err == nil && linked.CompanyID == company.ID:
				explicitContact = lead.ContactID
			case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
				return err
			}
		}
		contact, err = resolveOrCreateContact(tx, explicitContact, company.ID, lead.Name, lead.Email, lead.Phone, lead.LineID)
		if err != nil {
			return err
		}

		status, clearLostReason := resolveDealStatus(to, to, false, models.DealStatusOpen)
		deal = models.Deal{
			CompanyID: company.ID, ContactID: contact.ID,
			Title: form.Title, Value: form.Value, Stage: form.Stage,
			Status: status, ExpectedCloseDate: form.ExpectedCloseDate,
			AssignedTo: form.AssignedTo, Channel: form.Channel,
			BusinessUnit: form.BusinessUnit, BusinessUnitItem: form.BusinessUnitItem,
			LeadID: &lead.ID, CustomFields: customFields,
			AdAttribution: attribution,
		}
		if deal.Title == "" {
			deal.Title = lead.Name
		}
		if !clearLostReason {
			deal.LostReason = form.LostReason
		}
		// Same defaults as Deal Create: the stage's configured probability
		// (so a renamed stage keeps its number) and its forecast category.
		prob := utils.StageDefaultProbability(tx, deal.Stage)
		category := models.StageDefaultForecastCategory(deal.Stage)
		deal.Probability, deal.ForecastCategory = &prob, &category
		deal.Position = dealLanes.next(tx, deal.Stage)
		if err := tx.Create(&deal).Error; err != nil {
			return err
		}

		// FR-CRM-090: carry any Lead attachments over to the new Deal rather
		// than leaving them stranded on a Lead that no longer appears in any
		// list view once converted.
		if err := tx.Model(&models.Attachment{}).
			Where("related_type = ? AND related_id = ?", models.AttachmentRelatedLead, lead.ID).
			Updates(map[string]interface{}{"related_type": models.AttachmentRelatedDeal, "related_id": deal.ID}).Error; err != nil {
			return err
		}

		// Always restamped, even if already Qualified: on the Overview
		// Pipeline a converted Lead moves into its own Converted lane
		// (FR-CRM-123), so conversion is a lane change there.
		lead.MarkStageEntered(string(lead.Status))
		lead.Status = utils.QualifiedLeadStage(tx)
		lead.DisqualifiedReason = nil // no longer disqualified
		lead.Position = leadLanes.next(tx, lead.Status)
		lead.ConvertedDealID = &deal.ID
		if err := tx.Save(&lead).Error; err != nil {
			return err
		}
		return utils.LogCompanyActivity(tx, company.ID, "Lead converted to Deal", middleware.CurrentUserID(c))
	})
	if err != nil {
		if writeConvertTxError(c, err, "Lead has already been converted") {
			return nil
		}
		return utils.Internal(c, "Failed to convert lead")
	}

	webhooks.Emit(h.DB, models.EventLeadConverted, fiber.Map{"lead_id": lead.ID, "deal": deal, "company": company, "contact": contact})
	emitDealCreated(h.DB, deal)
	alerts.ResolveFor(h.DB, models.RelatedTypeLead, lead.ID)
	alerts.ResolveFor(h.DB, models.RelatedTypeCompany, company.ID)
	return utils.OK(c, fiber.Map{"deal": deal, "company": company, "contact": contact})
}
