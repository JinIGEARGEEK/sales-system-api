package handlers

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// outcomes.go — Deal Outcome Factors: closure reviews (why a Deal was
// Won/Lost, why a Lead was Qualified/Disqualified) and post-closure notes,
// as sub-resources of a Deal or a Lead (models.OutcomeReview,
// models.OutcomeNote). A review can also be captured atomically with the
// quick-move that closes the record (PATCH /deals/:id/stage,
// PATCH /leads/:id/status, field outcome_review — see captureOutcomeReview).
//
// Access follows the parent record: anyone who may read it reads its
// reviews/notes; writing a review or adding a note needs CanWrite on the
// parent's owner; a note is edited/deleted by its author or a manager.

// OutcomeHandler serves the review and note endpoints.
type OutcomeHandler struct {
	DB *gorm.DB
}

func NewOutcomeHandler(db *gorm.DB) *OutcomeHandler {
	return &OutcomeHandler{DB: db}
}

// outcomeAuditAction is the audit row written when a review is created.
const outcomeAuditAction = "outcome_reviewed"

// outcomeReviewForm is a review's editable fields (+ result, on POST only;
// fixed afterwards, and never sent inside a quick-move's outcome_review).
type outcomeReviewForm struct {
	Result                  string            `json:"result"`
	PrimaryReason           string            `json:"primary_reason"`
	OtherReasons            []string          `json:"other_reasons"`
	DecisionDate            string            `json:"decision_date"`
	Summary                 string            `json:"summary"`
	Factors                 map[string]string `json:"factors"`
	CompetitorName          string            `json:"competitor_name"`
	CompetitorSelected      *bool             `json:"competitor_selected"`
	CompetitorAdvantage     string            `json:"competitor_advantage"`
	CompetitorPriceFeedback string            `json:"competitor_price_feedback"`
	DecisionMaker           string            `json:"decision_maker"`
	DecisionCriteria        []string          `json:"decision_criteria"`
	CustomerFeedback        string            `json:"customer_feedback"`
	CustomerConcerns        string            `json:"customer_concerns"`
	WentWell                string            `json:"went_well"`
	Improvements            string            `json:"improvements"`
	Recommendation          string            `json:"recommendation"`
}

// outcomeErrors collects 422 field errors, keeping the first message.
type outcomeErrors struct {
	fields  map[string][]string
	message string
}

func (e *outcomeErrors) add(field, code, message string) {
	if e.fields == nil {
		e.fields = map[string][]string{}
	}
	for _, c := range e.fields[field] {
		if c == code {
			return
		}
	}
	e.fields[field] = append(e.fields[field], code)
	if e.message == "" {
		e.message = message
	}
}

func (e *outcomeErrors) empty() bool { return len(e.fields) == 0 }

// prefixed returns the field map with every key prefixed (e.g.
// "outcome_review."), for a review nested in another body.
func (e *outcomeErrors) prefixed(prefix string) map[string][]string {
	out := make(map[string][]string, len(e.fields))
	for k, v := range e.fields {
		out[prefix+k] = v
	}
	return out
}

// checkOutcomeText trims v and flags it too_long past max characters.
func checkOutcomeText(errs *outcomeErrors, field, v string, max int) string {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max {
		errs.add(field, "too_long", fmt.Sprintf("%s is at most %d characters", field, max))
	}
	return v
}

// parseOutcomeDate reads a required, not-in-the-future date-only field
// ('YYYY-MM-DD', or an RFC 3339 timestamp read as a server-local day) and
// returns it as 'YYYY-MM-DD'.
func parseOutcomeDate(errs *outcomeErrors, field, v string, now time.Time) string {
	v = strings.TrimSpace(v)
	if v == "" {
		errs.add(field, "required", field+" is required")
		return ""
	}
	day, ok := calendar.ParseLocalDay(v)
	if !ok {
		errs.add(field, "invalid", field+" must be a valid YYYY-MM-DD date")
		return ""
	}
	if day.After(calendar.Today(now)) {
		errs.add(field, "invalid", field+" cannot be in the future")
		return ""
	}
	return day.Format("2006-01-02")
}

