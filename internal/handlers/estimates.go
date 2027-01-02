package handlers

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// maxDayMoney caps a day rate or cost.
const maxDayMoney = 10_000_000

// EstimateHandler serves the rate card and each Deal's man-day estimate
// (api-system-spec.md §7.11). Totals are worked out by the frontend.
type EstimateHandler struct {
	DB *gorm.DB
}

func NewEstimateHandler(db *gorm.DB) *EstimateHandler {
	return &EstimateHandler{DB: db}
}

// estimateRoleForm documents the rate card body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type estimateRoleForm struct {
	Name     string   `json:"name"`
	DayRate  float64  `json:"day_rate"`
	DayCost  *float64 `json:"day_cost"`
	IsActive bool     `json:"is_active"`
}

// ListRoles godoc
// @Summary The rate card (Sales roles)
// @Description Every role with its day rate, active or not, by name. day_cost (what a day costs the company) is null for anyone but Admin/Sales Manager. api-system-spec.md §7.11.
// @Tags estimates
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.EstimateRole
// @Router /estimate-roles [get]
func (h *EstimateHandler) ListRoles(c *fiber.Ctx) error {
	roles := []models.EstimateRole{}
	if err := h.DB.Order("LOWER(name), id").Find(&roles).Error; err != nil {
		return utils.Internal(c, "Failed to list the rate card")
	}
	if !middleware.IsManager(c) {
		for i := range roles {
			roles[i].DayCost = nil
		}
	}
	return utils.OK(c, roles)
}

// CreateRole godoc
// @Summary Add a role to the rate card (Admin)
// @Description name and day_rate are required; is_active defaults to true; day_cost is optional (null = not known, and estimates then show no margin).
// @Tags estimates
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body estimateRoleForm true "Role"
// @Success 201 {object} models.EstimateRole
// @Failure 409 {object} map[string]interface{} "Name already in use"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /estimate-roles [post]
func (h *EstimateHandler) CreateRole(c *fiber.Ctx) error {
	return h.saveRole(c, &models.EstimateRole{IsActive: true}, true)
}

// PatchRole godoc
// @Summary Edit a rate card role (Admin)
// @Description Only the keys sent change. Saved estimates keep the rates they were made with until someone updates them. There is no delete: send is_active false.
// @Tags estimates
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Role ID"
// @Param body body estimateRoleForm true "Fields to change"
// @Success 200 {object} models.EstimateRole
// @Failure 404 {object} map[string]interface{} "Role not found"
// @Failure 409 {object} map[string]interface{} "Name already in use"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /estimate-roles/{id} [patch]
func (h *EstimateHandler) PatchRole(c *fiber.Ctx) error {
	var role models.EstimateRole
	if err := utils.FindByID(c, h.DB, &role, "Role not found"); err != nil {
		return nil
	}
	return h.saveRole(c, &role, false)
}

func (h *EstimateHandler) saveRole(c *fiber.Ctx, role *models.EstimateRole, create bool) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	action, before := "updated", snapshotOf(role)
	if create {
		action, before = "created", nil
	}
	r := newFieldReader(keys, create)
	r.text("name", models.EstimateRoleMaxName, true, &role.Name)
	r.amount("day_rate", maxDayMoney, true, &role.DayRate)
	if raw, sent := keys["day_cost"]; sent {
		if isJSONNull(raw) {
			role.DayCost = nil
		} else {
			var cost float64
			r.amount("day_cost", maxDayMoney, false, &cost)
			role.DayCost = &cost
		}
	}
	r.flag("is_active", &role.IsActive)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('estimate_role_name'))").Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&models.EstimateRole{}).
			Where("LOWER(name) = LOWER(?) AND id <> ?", role.Name, role.ID).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			_ = utils.Conflict(c, "Role name already in use")
			return utils.ErrHandled
		}
		if err := tx.Save(role).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "estimate_role", role.ID, action, before, snapshotOf(role), actorID)
	})
	if err != nil {
		return handledOr(c, err, "Failed to save the role")
	}
	if create {
		return utils.Created(c, role)
	}
	return utils.OK(c, role)
}

// estimateForm is the whole estimate: PUT replaces it.
type estimateForm struct {
	Modules       []models.EstimateModule `json:"modules"`
	BufferPercent float64                 `json:"buffer_percent"`
	// RefreshRates takes every role's rate from the rate card again.
	RefreshRates bool `json:"refresh_rates"`
}

