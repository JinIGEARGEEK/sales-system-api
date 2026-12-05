package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
)

// JSONItems is []QuoteItem stored as a jsonb column.
type JSONItems []QuoteItem

func (j JSONItems) Value() (driver.Value, error) {
	if j == nil {
		return "[]", nil
	}
	return json.Marshal(j)
}

func (j *JSONItems) Scan(value interface{}) error {
	if value == nil {
		*j = JSONItems{}
		return nil
	}
	return scanJSON(value, j, "JSONItems")
}

// CompletionFile is one job-closure evidence file on a Project.
type CompletionFile struct {
	URL  string `json:"url"`
	Name string `json:"name"`
}

// CompletionFiles is []CompletionFile stored as a jsonb column.
type CompletionFiles []CompletionFile

func (f CompletionFiles) Value() (driver.Value, error) {
	if f == nil {
		return "[]", nil
	}
	return json.Marshal(f)
}

func (f *CompletionFiles) Scan(value interface{}) error {
	if value == nil {
		*f = CompletionFiles{}
		return nil
	}
	return scanJSON(value, f, "CompletionFiles")
}

// scanJSON decodes a jsonb column value ([]byte or string) into dst.
func scanJSON(value, dst interface{}, typeName string) error {
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New(typeName + ": unsupported scan type")
	}
	return json.Unmarshal(raw, dst)
}