// checkOutcomeCodeList validates a list of codes against allowed: every
// entry known and unique (else "invalid" on field). Returns the list
// (trimmed, empty entries dropped), never nil.
func checkOutcomeCodeList(errs *outcomeErrors, field string, in []string, allowed []string) pq.StringArray {
	out := pq.StringArray{}
	seen := map[string]bool{}
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if !models.InOutcomeList(allowed, v) {
			errs.add(field, "invalid", field+" contains an unknown code")
			continue
		}
		if seen[v] {
			errs.add(field, "invalid", field+" contains a duplicate")
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// buildOutcomeReview validates form as a review of entityType with result
// (already checked to be one of the entity's results) and returns the
// editable fields as a review. On a Lead review the deal-only fields are
// dropped unvalidated, whatever was sent.
func buildOutcomeReview(form outcomeReviewForm, entityType, result string, now time.Time) (models.OutcomeReview, *outcomeErrors) {
	errs := &outcomeErrors{}
	isDeal := entityType == models.OutcomeEntityDeal
	reasons := models.OutcomeReasonsFor(result)

	r := models.OutcomeReview{Result: result}
	r.PrimaryReason = strings.TrimSpace(form.PrimaryReason)
	switch {
	case r.PrimaryReason == "":
		errs.add("primary_reason", "required", "primary_reason is required")
	case !models.InOutcomeList(reasons, r.PrimaryReason):
		errs.add("primary_reason", "invalid", "primary_reason is not a reason for this result")
	}

	r.OtherReasons = checkOutcomeCodeList(errs, "other_reasons", form.OtherReasons, reasons)
	if r.PrimaryReason != "" && models.InOutcomeList(r.OtherReasons, r.PrimaryReason) {
		errs.add("other_reasons", "invalid", "other_reasons cannot repeat primary_reason")
	}
	if len(r.OtherReasons) > models.MaxOutcomeOtherReasons {
		errs.add("other_reasons", "too_long", fmt.Sprintf("other_reasons has at most %d entries", models.MaxOutcomeOtherReasons))
	}

	r.DecisionDate = parseOutcomeDate(errs, "decision_date", form.DecisionDate, now)

	r.Summary = checkOutcomeText(errs, "summary", form.Summary, models.MaxOutcomeText)
	if r.Summary == "" {
		errs.add("summary", "required", "summary is required")
	}

	r.DecisionMaker = checkOutcomeText(errs, "decision_maker", form.DecisionMaker, models.MaxOutcomeName)
	r.DecisionCriteria = checkOutcomeCodeList(errs, "decision_criteria", form.DecisionCriteria, models.OutcomeDecisionCriteria)
	r.CustomerFeedback = checkOutcomeText(errs, "customer_feedback", form.CustomerFeedback, models.MaxOutcomeText)
	r.CustomerConcerns = checkOutcomeText(errs, "customer_concerns", form.CustomerConcerns, models.MaxOutcomeText)
	r.WentWell = checkOutcomeText(errs, "went_well", form.WentWell, models.MaxOutcomeText)
	r.Improvements = checkOutcomeText(errs, "improvements", form.Improvements, models.MaxOutcomeText)
	r.Recommendation = checkOutcomeText(errs, "recommendation", form.Recommendation, models.MaxOutcomeText)

	r.Factors = models.OutcomeFactors{}
	if !isDeal {
		r.Normalize()
		return r, errs
	}
	for key, rating := range form.Factors {
		rating = strings.TrimSpace(rating)
		if rating == "" {
			continue
		}
		if !models.InOutcomeList(models.OutcomeFactorKeys, key) || !models.InOutcomeList(models.OutcomeRatings, rating) {
			errs.add("factors", "invalid", "factors has an unknown factor or rating")
			continue
		}
		r.Factors[key] = rating
	}
	r.CompetitorName = checkOutcomeText(errs, "competitor_name", form.CompetitorName, models.MaxOutcomeName)
	if r.CompetitorName == "" && result == models.OutcomeResultLost && models.InOutcomeList(models.OutcomeCompetitorReasons, r.PrimaryReason) {
		errs.add("competitor_name", "required", "competitor_name is required for a competitor reason")
	}
	r.CompetitorSelected = form.CompetitorSelected
	r.CompetitorAdvantage = checkOutcomeText(errs, "competitor_advantage", form.CompetitorAdvantage, models.MaxOutcomeText)
	r.CompetitorPriceFeedback = checkOutcomeText(errs, "competitor_price_feedback", form.CompetitorPriceFeedback, models.MaxOutcomeText)
	r.Normalize()
	return r, errs
}

// copyOutcomeEditable copies the editable fields of src onto dst (PUT's
// full replace; entity, result, deal_value and reviewed_by stay).
func copyOutcomeEditable(dst *models.OutcomeReview, src models.OutcomeReview) {
	dst.PrimaryReason = src.PrimaryReason
	dst.OtherReasons = src.OtherReasons
	dst.DecisionDate = src.DecisionDate
	dst.Summary = src.Summary
	dst.Factors = src.Factors
	dst.CompetitorName = src.CompetitorName
	dst.CompetitorSelected = src.CompetitorSelected
	dst.CompetitorAdvantage = src.CompetitorAdvantage
	dst.CompetitorPriceFeedback = src.CompetitorPriceFeedback
	dst.DecisionMaker = src.DecisionMaker
	dst.DecisionCriteria = src.DecisionCriteria
	dst.CustomerFeedback = src.CustomerFeedback
	dst.CustomerConcerns = src.CustomerConcerns
	dst.WentWell = src.WentWell
	dst.Improvements = src.Improvements
	dst.Recommendation = src.Recommendation
}

// outcomeParent is the Deal or Lead a review/note belongs to.
type outcomeParent struct {
	EntityType string
	ID         uint
	AssignedTo *uint
	// State is the review result the record's current state stands for
	// ("won"/"lost", "qualified"/"disqualified"), "" while it's open.
	State string
	Deal  *models.Deal
	Lead  *models.Lead
}

// dealOutcomeState is the review result a Deal's status stands for.
func dealOutcomeState(status models.DealStatus) string {
	switch status {
	case models.DealStatusWon:
		return models.OutcomeResultWon
	case models.DealStatusLost:
		return models.OutcomeResultLost
	}
	return ""
}

// leadOutcomeState is the review result a Lead status stands for: the
// Qualified-flagged or Disqualified-flagged lead stage.
func leadOutcomeState(db *gorm.DB, status models.LeadStatus) string {
	switch status {
	case utils.QualifiedLeadStage(db):
		return models.OutcomeResultQualified
	case utils.DisqualifiedLeadStage(db):
		return models.OutcomeResultDisqualified
	}
	return ""
}

// loadOutcomeParent loads a live (not soft-deleted) Deal or Lead; a missing
// one is gorm.ErrRecordNotFound.
func loadOutcomeParent(db *gorm.DB, entityType string, id interface{}) (*outcomeParent, error) {
	switch entityType {
	case models.OutcomeEntityDeal:
		var deal models.Deal
		if err := db.First(&deal, id).Error; err != nil {
			return nil, err
		}
		return &outcomeParent{EntityType: entityType, ID: deal.ID, AssignedTo: deal.AssignedTo,
			State: dealOutcomeState(deal.Status), Deal: &deal}, nil
	case models.OutcomeEntityLead:
		var lead models.Lead
		if err := db.First(&lead, id).Error; err != nil {
			return nil, err
		}
		return &outcomeParent{EntityType: entityType, ID: lead.ID, AssignedTo: lead.AssignedTo,
			State: leadOutcomeState(db, lead.Status), Lead: &lead}, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func outcomeNotFoundMsg(entityType string) string {
	if entityType == models.OutcomeEntityLead {
		return "Lead not found"
	}
	return "Deal not found"
}

// parentFromParam loads the :id parent, writing the 404 itself.
func (h *OutcomeHandler) parentFromParam(c *fiber.Ctx, entityType string) (*outcomeParent, bool) {
	parent, err := loadOutcomeParent(h.DB, entityType, c.Params("id"))
	if err != nil {
		_ = utils.NotFound(c, outcomeNotFoundMsg(entityType))
		return nil, false
	}
	return parent, true
}

// createOutcomeReview inserts review for parent inside tx, with the
// outcome_reviewed audit row, and re-syncs the parent's coarse reason
// (syncOutcomeReason) — the review is the newest one by construction.
func createOutcomeReview(tx *gorm.DB, parent *outcomeParent, review *models.OutcomeReview, actorID uint) error {
	review.EntityType = parent.EntityType
	review.EntityID = parent.ID
	review.ReviewedBy = actorID
	review.UpdatedBy = actorID
	review.DealValue = nil
	if parent.Deal != nil {
		v := parent.Deal.Value
		review.DealValue = &v
	}
	if err := tx.Create(review).Error; err != nil {
		return err
	}
	return utils.WriteAuditLog(tx, parent.EntityType, parent.ID, outcomeAuditAction, nil,
		models.JSONMap{"outcome_review_id": review.ID, "result": review.Result, "primary_reason": review.PrimaryReason}, actorID)
}

// syncOutcomeReason copies a review's primary reason onto its parent when
// it is the parent's newest review and matches the parent's state: a lost
// Deal's lost_reason (via models.LostReasonForOutcome), a disqualified
// Lead's disqualified_reason. Column-only writes, so nothing else on the
// record is touched.
func syncOutcomeReason(tx *gorm.DB, parent *outcomeParent, review *models.OutcomeReview) error {
	if review.Result != parent.State {
		return nil
	}
	switch review.Result {
	case models.OutcomeResultLost, models.OutcomeResultDisqualified:
	default:
		return nil
	}
	var newest models.OutcomeReview
	if err := tx.Where("entity_type = ? AND entity_id = ?", parent.EntityType, parent.ID).
		Order("created_at DESC, id DESC").First(&newest).Error; err != nil {
		return err
	}
	if newest.ID != review.ID {
		return nil
	}
	now := time.Now()
	if review.Result == models.OutcomeResultLost {
		lr := models.LostReasonForOutcome(review.PrimaryReason)
		if parent.Deal != nil {
			parent.Deal.LostReason = &lr
		}
		return tx.Model(&models.Deal{}).Where("id = ?", parent.ID).
			UpdateColumns(map[string]interface{}{"lost_reason": lr, "updated_at": now}).Error
	}
	reason := review.PrimaryReason
	if parent.Lead != nil {
		parent.Lead.DisqualifiedReason = &reason
	}
	return tx.Model(&models.Lead{}).Where("id = ?", parent.ID).
		UpdateColumns(map[string]interface{}{"disqualified_reason": reason, "updated_at": now}).Error
}

// validateOutcomeResult checks a POSTed result: required, one of the
// entity's results, and the outcome the record currently has.
func validateOutcomeResult(c *fiber.Ctx, parent *outcomeParent, result string) bool {
	if result == "" {
		_ = utils.ValidationError(c, "result is required", map[string][]string{"result": {"required"}})
		return false
	}
	if !models.InOutcomeList(models.OutcomeResultsFor(parent.EntityType), result) || result != parent.State {
		_ = utils.ValidationError(c, "result must be the record's current outcome", map[string][]string{"result": {"invalid"}})
		return false
	}
	return true
}

// ListDealReviews godoc
// @Summary List a Deal's outcome reviews (Sales pipeline roles)
// @Description Newest first (created_at DESC, id DESC). The UI shows the newest whose result matches the Deal's status.
// @Tags deals
// @Security BearerAuth
// @Produce json
// @Param id path int true "Deal ID"
// @Success 200 {array} models.OutcomeReview
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Router /deals/{id}/outcome-reviews [get]
func (h *OutcomeHandler) ListDealReviews(c *fiber.Ctx) error {
	return h.listReviews(c, models.OutcomeEntityDeal)
}

// ListLeadReviews godoc
// @Summary List a Lead's outcome reviews (Sales pipeline roles)
// @Description Newest first (created_at DESC, id DESC).
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {array} models.OutcomeReview
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/outcome-reviews [get]
func (h *OutcomeHandler) ListLeadReviews(c *fiber.Ctx) error {
	return h.listReviews(c, models.OutcomeEntityLead)
}

func (h *OutcomeHandler) listReviews(c *fiber.Ctx, entityType string) error {
	parent, ok := h.parentFromParam(c, entityType)
	if !ok {
		return nil
	}
	reviews := []models.OutcomeReview{}
	if err := h.DB.Where("entity_type = ? AND entity_id = ?", entityType, parent.ID).
		Order("created_at DESC, id DESC").Find(&reviews).Error; err != nil {
		return utils.Internal(c, "Failed to list outcome reviews")
	}
	return utils.OK(c, reviews)
}

// CreateDealReview godoc
// @Summary Review a closed Deal's outcome (Sales pipeline roles)
// @Description result must be the Deal's current status (won/lost). primary_reason/other_reasons come from the result's reason list (GET /meta/rules outcomes.reasons); other_reasons ≤5, unique, never the primary. decision_date YYYY-MM-DD, not in the future. summary required (≤2000). competitor_name required for a competitor lost reason. deal_value is the Deal's value now (server-set). On a lost Deal the newest review's primary_reason also sets lost_reason (outcomes.lost_reason_map). Writes an outcome_reviewed audit row. Owner (Sales Rep, own or unassigned) or Admin/Sales Manager.
// @Tags deals
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Deal ID"
// @Param body body outcomeReviewForm true "Review"
// @Success 201 {object} models.OutcomeReview
// @Failure 403 {object} map[string]interface{} "Not authorized to review this deal"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Validation error (fields keyed by JSON field name)"
// @Router /deals/{id}/outcome-reviews [post]
func (h *OutcomeHandler) CreateDealReview(c *fiber.Ctx) error {
	return h.createReview(c, models.OutcomeEntityDeal)
}

// CreateLeadReview godoc
// @Summary Review a Lead's qualification outcome (Sales pipeline roles)
// @Description result must match the Lead's status: qualified in the Qualified-flagged stage, disqualified in the Disqualified-flagged one. Disqualified reasons are the Lead disqualified_reason codes; on a disqualified Lead the newest review's primary_reason also sets disqualified_reason. Deal-only fields (factors, competitor_*, deal_value) are stored empty. Owner (Sales Rep, own or unassigned) or Admin/Sales Manager.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body outcomeReviewForm true "Review"
// @Success 201 {object} models.OutcomeReview
// @Failure 403 {object} map[string]interface{} "Not authorized to review this lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "Validation error (fields keyed by JSON field name)"
// @Router /leads/{id}/outcome-reviews [post]
func (h *OutcomeHandler) CreateLeadReview(c *fiber.Ctx) error {
	return h.createReview(c, models.OutcomeEntityLead)
}

func (h *OutcomeHandler) createReview(c *fiber.Ctx, entityType string) error {
	parent, ok := h.parentFromParam(c, entityType)
	if !ok {
		return nil
	}
	if !CanWrite(c, parent.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to review this "+entityType)
	}
	var form outcomeReviewForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	result := strings.TrimSpace(form.Result)
	if !validateOutcomeResult(c, parent, result) {
		return nil
	}
	review, errs := buildOutcomeReview(form, entityType, result, time.Now())
	if !errs.empty() {
		return utils.ValidationError(c, errs.message, errs.fields)
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := createOutcomeReview(tx, parent, &review, actorID); err != nil {
			return err
		}
		return syncOutcomeReason(tx, parent, &review)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save outcome review")
	}
	return utils.Created(c, review)
}

// UpdateReview godoc
// @Summary Edit an outcome review (Sales pipeline roles)
// @Description Full replace of the editable fields, same validation as create; result, entity, deal_value and reviewed_by stay (a sent result is ignored), updated_by is set. Permission is checked on the parent Deal/Lead. Editing the newest review of a lost Deal re-syncs its lost_reason; of a Lead still in the Disqualified stage, its disqualified_reason.
// @Tags deals
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Review ID"
// @Param body body outcomeReviewForm true "Review"
// @Success 200 {object} models.OutcomeReview
// @Failure 403 {object} map[string]interface{} "Not authorized to edit this review"
// @Failure 404 {object} map[string]interface{} "Review (or its Deal/Lead) not found"
// @Failure 422 {object} map[string]interface{} "Validation error (fields keyed by JSON field name)"
// @Router /outcome-reviews/{id} [put]
func (h *OutcomeHandler) UpdateReview(c *fiber.Ctx) error {
	var review models.OutcomeReview
	if err := utils.FindByID(c, h.DB, &review, "Outcome review not found"); err != nil {
		return nil
	}
	parent, err := loadOutcomeParent(h.DB, review.EntityType, review.EntityID)
	if err != nil {
		return utils.NotFound(c, outcomeNotFoundMsg(review.EntityType))
	}
	if !CanWrite(c, parent.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to edit this review")
	}
	var form outcomeReviewForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	next, errs := buildOutcomeReview(form, review.EntityType, review.Result, time.Now())
	if !errs.empty() {
		return utils.ValidationError(c, errs.message, errs.fields)
	}
	copyOutcomeEditable(&review, next)
	review.UpdatedBy = middleware.CurrentUserID(c)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&review).Error; err != nil {
			return err
		}
		return syncOutcomeReason(tx, parent, &review)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save outcome review")
	}
	return utils.OK(c, review)
}

// captureOutcomeReview is the optional outcome_review of a quick-move
// (PATCH /deals/:id/stage, PATCH /leads/:id/status): validated as a review
// with result (the outcome the move goes into); field errors come back
// prefixed "outcome_review.". Writes the 422 itself and returns ok=false.
func captureOutcomeReview(c *fiber.Ctx, form *outcomeReviewForm, entityType, result string) (*models.OutcomeReview, bool) {
	review, errs := buildOutcomeReview(*form, entityType, result, time.Now())
	if !errs.empty() {
		_ = utils.ValidationError(c, "outcome_review: "+errs.message, errs.prefixed("outcome_review."))
		return nil, false
	}
	return &review, true
}

// ── Notes ──────────────────────────────────────────────────────────

type outcomeNoteForm struct {
	NoteDate  string   `json:"note_date"`
	NoteTypes []string `json:"note_types"`
	Content   string   `json:"content"`
}

// buildOutcomeNote validates a note body.
func buildOutcomeNote(form outcomeNoteForm, now time.Time) (models.OutcomeNote, *outcomeErrors) {
	errs := &outcomeErrors{}
	n := models.OutcomeNote{}
	n.NoteDate = parseOutcomeDate(errs, "note_date", form.NoteDate, now)
	// note_types is optional (a note can be tagged later); each tag must be
	// known and appear once.
	n.NoteTypes = pq.StringArray{}
	seen := map[string]bool{}
	for _, raw := range form.NoteTypes {
		tag := strings.TrimSpace(raw)
		switch {
		case !models.InOutcomeList(models.OutcomeNoteTypes, tag):
			errs.add("note_types", "invalid", "note_types has an unknown note type")
		case seen[tag]:
			errs.add("note_types", "duplicate", "note_types lists a type twice")
		default:
			seen[tag] = true
			n.NoteTypes = append(n.NoteTypes, tag)
		}
	}
	// content is rich text: sanitized HTML (or legacy plain text), limited by
	// its plain-text rendering.
	content, problem := utils.CleanRichText(strings.TrimSpace(form.Content), models.MaxOutcomeText)
	switch problem {
	case utils.RichTextEmpty:
		errs.add("content", "required", "content is required")
	case utils.RichTextTooLong:
		errs.add("content", "too_long", fmt.Sprintf("content is at most %d characters", models.MaxOutcomeText))
	}
	n.Content = content
	return n, errs
}

// ListDealNotes godoc
// @Summary List a Deal's post-closure notes (Sales pipeline roles)
// @Description Newest first (note_date DESC, id DESC).
// @Tags deals
// @Security BearerAuth
// @Produce json
// @Param id path int true "Deal ID"
// @Success 200 {array} models.OutcomeNote
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Router /deals/{id}/outcome-notes [get]
func (h *OutcomeHandler) ListDealNotes(c *fiber.Ctx) error {
	return h.listNotes(c, models.OutcomeEntityDeal)
}

// ListLeadNotes godoc
// @Summary List a Lead's post-closure notes (Sales pipeline roles)
// @Description Newest first (note_date DESC, id DESC).
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {array} models.OutcomeNote
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/outcome-notes [get]
func (h *OutcomeHandler) ListLeadNotes(c *fiber.Ctx) error {
	return h.listNotes(c, models.OutcomeEntityLead)
}

func (h *OutcomeHandler) listNotes(c *fiber.Ctx, entityType string) error {
	parent, ok := h.parentFromParam(c, entityType)
	if !ok {
		return nil
	}
	notes := []models.OutcomeNote{}
	if err := h.DB.Where("entity_type = ? AND entity_id = ?", entityType, parent.ID).
		Order("note_date DESC, id DESC").Find(&notes).Error; err != nil {
		return utils.Internal(c, "Failed to list outcome notes")
	}
	return utils.OK(c, notes)
}

// CreateDealNote godoc
// @Summary Add a post-closure note to a Deal (Sales pipeline roles)
// @Description note_date YYYY-MM-DD (not in the future), note_types (optional, zero or more unique tags) from GET /meta/rules outcomes.note_types, content 1..2000. Owner (Sales Rep, own or unassigned) or Admin/Sales Manager.
// @Tags deals
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Deal ID"
// @Param body body outcomeNoteForm true "Note"
// @Success 201 {object} models.OutcomeNote
// @Failure 403 {object} map[string]interface{} "Not authorized"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /deals/{id}/outcome-notes [post]
func (h *OutcomeHandler) CreateDealNote(c *fiber.Ctx) error {
	return h.createNote(c, models.OutcomeEntityDeal)
}

// CreateLeadNote godoc
// @Summary Add a post-closure note to a Lead (Sales pipeline roles)
// @Description Same rules as the Deal's.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body outcomeNoteForm true "Note"
// @Success 201 {object} models.OutcomeNote
// @Failure 403 {object} map[string]interface{} "Not authorized"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /leads/{id}/outcome-notes [post]
func (h *OutcomeHandler) CreateLeadNote(c *fiber.Ctx) error {
	return h.createNote(c, models.OutcomeEntityLead)
}

func (h *OutcomeHandler) createNote(c *fiber.Ctx, entityType string) error {
	parent, ok := h.parentFromParam(c, entityType)
	if !ok {
		return nil
	}
	if !CanWrite(c, parent.AssignedTo) {
		return utils.Forbidden(c, "Not authorized to add a note to this "+entityType)
	}
	var form outcomeNoteForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	note, errs := buildOutcomeNote(form, time.Now())
	if !errs.empty() {
		return utils.ValidationError(c, errs.message, errs.fields)
	}
	note.EntityType = parent.EntityType
	note.EntityID = parent.ID
	note.CreatedBy = middleware.CurrentUserID(c)
	if err := h.DB.Create(&note).Error; err != nil {
		return utils.Internal(c, "Failed to save outcome note")
	}
	return utils.Created(c, note)
}

// noteForWrite loads the :id note for an edit/delete: 404 when it (or its
// parent) is gone, 403 unless the caller wrote it or is a manager.
func (h *OutcomeHandler) noteForWrite(c *fiber.Ctx) (*models.OutcomeNote, bool) {
	var note models.OutcomeNote
	if err := utils.FindByID(c, h.DB, &note, "Outcome note not found"); err != nil {
		return nil, false
	}
	if _, err := loadOutcomeParent(h.DB, note.EntityType, note.EntityID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			_ = utils.NotFound(c, outcomeNotFoundMsg(note.EntityType))
		} else {
			_ = utils.Internal(c, "Failed to load the note's record")
		}
		return nil, false
	}
	if !CanWrite(c, &note.CreatedBy) {
		_ = utils.Forbidden(c, "Not authorized to change this note")
		return nil, false
	}
	return &note, true
}

// UpdateNote godoc
// @Summary Edit a post-closure note (its author or Admin/Sales Manager)
// @Description Full replace of note_date, note_types and content; same validation as create.
// @Tags deals
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Note ID"
// @Param body body outcomeNoteForm true "Note"
// @Success 200 {object} models.OutcomeNote
// @Failure 403 {object} map[string]interface{} "Not the author"
// @Failure 404 {object} map[string]interface{} "Note (or its Deal/Lead) not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /outcome-notes/{id} [put]
func (h *OutcomeHandler) UpdateNote(c *fiber.Ctx) error {
	note, ok := h.noteForWrite(c)
	if !ok {
		return nil
	}
	var form outcomeNoteForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	next, errs := buildOutcomeNote(form, time.Now())
	if !errs.empty() {
		return utils.ValidationError(c, errs.message, errs.fields)
	}
	note.NoteDate, note.NoteTypes, note.Content = next.NoteDate, next.NoteTypes, next.Content
	if err := h.DB.Save(note).Error; err != nil {
		return utils.Internal(c, "Failed to save outcome note")
	}
	return utils.OK(c, note)
}

// DeleteNote godoc
// @Summary Delete a post-closure note (its author or Admin/Sales Manager)
// @Description Hard delete.
// @Tags deals
// @Security BearerAuth
// @Param id path int true "Note ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not the author"
// @Failure 404 {object} map[string]interface{} "Note (or its Deal/Lead) not found"
// @Router /outcome-notes/{id} [delete]
func (h *OutcomeHandler) DeleteNote(c *fiber.Ctx) error {
	note, ok := h.noteForWrite(c)
	if !ok {
		return nil
	}
	if err := h.DB.Delete(note).Error; err != nil {
		return utils.Internal(c, "Failed to delete outcome note")
	}
	return utils.NoContent(c)
}
