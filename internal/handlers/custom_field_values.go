package handlers

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// custom_field_values.go — a Deal/Company/Contact's custom_fields on its
// Create and Update (FR-CRM-081).
//
// PUT semantics (the records' PUTs are otherwise full replacements):
//   - custom_fields omitted from the body keeps every stored value and skips
//     validation, so a client that doesn't know about custom fields (an older
//     form, a Kanban drag through the full PUT, an integration) never wipes
//     or trips over them.
//   - custom_fields present is a merge by key: each key sent replaces that
//     value (null or "" clears it); keys not sent keep their stored values.
//     There is no way to clear every value at once other than sending each
//     key as null.
//   - Validation then runs on the merged result: every sent value is checked
//     against its definition (type, select option, length), a key with no
//     definition is fields["custom_fields.<key>"] ["unknown_field"], and
//     every active required definition must have a value ("required").
//     A sent value equal to the stored one isn't re-validated (like an
//     unchanged channel on a Deal), so an option removed from a select or a
//     deactivated definition doesn't block saving a record that still holds
//     it; a *changed* value for a deactivated definition is
//     ["inactive_field"].
//
// On Create an omitted custom_fields is {}, and required definitions are
// enforced. Open API (API key) requests skip the required check, on Create
// and Update: an integration can't know which fields an Admin has made
// required since it was written. Lead Convert takes an optional
// deal.custom_fields, type-checked but with no required check
// (convertDealCustomFields).

const (
	maxCustomTextLen     = 500
	maxCustomLongTextLen = 5000
)

// customFieldDefs loads entity's definitions (active and inactive), keyed by
// key, plus the active ones in display order.
func customFieldDefs(db *gorm.DB, entity models.CustomFieldEntity) (map[string]models.CustomFieldDefinition, []models.CustomFieldDefinition, error) {
	var defs []models.CustomFieldDefinition
	if err := db.Where("entity = ?", entity).Order("sort_order ASC, id ASC").Find(&defs).Error; err != nil {
		return nil, nil, err
	}
	byKey := make(map[string]models.CustomFieldDefinition, len(defs))
	active := make([]models.CustomFieldDefinition, 0, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
		if d.IsActive {
			active = append(active, d)
		}
	}
	return byKey, active, nil
}

// normalizeCustomValue converts a decoded JSON value to what def stores.
// empty is true for null/"" (clear the value); code is the field-error code
// when the value doesn't fit def.
func normalizeCustomValue(def models.CustomFieldDefinition, v interface{}) (out interface{}, empty bool, code string) {
	if v == nil {
		return nil, true, ""
	}
	switch def.Type {
	case models.CustomFieldTypeText, models.CustomFieldTypeLongText:
		s, ok := v.(string)
		if !ok {
			return nil, false, "invalid"
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, true, ""
		}
		limit := maxCustomTextLen
		if def.Type == models.CustomFieldTypeLongText {
			limit = maxCustomLongTextLen
		}
		if utf8.RuneCountInString(s) > limit {
			return nil, false, "too_long"
		}
		return s, false, ""
	case models.CustomFieldTypeNumber:
		switch n := v.(type) {
		case float64:
			return n, false, ""
		case string:
			// Accept a numeric string too (an HTML number input's value).
			n2 := strings.TrimSpace(n)
			if n2 == "" {
				return nil, true, ""
			}
			f, err := strconv.ParseFloat(n2, 64)
			if err != nil {
				return nil, false, "invalid"
			}
			return f, false, ""
		}
		return nil, false, "invalid"
	case models.CustomFieldTypeDate:
		s, ok := v.(string)
		if !ok {
			return nil, false, "invalid"
		}
		if s = strings.TrimSpace(s); s == "" {
			return nil, true, ""
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, false, "invalid"
		}
		return s, false, ""
	case models.CustomFieldTypeSelect:
		s, ok := v.(string)
		if !ok {
			return nil, false, "invalid"
		}
		if s = strings.TrimSpace(s); s == "" {
			return nil, true, ""
		}
		for _, o := range def.Options {
			if o == s {
				return s, false, ""
			}
		}
		return nil, false, "not_an_option"
	case models.CustomFieldTypeCheckbox:
		b, ok := v.(bool)
		if !ok {
			return nil, false, "invalid"
		}
		return b, false, ""
	}
	return nil, false, "invalid"
}

// resolveCustomFields applies the body's custom_fields to stored (see the
// file doc for the rules) and returns the values to save. creating is true
// on a Create (stored is nil then). On a validation failure it writes the
// 422 and returns utils.ErrHandled; on a DB failure a 500 and ErrHandled.
func resolveCustomFields(c *fiber.Ctx, db *gorm.DB, entity models.CustomFieldEntity, stored models.CustomFieldValues, creating bool) (models.CustomFieldValues, error) {
	keys, _ := bodyKeys(c)
	raw, sent := keys["custom_fields"]
	_, viaAPIKey := middleware.CurrentAPIKeyID(c)
	return applyCustomFields(c, db, entity, stored, raw, sent, creating, !viaAPIKey)
}

