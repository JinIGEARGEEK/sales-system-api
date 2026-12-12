package handlers

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Partial updates (PATCH /leads|prospects|deals|companies|contacts|tasks/:id).
//
// A PUT handler overwrites every field its form maps, so a body that omits a
// field clears it. PATCH changes only the keys the body sends: patchViaPut
// loads the stored record, writes it out as that entity's full PUT body
// (only the keys the form accepts), lays the PATCH body's keys over it and
// runs the PUT handler on the result. So a PATCH goes through exactly the
// PUT's permission checks, validation, audit rows, side effects and
// response; an omitted key resends the stored value, which every PUT
// already treats as "unchanged" (no re-check of a retired option, no
// reassigned audit, no stage_entered_at stamp, a value synced from an
// Accepted quote passes). An explicit null reaches the PUT as null: a
// nullable field is cleared, a required one fails its usual 422.
//
// keepOnOmit lists keys left out of the stored-record base: the PUT already
// keeps their stored value when the key is absent (custom_fields merge by
// key, ad attribution, line_id, the Lead scoring inputs...), and some don't
// round-trip (Lead classification "sql" from a score band would read as a
// manual Sales Ready mark).
type patchSpec struct {
	notFound   string
	form       reflect.Type
	keepOnOmit []string
}

// patchViaPut runs put as a partial update of record (a pointer to the
// model). The body must be a JSON object (400 otherwise).
func patchViaPut(c *fiber.Ctx, db *gorm.DB, record interface{}, spec patchSpec, put fiber.Handler) error {
	if err := utils.FindByID(c, db, record, spec.notFound); err != nil {
		return nil
	}
	patch, ok := bodyKeys(c)
	if !ok || patch == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	stored, err := json.Marshal(record)
	if err != nil {
		return utils.Internal(c, "Failed to read the stored record")
	}
	var base bodyFields
	if err := json.Unmarshal(stored, &base); err != nil {
		return utils.Internal(c, "Failed to read the stored record")
	}
	skip := make(map[string]bool, len(spec.keepOnOmit))
	for _, k := range spec.keepOnOmit {
		skip[k] = true
	}
	merged := bodyFields{}
	for _, k := range formJSONKeys(spec.form) {
		if v, ok := base[k]; ok && !skip[k] {
			merged[k] = v
		}
	}
	for k, v := range patch {
		merged[k] = v
	}
	body, err := json.Marshal(merged)
	if err != nil {
		return utils.Internal(c, "Failed to build the update")
	}
	c.Request().Header.Del(fiber.HeaderContentEncoding)
	c.Request().Header.SetContentType(fiber.MIMEApplicationJSON)
	c.Request().SetBody(body)
	return put(c)
}

var formKeysCache sync.Map // reflect.Type -> []string

// formJSONKeys lists the top-level JSON keys a form struct decodes,
// including the fields of embedded (anonymous, untagged) structs.
func formJSONKeys(t reflect.Type) []string {
	if cached, ok := formKeysCache.Load(t); ok {
		return cached.([]string)
	}
	var keys []string
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if f.Anonymous && tag == "" && f.Type.Kind() == reflect.Struct {
				walk(f.Type)
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" || (!f.IsExported() && name == "") {
				continue
			}
			if name == "" {
				name = f.Name
			}
			keys = append(keys, name)
		}
	}
	walk(t)
	formKeysCache.Store(t, keys)
	return keys
}

// attributionKeys are the ad attribution keys: kept when omitted on update.
var attributionKeys = formJSONKeys(reflect.TypeOf(attributionForm{}))

func withAttributionKeys(keys ...string) []string {
	return append(keys, attributionKeys...)
}

// Patch godoc
// @Summary Partially update a lead (Sales pipeline roles)
// @Description Changes only the keys the JSON body sends; an omitted key keeps the stored value and an explicit null clears a nullable field. Same permission checks, validation (422 error.fields), audit entries and side effects as PUT /leads/{id}, which it runs on the stored record merged with the body: a status change stamps stage_entered_at, an assigned_to change writes a reassigned audit entry. api-system-spec.md §1.6.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body leadForm true "Any subset of the Lead fields"
// @Success 200 {object} models.Lead
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this lead"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Failure 422 {object} map[string]interface{} "Validation error (as PUT)"
// @Router /leads/{id} [patch]
func (h *LeadHandler) Patch(c *fiber.Ctx) error {
	var lead models.Lead
	return patchViaPut(c, h.DB, &lead, patchSpec{
		notFound: "Lead not found",
		form:     reflect.TypeOf(leadForm{}),
		keepOnOmit: withAttributionKeys("line_id", "classification", "disqualified_reason",
			"job_title", "is_decision_maker", "location", "budget_identified", "sales_ready"),
	}, h.Update)
}

// Patch godoc
// @Summary Partially update a potential customer (Admin/Marketing/Sales Manager/Sales Rep)
// @Description Changes only the keys the JSON body sends; an omitted key keeps the stored value and an explicit null clears a nullable field. Same permission checks, validation, audit entries and side effects as PUT /prospects/{id}, which it runs on the stored record merged with the body. api-system-spec.md §1.6.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Prospect ID"
// @Param body body prospectForm true "Any subset of the Prospect fields"
// @Success 200 {object} models.Prospect
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this potential customer"
// @Failure 404 {object} map[string]interface{} "Potential Customer not found"
// @Failure 422 {object} map[string]interface{} "Validation error (as PUT)"
// @Router /prospects/{id} [patch]
func (h *ProspectHandler) Patch(c *fiber.Ctx) error {
	var prospect models.Prospect
	return patchViaPut(c, h.DB, &prospect, patchSpec{
		notFound:   "Potential Customer not found",
		form:       reflect.TypeOf(prospectForm{}),
		keepOnOmit: withAttributionKeys("line_id"),
	}, h.Update)
}

