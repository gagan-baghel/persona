package lcuconfirm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSchemaCardFailsClosedOnUnsupportedEnumAndConst(t *testing.T) {
	yes := true

	t.Run("single_property_non_string_or_malformed_enum_fails_closed", func(t *testing.T) {
		for _, prop := range []string{
			`{"type":"integer","enum":[1,2]}`,
			`{"type":"number","enum":[1.5,2.5]}`,
			`{"type":"string","enum":["a",123]}`,
			`{"type":"string","enum":null}`,
			`{"type":"string","enum":"alpha"}`,
		} {
			raw := json.RawMessage(`{"mode":"form","message":"Pick one","requestedSchema":{"type":"object","properties":{"choice":` + prop + `},"required":["choice"]}}`)
			if got := Kind(raw); got != KindOther {
				t.Fatalf("prop %s classified as %q, want %q", prop, got, KindOther)
			}
			res := Answer(raw, proto.Resolution{Allow: &yes, Values: map[string]string{"choice": "1"}})
			if action(t, res) != "cancel" {
				t.Fatalf("prop %s accepted via fallback: %+v", prop, res)
			}
		}
	})

	t.Run("multi_property_schema_with_enum_fails_closed", func(t *testing.T) {
		raw := json.RawMessage(`{
			"mode": "form",
			"message": "Choose mode and note",
			"requestedSchema": {
				"type": "object",
				"properties": {
					"mode": {"type": "string", "enum": ["fast", "safe"]},
					"note": {"type": "string"}
				},
				"required": ["mode"]
			}
		}`)
		if got := Kind(raw); got != KindOther {
			t.Fatalf("multi-property enum classified as %q, want %q", got, KindOther)
		}
		res := Answer(raw, proto.Resolution{Allow: &yes, Values: map[string]string{"mode": "unsafe", "note": "hi"}})
		if action(t, res) != "cancel" {
			t.Fatalf("multi-property enum accepted out-of-enum value: %+v", res)
		}
	})

	t.Run("const_constrained_schema_fails_closed", func(t *testing.T) {
		for _, schema := range []string{
			`{"type":"object","properties":{"confirm":{"type":"string","const":"YES"}},"required":["confirm"]}`,
			`{"type":"object","properties":{"confirm":{"type":"string","const":"YES"},"note":{"type":"string"}},"required":["confirm"]}`,
			`{"type":"object","properties":{"flag":{"type":"string","const":null}}}`,
		} {
			raw := json.RawMessage(`{"mode":"form","message":"Confirm","requestedSchema":` + schema + `}`)
			if got := Kind(raw); got != KindOther {
				t.Fatalf("const schema %s classified as %q, want %q", schema, got, KindOther)
			}
			res := Answer(raw, proto.Resolution{Allow: &yes, Values: map[string]string{"confirm": "NO"}})
			if action(t, res) != "cancel" {
				t.Fatalf("const schema %s accepted unconstrained value: %+v", schema, res)
			}
		}
	})
}

func TestStepsJSRejectsMalformedArgsAppTypeTextAndHotkey(t *testing.T) {
	t.Run("non_object_args_or_action_payload", func(t *testing.T) {
		for _, raw := range []string{
			`[{"tool":"click","args":"bad"}]`,
			`[{"tool":"click","args":[1,2]}]`,
			`[{"tool":"click","args":42}]`,
			`[{"click":"Calculator"}]`,
			`[{"click":[1,2]}]`,
			`[{"click":true}]`,
		} {
			if code, err := StepsJS("Notes", json.RawMessage(raw)); err == nil {
				t.Fatalf("malformed step %s accepted, emitted:\n%s", raw, code)
			}
		}
	})

	t.Run("non_string_app_or_launch_name", func(t *testing.T) {
		for _, raw := range []string{
			`[{"click":{"app":123,"role":"button"}}]`,
			`[{"tool":"click","args":{"app":["Calculator"]}}]`,
			`[{"launch_app":{"name":123}}]`,
		} {
			if code, err := StepsJS("Notes", json.RawMessage(raw)); err == nil {
				t.Fatalf("non-string app/name step %s accepted, emitted:\n%s", raw, code)
			}
		}
	})

	t.Run("missing_empty_or_non_string_type_text", func(t *testing.T) {
		for _, raw := range []string{
			`[{"type_text":{}}]`,
			`[{"type_text":{"text":""}}]`,
			`[{"type_text":{"text":123}}]`,
			`[{"tool":"type_text","args":{"text":null}}]`,
		} {
			if code, err := StepsJS("Notes", json.RawMessage(raw)); err == nil {
				t.Fatalf("malformed type_text step %s accepted, emitted:\n%s", raw, code)
			}
		}
	})

	t.Run("malformed_hotkey_elements", func(t *testing.T) {
		for _, raw := range []string{
			`[{"hotkey":{"keys":["cmd",123]}}]`,
			`[{"hotkey":{"keys":["cmd",""]}}]`,
			`[{"hotkey":{"keys":["cmd","   "]}}]`,
			`[{"hotkey":{"keys":"   "}}]`,
		} {
			if code, err := StepsJS("Notes", json.RawMessage(raw)); err == nil {
				t.Fatalf("malformed hotkey step %s accepted, emitted:\n%s", raw, code)
			}
		}

		code, err := StepsJS("Notes", json.RawMessage(`[{"hotkey":{"keys":["cmd","c"]}},{"tool":"click","args":null}]`))
		if err != nil || !strings.Contains(code, `pressKey("cmd+c")`) || !strings.Contains(code, `.click({})`) {
			t.Fatalf("valid hotkey and null args failed: err=%v code=%s", err, code)
		}
	})
}