// convertDealCustomFields is resolveCustomFields for Lead Convert's nested
// deal.custom_fields. Required definitions aren't enforced there: the
// Kanban drag-to-convert has no form to fill them in, and the Deal page asks
// for them on its first full save.
func convertDealCustomFields(c *fiber.Ctx, db *gorm.DB) (models.CustomFieldValues, error) {
	var raw json.RawMessage
	sent := false
	if keys, ok := bodyKeys(c); ok && keys.has("deal") {
		var deal bodyFields
		if json.Unmarshal(keys["deal"], &deal) == nil {
			raw, sent = deal["custom_fields"]
		}
	}
	return applyCustomFields(c, db, models.CustomFieldEntityDeal, nil, raw, sent, true, false)
}

// applyCustomFields is the shared rule set; raw/sent are the custom_fields
// value and whether its key was in the body.
func applyCustomFields(c *fiber.Ctx, db *gorm.DB, entity models.CustomFieldEntity, stored models.CustomFieldValues,
	raw json.RawMessage, sent, creating, enforceRequired bool) (models.CustomFieldValues, error) {
	out := stored.Clone()
	if !sent && !creating {
		return out, nil
	}
	incoming := map[string]interface{}{}
	if sent && string(raw) != "null" {
		if err := json.Unmarshal(raw, &incoming); err != nil {
			_ = utils.ValidationError(c, "custom_fields must be an object", map[string][]string{"custom_fields": {"invalid"}})
			return nil, utils.ErrHandled
		}
	}

	byKey, active, err := customFieldDefs(db, entity)
	if err != nil {
		_ = utils.Internal(c, "Failed to load custom fields")
		return nil, utils.ErrHandled
	}

	fields := map[string][]string{}
	for key, v := range incoming {
		name := "custom_fields." + key
		def, ok := byKey[key]
		if !ok {
			fields[name] = []string{"unknown_field"}
			continue
		}
		value, empty, code := normalizeCustomValue(def, v)
		prev, had := stored[key]
		unchanged := (empty && !had) || (code == "" && !empty && had && reflect.DeepEqual(prev, value))
		if unchanged {
			continue
		}
		if !def.IsActive {
			// An unchanged value (resent by a form that loaded it) is fine;
			// anything else can't be written once the field is retired.
			if had && reflect.DeepEqual(prev, v) {
				continue
			}
			fields[name] = []string{"inactive_field"}
			continue
		}
		if code != "" {
			if had && reflect.DeepEqual(prev, v) {
				continue // a stored value that no longer fits (e.g. a removed option), resent as is
			}
			fields[name] = []string{code}
			continue
		}
		if empty {
			delete(out, key)
		} else {
			out[key] = value
		}
	}

	if enforceRequired {
		for _, def := range active {
			if !def.Required {
				continue
			}
			if _, has := out[def.Key]; !has {
				if _, already := fields["custom_fields."+def.Key]; !already {
					fields["custom_fields."+def.Key] = []string{"required"}
				}
			}
		}
	}
	if len(fields) > 0 {
		_ = utils.ValidationError(c, "custom_fields is invalid", fields)
		return nil, utils.ErrHandled
	}
	return out, nil
}

// fillCustomFields gives target every custom value it lacks from the first
// source that has one (merge_fill.go's rule for plain fields), adding
// "custom_fields.<key>" to filled for each.
func fillCustomFields(target *models.CustomFieldValues, sources []models.CustomFieldValues, filled *[]string) {
	if *target == nil {
		*target = models.CustomFieldValues{}
	}
	var added []string
	for _, src := range sources {
		for k, v := range src {
			if _, has := (*target)[k]; has || v == nil {
				continue
			}
			if s, ok := v.(string); ok && blank(s) {
				continue
			}
			(*target)[k] = v
			added = append(added, "custom_fields."+k)
		}
	}
	sort.Strings(added)
	*filled = append(*filled, added...)
}

// activeCustomFieldColumns returns entity's active definitions in display
// order, for CSV export columns. A failure only logs into an empty list —
// the export still has every built-in column.
func activeCustomFieldColumns(db *gorm.DB, entity models.CustomFieldEntity) []models.CustomFieldDefinition {
	_, active, err := customFieldDefs(db, entity)
	if err != nil {
		return nil
	}
	return active
}

// customFieldHeaders is the CSV header cell for each column.
func customFieldHeaders(defs []models.CustomFieldDefinition) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Label
	}
	return out
}

// customFieldCells renders values for defs' columns: numbers without
// trailing zeros, checkboxes Yes/No, everything else as stored.
func customFieldCells(defs []models.CustomFieldDefinition, values models.CustomFieldValues) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		switch v := values[d.Key].(type) {
		case nil:
		case string:
			out[i] = v
		case float64:
			out[i] = strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			out[i] = boolYesNo(v)
		default:
			b, _ := json.Marshal(v)
			out[i] = string(b)
		}
	}
	return out
}