// Patch godoc
// @Summary Partially update a deal (Admin/Sales Rep/Sales Manager)
// @Description Changes only the keys the JSON body sends; an omitted key keeps the stored value and an explicit null clears a nullable field; custom_fields merges by key as on PUT. Same permission checks, validation, audit entries and side effects as PUT /deals/{id}, which it runs on the stored record merged with the body: a stage change stamps stage_entered_at and writes stage_changed; leaving Won with money attached is 409 WON_DEAL_PROTECTED / REASON_REQUIRED (pass ?reason=); a value different from the stored one while value_quote_id is set is 422 fields.value ["synced_from_quote"]. api-system-spec.md §1.6.
// @Tags deals
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Deal ID"
// @Param body body dealForm true "Any subset of the Deal fields"
// @Param reason query string false "Required from a manager moving a Won Deal with money out of Won (max 500 chars)"
// @Success 200 {object} handlers.dealDetail
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this deal"
// @Failure 404 {object} map[string]interface{} "Deal not found"
// @Failure 409 {object} map[string]interface{} "Won Deal with money: WON_DEAL_PROTECTED (not a manager) or REASON_REQUIRED"
// @Failure 422 {object} map[string]interface{} "Validation error (as PUT), including fields.value synced_from_quote"
// @Router /deals/{id} [patch]
func (h *DealHandler) Patch(c *fiber.Ctx) error {
	var deal models.Deal
	return patchViaPut(c, h.DB, &deal, patchSpec{
		notFound:   "Deal not found",
		form:       reflect.TypeOf(dealForm{}),
		keepOnOmit: withAttributionKeys("custom_fields"),
	}, h.Update)
}

// Patch godoc
// @Summary Partially update a company
// @Description Changes only the keys the JSON body sends; an omitted key keeps the stored value and an explicit null clears a nullable field; custom_fields merges by key as on PUT. Same validation (422/409) and side effects as PUT /companies/{id}, which it runs on the stored record merged with the body. registry is server-written and ignored. api-system-spec.md §1.6.
// @Tags companies
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Company ID"
// @Param body body companyForm true "Any subset of the Company fields"
// @Success 200 {object} models.Company
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 404 {object} map[string]interface{} "Company not found"
// @Failure 409 {object} map[string]interface{} "Another Company has this website's domain, or (when changed) this tax_id + branch_code"
// @Failure 422 {object} map[string]interface{} "Validation error (as PUT)"
// @Router /companies/{id} [patch]
func (h *CompanyHandler) Patch(c *fiber.Ctx) error {
	var company models.Company
	return patchViaPut(c, h.DB, &company, patchSpec{
		notFound:   "Company not found",
		form:       reflect.TypeOf(companyForm{}),
		keepOnOmit: []string{"custom_fields", "branch_code", "postal_code", "business_category", "province"},
	}, h.Update)
}

// Patch godoc
// @Summary Partially update a contact
// @Description Changes only the keys the JSON body sends; an omitted key keeps the stored value and an explicit null clears a nullable field; custom_fields merges by key as on PUT. Same validation and side effects as PUT /contacts/{id} (is_primary true clears it on the Company's other Contacts), which it runs on the stored record merged with the body. api-system-spec.md §1.6.
// @Tags contacts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Contact ID"
// @Param body body contactForm true "Any subset of the Contact fields"
// @Success 200 {object} models.Contact
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Failure 422 {object} map[string]interface{} "Validation error (as PUT)"
// @Router /contacts/{id} [patch]
func (h *ContactHandler) Patch(c *fiber.Ctx) error {
	var contact models.Contact
	return patchViaPut(c, h.DB, &contact, patchSpec{
		notFound:   "Contact not found",
		form:       reflect.TypeOf(contactForm{}),
		keepOnOmit: []string{"custom_fields", "line_id"},
	}, h.Update)
}

// Patch godoc
// @Summary Partially update a task
// @Description Edits title, description, due_date, priority and assigned_to; only the keys the JSON body sends change (an omitted key keeps the stored value, assigned_to null unassigns). related_type/related_id stay fixed and status changes go through PATCH /tasks/{id}/toggle. Only the assignee (or a manager) may edit; a changed assigned_to must be an active user in models.TaskAssigneeRoles (422) and writes a reassigned audit entry; a new due_date re-arms the due and overdue reminders. api-system-spec.md §1.6.
// @Tags tasks
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Task ID"
// @Param body body taskUpdateForm true "Any subset of the Task fields"
// @Success 200 {object} models.Task
// @Failure 400 {object} map[string]interface{} "Body is not a JSON object"
// @Failure 403 {object} map[string]interface{} "Not authorized to update this task"
// @Failure 404 {object} map[string]interface{} "Task not found"
// @Failure 422 {object} map[string]interface{} "title blank, invalid priority, or an invalid assigned_to"
// @Router /tasks/{id} [patch]
func (h *TaskHandler) Patch(c *fiber.Ctx) error {
	var task models.Task
	return patchViaPut(c, h.DB, &task, patchSpec{
		notFound: "Task not found",
		form:     reflect.TypeOf(taskUpdateForm{}),
	}, h.replace)
}
