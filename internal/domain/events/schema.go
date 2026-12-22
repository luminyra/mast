package events

import (
	"fmt"
	"slices"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// FieldType defines the expected JSON primitive type of a schema property.
type FieldType string

const (
	FieldString FieldType = "string"
	FieldNumber FieldType = "number"
	FieldBool   FieldType = "bool"
)

// Field describes one property in an EventSchema.
type Field struct {
	Name       string
	Type       FieldType
	Required   bool
	EnumValues []string
}

// Schema governs the allowed properties of a named event for an app.
type Schema struct {
	AppID       string
	Name        string
	Description string
	Strict      bool
	Fields      []Field
	UpdatedAt   time.Time
}

// Validate checks that the schema definition itself is valid.
func (s Schema) Validate() error {
	if err := veto.All(
		veto.Field("app_id", s.AppID, veto.Required, veto.MaxRunes(128)),
		veto.Field("name", s.Name, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	seen := make(map[string]struct{}, len(s.Fields))
	for i, f := range s.Fields {
		if f.Name == "" {
			return fault.Invalid(fmt.Sprintf("fields[%d].name is required", i), nil)
		}
		if _, dup := seen[f.Name]; dup {
			return fault.Invalid(fmt.Sprintf("duplicate field %q", f.Name), nil)
		}
		seen[f.Name] = struct{}{}
		switch f.Type {
		case FieldString, FieldNumber, FieldBool:
		default:
			return fault.Invalid(fmt.Sprintf("fields[%d].type %q is invalid", i, f.Type), nil)
		}
	}
	return nil
}

// ValidateProperties validates an event's properties map against this schema.
func (s Schema) ValidateProperties(props map[string]any) error {
	byName := make(map[string]Field, len(s.Fields))
	for _, f := range s.Fields {
		byName[f.Name] = f
		val, exists := props[f.Name]
		if !exists || val == nil {
			if f.Required {
				return fault.Invalid(fmt.Sprintf("properties.%s is required", f.Name), nil)
			}
			continue
		}
		switch f.Type {
		case FieldString:
			sv, ok := val.(string)
			if !ok {
				return fault.Invalid(fmt.Sprintf("properties.%s must be a string", f.Name), nil)
			}
			if len(f.EnumValues) > 0 && !slices.Contains(f.EnumValues, sv) {
				return fault.Invalid(fmt.Sprintf("properties.%s value %q not in allowed enum", f.Name, sv), nil)
			}
		case FieldNumber:
			if !isNumber(val) {
				return fault.Invalid(fmt.Sprintf("properties.%s must be a number", f.Name), nil)
			}
		case FieldBool:
			if _, ok := val.(bool); !ok {
				return fault.Invalid(fmt.Sprintf("properties.%s must be a bool", f.Name), nil)
			}
		}
	}
	if s.Strict {
		for k := range props {
			if _, ok := byName[k]; !ok {
				return fault.Invalid(fmt.Sprintf("properties.%s is not allowed by strict schema %q", k, s.Name), nil)
			}
		}
	}
	return nil
}

func isNumber(v any) bool {
	switch v.(type) {
	case float64, float32, int, int32, int64, uint, uint32, uint64:
		return true
	default:
		return false
	}
}
