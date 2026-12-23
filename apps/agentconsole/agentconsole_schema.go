package agentconsole

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"
)

// argsSchema is what the console reads of an operation's arguments schema
// (appops/opjson derives it from the argument struct).
type argsSchema struct {
	Type        string                `json:"type"`
	Description string                `json:"description"`
	Pattern     string                `json:"pattern"`
	Format      string                `json:"format"`
	Enum        []string              `json:"enum"`
	Minimum     *float64              `json:"minimum"`
	Properties  map[string]argsSchema `json:"properties"`
	Required    []string              `json:"required"`
	Items       *argsSchema           `json:"items"`
	AnyOf       []argsSchema          `json:"anyOf"`
}

func parseSchema(text string) (s argsSchema, ok bool) {
	return s, json.Unmarshal([]byte(text), &s) == nil
}

// blank is the smallest value of the schema's type: the required fields of
// an object, an enumeration's first name, and otherwise zero.
func (inst argsSchema) blank() any {
	switch {
	case len(inst.Enum) > 0:
		return inst.Enum[0]
	case len(inst.AnyOf) > 0:
		return nil
	}
	switch inst.Type {
	case "object":
		out := make(map[string]any, len(inst.Required))
		for _, name := range inst.Required {
			out[name] = inst.Properties[name].blank()
		}
		return out
	case "array":
		return []any{}
	case "boolean":
		return false
	case "integer", "number":
		if inst.Minimum != nil && *inst.Minimum > 0 {
			return *inst.Minimum
		}
		return 0
	}
	if strings.Contains(inst.Pattern, "[0-9]+") {
		// A 64-bit integer travels as a decimal string.
		return "0"
	}
	return ""
}

// blankArgs is the arguments text a person starts from: the required fields,
// each with a blank value of its type.
func blankArgs(schema string) string {
	s, ok := parseSchema(schema)
	if !ok {
		return "{}"
	}
	b, err := json.Marshal(s.blank(), json.Deterministic(true))
	if err != nil {
		return "{}"
	}
	return indented(string(b))
}

// kind says the schema's type in words.
func (inst argsSchema) kind() string {
	switch {
	case len(inst.Enum) > 0:
		return "one of " + strings.Join(inst.Enum, ", ")
	case len(inst.AnyOf) > 0:
		return inst.AnyOf[0].kind() + " or null"
	case inst.Type == "array" && inst.Items != nil:
		return "list of " + inst.Items.kind()
	case strings.Contains(inst.Pattern, "[0-9]+"):
		return "integer as text"
	case inst.Format != "":
		return inst.Format
	}
	return inst.Type
}

// argumentLines describes the arguments, the required ones first.
func argumentLines(schema string) (out []string) {
	s, ok := parseSchema(schema)
	if !ok {
		return
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		if ra, rb := slices.Contains(s.Required, a), slices.Contains(s.Required, b); ra != rb {
			if ra {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, name := range names {
		p := s.Properties[name]
		line := name + " · " + p.kind()
		if !slices.Contains(s.Required, name) {
			line += " · optional"
		}
		if p.Description != "" {
			line += " — " + p.Description
		}
		out = append(out, line)
	}
	return
}

// indented lays JSON out over lines; text that is not JSON stays as it is.
func indented(text string) string {
	v := jsontext.Value(text)
	if len(v) == 0 || !v.IsValid() || v.Indent(jsontext.WithIndent("  ")) != nil {
		return text
	}
	return string(v)
}

// maxResultRunes bounds a result as the window lays it out. What was cut is
// said under it.
const maxResultRunes = 20000

// shownResult is a result as the window shows it.
func shownResult(text string) string {
	r := []rune(indented(text))
	if len(r) <= maxResultRunes {
		return string(r)
	}
	return string(r[:maxResultRunes]) + "\n… the first " + strconv.Itoa(maxResultRunes) + " of " + strconv.Itoa(len(r)) + " characters"
}
