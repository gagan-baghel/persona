package ai

import (
	"encoding/json"
	"strings"
)

// Schema is a JSON Schema the answer must match, sent as the protocol's structured output, which the upstream enforces
// while the model writes (strict mode: the answer can only be JSON that matches): the Responses API's text.format and
// Chat Completions' response_format, both a strict json_schema. The Messages and Gemini protocols and a launcher's CLI
// are not sent it: their answer follows the prompt alone, so a caller's prompt describes the same shape. An upstream
// that refuses the parameter (a 400 naming it) is asked once more without it, and Reply.Unstructured says so.
//
// The schema must be in the subset strict structured outputs take: every object lists all of its properties under
// "required" and sets "additionalProperties": false; "enum", "anyOf", "$defs" and local "$ref" are fine; string lengths
// and other bounds are not (an upstream refuses the whole schema for them). The zero Schema is none.
type Schema struct {
	name string
	body json.RawMessage
}

// NewSchema is the schema body, named name to the upstream (letters, digits, "_" and "-", at most 64 characters).
func NewSchema(name string, body json.RawMessage) *Schema {
	return &Schema{name: name, body: body}
}

// set says s holds a schema to send.
func (s *Schema) set() bool { return s != nil && s.name != "" && len(s.body) > 0 }

// responsesFormat is s as the Responses API's text.format.
func (s *Schema) responsesFormat() map[string]any {
	return map[string]any{"format": map[string]any{"type": "json_schema", "name": s.name, "schema": s.body, "strict": true}}
}

// chatFormat is s as Chat Completions' response_format.
func (s *Schema) chatFormat() map[string]any {
	return map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": s.name, "schema": s.body, "strict": true}}
}

// rejectsSchema says a 400's body refuses the structured output parameter: a gateway or model that does not take
// text.format / response_format, or not json_schema in it. A body with a recognized machine code (a limit, an unknown
// model, an endpoint failure) never counts, whatever its message names.
func rejectsSchema(raw []byte) bool {
	if HasRecognizedErrorCode(raw) {
		return false
	}
	body := strings.ToLower(string(raw))
	return strings.Contains(body, "text.format") || strings.Contains(body, "response_format") ||
		strings.Contains(body, "json_schema")
}
