package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// ElicitationRequest is an agent-to-client elicitation/create request
// (ACP Form Elicitation).
type ElicitationRequest struct {
	SessionID       string             `json:"sessionId,omitempty"`
	ToolCallID      string             `json:"toolCallId,omitempty"`
	Mode            string             `json:"mode,omitempty"`
	Message         string             `json:"message"`
	RequestedSchema *ElicitationSchema `json:"requestedSchema,omitempty"`
}

// ElicitationResult is the client's response to elicitation/create.
// Action is "accept", "decline", or "cancel". Content is populated only when
// Action is "accept".
type ElicitationResult struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// ElicitationOption is one selectable choice inside a single- or multi-select
// form field.
type ElicitationOption struct {
	Value       string
	Title       string
	Description string
}

// ElicitationProperty is one flat field in RequestedSchema.Properties.
type ElicitationProperty struct {
	Name        string
	Type        string // "string", "array", "boolean", "integer", "number"
	Title       string
	Description string
	Required    bool
	Options     []ElicitationOption
	Multi       bool
	Default     any
	MinItems    int
	MaxItems    int
	HasMinItems bool
	HasMaxItems bool
}

// ElicitationSchema describes the flat JSON Schema object sent in form mode.
// Properties preserves the exact JSON key order from the agent.
type ElicitationSchema struct {
	Type       string
	Properties []ElicitationProperty
	Required   []string
}

// UnmarshalJSON parses a restricted JSON Schema object while preserving
// property order.
func (s *ElicitationSchema) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type       string          `json:"type"`
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Type = raw.Type
	s.Required = raw.Required
	reqSet := make(map[string]bool, len(raw.Required))
	for _, r := range raw.Required {
		reqSet[r] = true
	}
	props, err := parseOrderedProperties(raw.Properties, reqSet)
	if err != nil {
		return err
	}
	s.Properties = props
	return nil
}

type rawEnumChoice struct {
	Const       any    `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type rawItemsSchema struct {
	Type      json.RawMessage `json:"type"`
	Enum      []any           `json:"enum"`
	EnumNames []string        `json:"enumNames"`
	OneOf     []rawEnumChoice `json:"oneOf"`
	AnyOf     []rawEnumChoice `json:"anyOf"`
}

type rawPropertySchema struct {
	Type        json.RawMessage `json:"type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Default     any             `json:"default"`
	Enum        []any           `json:"enum"`
	EnumNames   []string        `json:"enumNames"`
	OneOf       []rawEnumChoice `json:"oneOf"`
	AnyOf       []rawEnumChoice `json:"anyOf"`
	Items       *rawItemsSchema `json:"items"`
	MinItems    *int            `json:"minItems"`
	MaxItems    *int            `json:"maxItems"`
}

func parseOrderedProperties(raw json.RawMessage, reqSet map[string]bool) ([]ElicitationProperty, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("acp: requestedSchema.properties must be an object")
	}
	var out []ElicitationProperty
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("acp: expected property name string")
		}
		var val rawPropertySchema
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		out = append(out, buildProperty(name, val, reqSet[name]))
	}
	return out, nil
}

func buildProperty(name string, raw rawPropertySchema, required bool) ElicitationProperty {
	p := ElicitationProperty{
		Name:        name,
		Type:        parseSchemaType(raw.Type),
		Title:       raw.Title,
		Description: raw.Description,
		Required:    required,
		Default:     raw.Default,
	}
	if raw.MinItems != nil {
		p.MinItems = *raw.MinItems
		p.HasMinItems = true
	}
	if raw.MaxItems != nil {
		p.MaxItems = *raw.MaxItems
		p.HasMaxItems = true
	}
	if p.Type == "array" && raw.Items != nil {
		p.Multi = true
		p.Options = extractOptions(raw.Items.OneOf, raw.Items.AnyOf, raw.Items.Enum, raw.Items.EnumNames)
	} else {
		p.Options = extractOptions(raw.OneOf, raw.AnyOf, raw.Enum, raw.EnumNames)
	}
	if p.Type == "" {
		p.Type = "string"
	}
	return p
}

func parseSchemaType(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var single string
	if json.Unmarshal(trimmed, &single) == nil {
		return single
	}
	var list []string
	if json.Unmarshal(trimmed, &list) == nil {
		for _, t := range list {
			if t != "" && t != "null" {
				return t
			}
		}
	}
	return ""
}

func extractOptions(oneOf, anyOf []rawEnumChoice, enum []any, enumNames []string) []ElicitationOption {
	choices := oneOf
	if len(choices) == 0 {
		choices = anyOf
	}
	if len(choices) > 0 {
		var out []ElicitationOption
		for _, ch := range choices {
			if ch.Const == nil && ch.Title == "" {
				continue
			}
			val := formatScalar(ch.Const)
			title := ch.Title
			if title == "" {
				title = val
			}
			out = append(out, ElicitationOption{
				Value:       val,
				Title:       title,
				Description: ch.Description,
			})
		}
		if len(out) > 0 {
			return out
		}
	}
	if len(enum) > 0 {
		out := make([]ElicitationOption, 0, len(enum))
		for i, v := range enum {
			val := formatScalar(v)
			title := val
			if i < len(enumNames) && enumNames[i] != "" {
				title = enumNames[i]
			}
			out = append(out, ElicitationOption{Value: val, Title: title})
		}
		return out
	}
	return nil
}

func formatScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

// IsChoicePermission reports whether a session/request_permission carries
// selectable user choices rather than a standard binary allow/reject tool gate.
// Standard permission requests use at most one option of each standard kind
// (allow_once, allow_always, reject_once, reject_always). Multiple options of
// the same kind or custom option kinds indicate a question/choice prompt that
// must be presented to the human and never auto-approved.
func IsChoicePermission(p PermissionRequest) bool {
	if len(p.Options) == 0 {
		return false
	}
	seen := make(map[string]int, len(p.Options))
	for _, o := range p.Options {
		switch o.Kind {
		case "allow_once", "allow_always", "reject_once", "reject_always":
			seen[o.Kind]++
			if seen[o.Kind] > 1 {
				return true
			}
		default:
			return true
		}
	}
	return false
}
