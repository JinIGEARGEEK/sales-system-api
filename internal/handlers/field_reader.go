package handlers

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// fieldReader copies a JSON body's keys onto a record, collecting 422 field
// codes as it goes. Only keys the body sent are touched, so one apply
// function serves both POST (with required fields checked) and PATCH.
type fieldReader struct {
	keys   bodyFields
	create bool
	errs   map[string][]string
}

func newFieldReader(keys bodyFields, create bool) *fieldReader {
	return &fieldReader{keys: keys, create: create, errs: map[string][]string{}}
}

// fail records a code for name.
func (r *fieldReader) fail(name, code string) { r.errs[name] = append(r.errs[name], code) }

// failed is the collected errors, nil when there are none.
func (r *fieldReader) failed() map[string][]string {
	if len(r.errs) == 0 {
		return nil
	}
	return r.errs
}

// text reads a trimmed string of at most max characters; null is "".
func (r *fieldReader) text(name string, max int, required bool, dst *string) {
	raw, sent := r.keys[name]
	if !sent {
		if required && r.create {
			r.fail(name, "required")
		}
		return
	}
	var v string
	if !isJSONNull(raw) {
		if err := json.Unmarshal(raw, &v); err != nil {
			r.fail(name, "invalid")
			return
		}
	}
	v = strings.TrimSpace(v)
	switch {
	case v == "" && required:
		r.fail(name, "required")
	case utf8.RuneCountInString(v) > max:
		r.fail(name, "too_long")
	default:
		*dst = v
	}
}

// link reads an http(s) address; null and "" clear it.
func (r *fieldReader) link(name string, max int, dst *string) {
	var v string
	before := len(r.errs[name])
	r.text(name, max, false, &v)
	if _, sent := r.keys[name]; !sent || len(r.errs[name]) > before {
		return
	}
	if v != "" && !isWebURL(v) {
		r.fail(name, "invalid")
		return
	}
	*dst = v
}

// isWebURL reports whether v is an absolute http(s) address.
func isWebURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// count reads a whole number >= 0; null is 0.
func (r *fieldReader) count(name string, dst *int64) {
	var v *int64
	if r.optionalCount(name, &v) {
		*dst = 0
		if v != nil {
			*dst = *v
		}
	}
}

// optionalCount reads a whole number >= 0 or null. It reports whether dst
// was set.
func (r *fieldReader) optionalCount(name string, dst **int64) bool {
	raw, sent := r.keys[name]
	if !sent {
		return false
	}
	var v *int64
	if err := json.Unmarshal(raw, &v); err != nil || (v != nil && *v < 0) {
		r.fail(name, "invalid")
		return false
	}
	*dst = v
	return true
}

// flag reads a boolean; null is false.
func (r *fieldReader) flag(name string, dst *bool) {
	raw, sent := r.keys[name]
	if !sent {
		return
	}
	var v bool
	if !isJSONNull(raw) {
		if err := json.Unmarshal(raw, &v); err != nil {
			r.fail(name, "invalid")
			return
		}
	}
	*dst = v
}

// date reads a YYYY-MM-DD date; null and "" clear it.
func (r *fieldReader) date(name string, dst **models.DateOnly) {
	raw, sent := r.keys[name]
	if !sent {
		return
	}
	var v *string
	if err := json.Unmarshal(raw, &v); err != nil {
		r.fail(name, "invalid")
		return
	}
	if v == nil || *v == "" {
		*dst = nil
		return
	}
	d, err := calendar.Parse(*v)
	if err != nil {
		r.fail(name, "invalid")
		return
	}
	only := models.DateOnly(d)
	*dst = &only
}

// id reads a record id or null.
func (r *fieldReader) id(name string, dst **uint) {
	raw, sent := r.keys[name]
	if !sent {
		return
	}
	var v *uint
	if err := json.Unmarshal(raw, &v); err != nil || (v != nil && *v == 0) {
		r.fail(name, "invalid")
		return
	}
	*dst = v
}

// readEnum reads one of valid. A missing key on POST keeps dst's default
// unless required; "" is accepted only when allowEmpty.
func readEnum[T ~string](r *fieldReader, name string, valid []T, required, allowEmpty bool, dst *T) {
	raw, sent := r.keys[name]
	if !sent {
		if required && r.create {
			r.fail(name, "required")
		}
		return
	}
	var v T
	if !isJSONNull(raw) {
		if err := json.Unmarshal(raw, &v); err != nil {
			r.fail(name, "invalid")
			return
		}
	}
	switch {
	case v == "" && allowEmpty, slices.Contains(valid, v):
		*dst = v
	case v == "" && required:
		r.fail(name, "required")
	default:
		r.fail(name, "invalid")
	}
}

// readEnumList reads a list of valid values, without duplicates and in
// valid's order; null is the empty list.
func readEnumList[T ~string](r *fieldReader, name string, valid []T, dst *pq.StringArray) {
	raw, sent := r.keys[name]
	if !sent {
		return
	}
	var v []T
	if err := json.Unmarshal(raw, &v); err != nil {
		r.fail(name, "invalid")
		return
	}
	for _, item := range v {
		if !slices.Contains(valid, item) {
			r.fail(name, "invalid")
			return
		}
	}
	list := pq.StringArray{}
	for _, item := range valid {
		if slices.Contains(v, item) {
			list = append(list, string(item))
		}
	}
	*dst = list
}

// amount reads a finite number from 0 to max, rounded to satang.
func (r *fieldReader) amount(name string, max float64, required bool, dst *float64) {
	raw, sent := r.keys[name]
	if !sent {
		if required && r.create {
			r.fail(name, "required")
		}
		return
	}
	var v *float64
	if err := json.Unmarshal(raw, &v); err != nil {
		r.fail(name, "invalid")
		return
	}
	switch {
	case v == nil && required:
		r.fail(name, "required")
	case v == nil:
		*dst = 0
	case *v < 0 || *v > max:
		r.fail(name, "invalid")
	default:
		*dst = utils.RoundSatang(*v)
	}
}
