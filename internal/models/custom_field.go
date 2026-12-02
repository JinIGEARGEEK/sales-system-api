package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"

	"github.com/lib/pq"
)

// CustomFieldEntity is the record type a CustomFieldDefinition belongs to.
type CustomFieldEntity string

const (
	CustomFieldEntityDeal    CustomFieldEntity = "deal"
	CustomFieldEntityCompany CustomFieldEntity = "company"
	CustomFieldEntityContact CustomFieldEntity = "contact"
)

// ValidCustomFieldEntities lists every accepted CustomFieldEntity.
var ValidCustomFieldEntities = []CustomFieldEntity{
	CustomFieldEntityDeal, CustomFieldEntityCompany, CustomFieldEntityContact,
}

func IsValidCustomFieldEntity(e CustomFieldEntity) bool {
	for _, v := range ValidCustomFieldEntities {
		if v == e {
			return true
		}
	}
	return false
}

// CustomFieldType is what a custom field holds, and so how its value is
// validated and stored in the record's custom_fields JSON:
// text/long_text/date/select are JSON strings (date as YYYY-MM-DD, select
// one of Options), number a JSON number, checkbox a JSON boolean.
type CustomFieldType string

const (
	CustomFieldTypeText     CustomFieldType = "text"
	CustomFieldTypeLongText CustomFieldType = "long_text"
	CustomFieldTypeNumber   CustomFieldType = "number"
	CustomFieldTypeDate     CustomFieldType = "date"
	CustomFieldTypeSelect   CustomFieldType = "select"
	CustomFieldTypeCheckbox CustomFieldType = "checkbox"
)

// ValidCustomFieldTypes lists every accepted CustomFieldType.
var ValidCustomFieldTypes = []CustomFieldType{
	CustomFieldTypeText, CustomFieldTypeLongText, CustomFieldTypeNumber,
	CustomFieldTypeDate, CustomFieldTypeSelect, CustomFieldTypeCheckbox,
}

func IsValidCustomFieldType(t CustomFieldType) bool {
	for _, v := range ValidCustomFieldTypes {
		if v == t {
			return true
		}
	}
	return false
}

// CustomFieldDefinition is an Admin-defined extra field on Deals, Companies
// or Contacts (FR-CRM-081). Entity, Key and Type are fixed once created:
// stored values are keyed by Key and were validated against Type. Deleting
// a definition only deactivates it (IsActive false): its stored values stay
// on the records but forms stop showing it and writes no longer accept a
// changed value for it.
type CustomFieldDefinition struct {
	AuditedModel
	Entity CustomFieldEntity `gorm:"type:varchar(16);not null;uniqueIndex:idx_custom_field_entity_key" json:"entity"`
	// Key is the record's custom_fields map key: lowercase letters, digits
	// and underscores, starting with a letter, unique per Entity.
	Key   string          `gorm:"type:varchar(50);not null;uniqueIndex:idx_custom_field_entity_key" json:"key"`
	Label string          `gorm:"not null" json:"label"`
	Type  CustomFieldType `gorm:"type:varchar(16);not null" json:"type"`
	// Options are a select field's choices, in display order (empty for
	// every other type).
	Options   pq.StringArray `gorm:"type:text[]" json:"options"`
	Required  bool           `gorm:"not null;default:false" json:"required"`
	SortOrder int            `gorm:"not null;default:0;index" json:"sort_order"`
	IsActive  bool           `gorm:"not null;default:true;index" json:"is_active"`
}

func (CustomFieldDefinition) TableName() string { return "custom_field_definitions" }

// CustomFieldValues is a record's custom field values keyed by
// CustomFieldDefinition.Key, stored as a jsonb column that is never NULL
// (nil writes and reads as {}), so responses always carry an object.
type CustomFieldValues map[string]interface{}

func (m CustomFieldValues) Value() (driver.Value, error) {
	if m == nil {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]interface{}(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (m *CustomFieldValues) Scan(value interface{}) error {
	*m = CustomFieldValues{}
	if value == nil {
		return nil
	}
	b, ok := value.([]byte)
	if !ok {
		s, ok := value.(string)
		if !ok {
			return errors.New("CustomFieldValues: unsupported scan type")
		}
		b = []byte(s)
	}
	return json.Unmarshal(b, (*map[string]interface{})(m))
}

func (m CustomFieldValues) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(map[string]interface{}(m))
}

// Clone returns a shallow copy (values are scalars), never nil.
func (m CustomFieldValues) Clone() CustomFieldValues {
	out := make(CustomFieldValues, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