// clean trims the form and returns its 422 field codes.
func (f *estimateForm) clean() map[string][]string {
	fields := map[string][]string{}
	if f.BufferPercent < 0 || f.BufferPercent > models.EstimateMaxBuffer {
		fields["buffer_percent"] = []string{"invalid"}
	}
	if len(f.Modules) > models.EstimateMaxModules {
		fields["modules"] = []string{"too_many"}
	}
	for i := range f.Modules {
		m := &f.Modules[i]
		m.Name, m.Notes = strings.TrimSpace(m.Name), strings.TrimSpace(m.Notes)
		switch {
		case m.Name == "":
			fields["modules"] = []string{"name_required"}
		case utf8.RuneCountInString(m.Name) > models.EstimateMaxName, utf8.RuneCountInString(m.Notes) > models.EstimateMaxNotes:
			fields["modules"] = []string{"too_long"}
		case len(m.Efforts) > models.EstimateMaxEfforts:
			fields["modules"] = []string{"too_many"}
		}
		if m.Efforts == nil {
			m.Efforts = []models.EstimateEffort{}
		}
		seen := map[uint]bool{}
		for _, e := range m.Efforts {
			if e.Days <= 0 || e.Days > models.EstimateMaxDays || seen[e.RoleID] {
				fields["modules"] = []string{"invalid_days"}
			}
			seen[e.RoleID] = true
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// ratesFor is the rate snapshot for the roles the modules use: the rate the
// estimate already had, else (or on refresh) the rate card's. ok is false
// when a role is neither.
func ratesFor(tx *gorm.DB, modules []models.EstimateModule, had models.EstimateRates, refresh bool) (rates models.EstimateRates, ok bool, err error) {
	var card []models.EstimateRole
	if err := tx.Find(&card).Error; err != nil {
		return nil, false, err
	}
	kept := make(map[uint]models.EstimateRate, len(had))
	for _, r := range had {
		kept[r.RoleID] = r
	}
	current := make(map[uint]models.EstimateRate, len(card))
	for _, r := range card {
		current[r.ID] = models.EstimateRate{RoleID: r.ID, Name: r.Name, DayRate: r.DayRate, DayCost: r.DayCost}
	}
	rates = models.EstimateRates{}
	done := map[uint]bool{}
	for _, m := range modules {
		for _, e := range m.Efforts {
			if done[e.RoleID] {
				continue
			}
			done[e.RoleID] = true
			rate, isKept := kept[e.RoleID]
			now, onCard := current[e.RoleID]
			if onCard && (!isKept || refresh) {
				rate = now
			} else if !isKept {
				return nil, false, nil
			}
			rates = append(rates, rate)
		}
	}
	return rates, true, nil
}

// forCaller hides what a day costs from anyone but a manager.
func estimateForCaller(c *fiber.Ctx, e *models.Estimate) *models.Estimate {
	if middleware.IsManager(c) {
		return e
	}
	out := *e
	out.Rates = make(models.EstimateRates, len(e.Rates))
	for i, r := range e.Rates {
		r.DayCost = nil
		out.Rates[i] = r
	}
	return &out
}

// Get godoc
// @Summary A Deal's estimate (Sales roles)
// @Description The estimate, or null when there is none. rates are the day rates it was made with; their day_cost is null for anyone but Admin/Sales Manager. api-system-spec.md §7.11.
// @Tags estimates
// @Security BearerAuth
// @Produce json
// @Param id path int true "Deal ID"
// @Success 200 {object} models.Estimate
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Router /deals/{id}/estimate [get]
func (h *EstimateHandler) Get(c *fiber.Ctx) error {
	var deal models.Deal
	if err := utils.FindByID(c, h.DB, &deal, "Deal not found"); err != nil {
		return nil
	}
	var rows []models.Estimate
	if err := h.DB.Where("deal_id = ?", deal.ID).Limit(1).Find(&rows).Error; err != nil {
		return utils.Internal(c, "Failed to load the estimate")
	}
	if len(rows) == 0 {
		return utils.OK(c, nil)
	}
	return utils.OK(c, estimateForCaller(c, &rows[0]))
}

// Save godoc
// @Summary Save a Deal's estimate (Sales roles)
// @Description Replaces the whole estimate. A role already in it keeps the rate it had, a new one takes the rate card's; refresh_rates: true takes every rate from the rate card again. days must be over 0 and a role may appear once per module. Only the Deal's owner, or anyone when it has none, or a manager.
// @Tags estimates
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Deal ID"
// @Param body body estimateForm true "Estimate"
// @Success 200 {object} models.Estimate
// @Failure 403 {object} map[string]interface{} "Not your Deal"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /deals/{id}/estimate [put]
func (h *EstimateHandler) Save(c *fiber.Ctx) error {
	deal, err := dealForSubResource(c, h.DB, c.Params("id"))
	if err != nil {
		return respondFindErr(c, err, "Deal not found")
	}
	var form estimateForm
	if err := json.Unmarshal(c.Body(), &form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := form.clean(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	actorID := middleware.CurrentUserID(c)
	var estimate models.Estimate
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockDeal(tx, deal.ID); err != nil {
			return err
		}
		if err := tx.Where("deal_id = ?", deal.ID).Limit(1).Find(&estimate).Error; err != nil {
			return err
		}
		action, before := "updated", estimateAudit(&estimate)
		if estimate.ID == 0 {
			action, before = "created", nil
		}
		rates, ok, err := ratesFor(tx, form.Modules, estimate.Rates, form.RefreshRates)
		if err != nil {
			return err
		}
		if !ok {
			_ = utils.ValidationError(c, "A role is not on the rate card", map[string][]string{"modules": {"unknown_role"}})
			return utils.ErrHandled
		}
		estimate.DealID, estimate.Modules, estimate.Rates = deal.ID, form.Modules, rates
		estimate.BufferPercent, estimate.UpdatedBy = form.BufferPercent, &actorID
		if err := tx.Save(&estimate).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "estimate", estimate.ID, action, before, estimateAudit(&estimate), actorID)
	})
	if err != nil {
		return handledOr(c, err, "Failed to save the estimate")
	}
	return utils.OK(c, estimateForCaller(c, &estimate))
}

// estimateAudit is an Estimate's audit-log before/after, without costs.
func estimateAudit(e *models.Estimate) models.JSONMap {
	days := 0.0
	for _, m := range e.Modules {
		for _, effort := range m.Efforts {
			days += effort.Days
		}
	}
	return models.JSONMap{"deal_id": e.DealID, "modules": len(e.Modules), "days": days, "buffer_percent": e.BufferPercent}
}
