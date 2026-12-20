package views

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/ownercard"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/jsonsubset"
)

func pageSlotSchema(id string) json.RawMessage {
	type prop struct {
		Type        string   `json:"type,omitempty"`
		Enum        []string `json:"enum,omitempty"`
		MaxLength   int      `json:"maxLength,omitempty"`
		MinLength   int      `json:"minLength,omitempty"`
		Pattern     string   `json:"pattern,omitempty"`
		Const       string   `json:"const,omitempty"`
		Description string   `json:"description,omitempty"`
	}
	text := func(limit int, description string) prop {
		return prop{Type: "string", MinLength: 1, MaxLength: limit, Pattern: `\S`, Description: description}
	}
	props := map[string]any{
		"action":           prop{Type: "string", Enum: []string{"get", "patch"}},
		"id":               prop{Type: "string", Const: id},
		"alert_text":       text(db.AssistantPageAlertTextMost, "patch: optional note for alert push if rule trips"),
		"note":             text(db.AssistantPageNoteMost, "patch: one-line history note"),
		"expected_version": json.RawMessage(`{"maximum":9007199254740990,"minimum":1,"type":"integer"}`),
		"idempotency_key":  prop{Type: "string", MinLength: 1, MaxLength: 128, Pattern: `\S`},
	}
	schema := struct {
		Type                 string          `json:"type"`
		Required             []string        `json:"required"`
		AdditionalProperties bool            `json:"additionalProperties"`
		Properties           map[string]any  `json:"properties"`
		Defs                 json.RawMessage `json:"$defs"`
		OneOf                json.RawMessage `json:"oneOf"`
	}{Type: "object", Required: []string{"action", "id"}, AdditionalProperties: false, Properties: props}
	props["reading"] = json.RawMessage(`{"type":"object","oneOf":[
		{"type":"object","additionalProperties":false,"required":["value"],"properties":{"value":{"type":"number","minimum":-1000000000000,"maximum":1000000000000}}},
		{"type":"object","additionalProperties":false,"required":["status"],"properties":{"status":{"type":"string","enum":["ok","warning","problem"]},"text":{"type":"string","minLength":1,"maxLength":80,"pattern":"\\S"}}},
		{"type":"object","additionalProperties":false,"required":["rows"],"properties":{"rows":{"type":"array","maxItems":20,"items":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"string","minLength":1,"maxLength":80,"pattern":"\\S"}}}}}
	]}`)
	props["items"] = json.RawMessage(`{"type":"array","maxItems":50,"items":` + string(pageSlotItems) + `}`)
	schema.Defs = pageSlotDefs
	schema.OneOf = json.RawMessage(`[
		{"type":"object","additionalProperties":false,"properties":{"action":{"const":"get"},"id":{"type":"string"}}},
		{"properties":{"action":{"const":"patch"}},"anyOf":[{"required":["reading"]},{"required":["items"],"properties":{"items":{"minItems":1},"alert_text":false}}]}
	]`)
	return PageJSON(schema)
}

// slotItemProblem is what is wrong with the first item of a routine's arguments that is not one of the slot shapes,
// told by the shape of the item's own type (and a chart's kind) rather than by the first shape of the oneOf; "" when
// every item has one.
func slotItemProblem(payload any) string {
	fields, _ := payload.(map[string]any)
	items, _ := fields["items"].([]any)
	root := pageSlotItemSchema()
	for i, entry := range items {
		at := fmt.Sprintf("$.items[%d]", i)
		item, ok := entry.(map[string]any)
		if !ok || jsonsubset.Validate(root, item) == "" {
			continue
		}
		var problem string
		for _, branch := range pageSlotBranches() {
			props, _ := branch["properties"].(map[string]any)
			if !slotNamesValue(props["type"], item["type"]) {
				continue
			}
			candidate := jsonsubset.ValidateAt(root, branch, item, at, 0)
			if problem == "" || slotNamesValue(props["kind"], item["kind"]) {
				problem = candidate
			}
		}
		if problem == "" {
			problem = at + ": type is one of text, metric, progress, stat_grid, chart, table or graph"
		}
		return problem
	}
	return ""
}

// slotNamesValue says whether schema (a const or an enum) has value.
func slotNamesValue(schema, value any) bool {
	property, _ := schema.(map[string]any)
	if property["const"] != nil {
		return property["const"] == value
	}
	enum, _ := property["enum"].([]any)
	for _, name := range enum {
		if name == value {
			return true
		}
	}
	return false
}

// slotBlankExempt are a component's strings the page itself allows empty, by type and field path: a table's cells and
// column titles, a chart point's label. Every other string a routine writes needs something visible.
var slotBlankExempt = map[string]bool{"table rows": true, "table columns.title": true, "chart series.points.label": true}

// slotBlank says whether value (a routine's arguments, or one component) has a string with nothing to read in it,
// outside slotBlankExempt.
func slotBlank(value any) bool {
	return slotBlankAt(value, "", "")
}

func slotBlankAt(value any, kind, path string) bool {
	if slotBlankExempt[kind+" "+path] {
		return false
	}
	switch data := value.(type) {
	case string:
		return strings.TrimSpace(data) == ""
	case map[string]any:
		if typ, ok := data["type"].(string); ok {
			kind, path = typ, ""
		}
		for field, child := range data {
			next := field
			if path != "" {
				next = path + "." + field
			}
			if slotBlankAt(child, kind, next) {
				return true
			}
		}
	case []any:
		for _, child := range data {
			if slotBlankAt(child, kind, path) {
				return true
			}
		}
	}
	return false
}

func validatePageSlotArgs(id string, args json.RawMessage) (int64, error) {
	if _, err := ownercard.CanonicalAction(args); err != nil || !utf8.Valid(args) {
		return 0, errors.New("invalid routine arguments")
	}
	schema, err := jsonsubset.Compile(pageRoutineTool(id).InputSchema)
	if err != nil {
		return 0, err
	}
	payload, err := jsonsubset.Decode(args)
	if err != nil {
		return 0, err
	}
	if problem := jsonsubset.Validate(schema, payload); problem != "" || slotBlank(payload) {
		if item := slotItemProblem(payload); item != "" {
			problem = item
		} else if problem == "" {
			problem = "a blank string"
		}
		return 0, fmt.Errorf("invalid routine arguments (%s): get takes only id; patch requires at least one allowed reading or item", problem)
	}
	fields := payload.(map[string]any)
	if number, ok := fields["expected_version"].(json.Number); ok && fields["idempotency_key"] == nil {
		version, valid := new(big.Rat).SetString(string(number))
		if !valid || !version.IsInt() || !version.Num().IsInt64() || version.Sign() < 1 || version.Num().Int64() > 9007199254740990 {
			return 0, errors.New("invalid expected_version")
		}
		return version.Num().Int64(), nil
	}
	return 0, nil
}
