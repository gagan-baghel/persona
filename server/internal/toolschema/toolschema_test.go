package toolschema

import (
	"encoding/json"
	"testing"
)

// A schema with an empty-string enum value (items[].expiring), which Gemini refuses.
const seedImport = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{` +
	`"expiring":{"type":"string","enum":["","recent","role"]},"kind":{"type":"string","enum":["rule","fact"]}}}}}}`

func TestProblemsNamesAnEmptyStringInAnEnum(t *testing.T) {
	got := Problems(json.RawMessage(seedImport))
	if len(got) != 1 || got[0] != ".properties.items.items.properties.expiring.enum[0] is an empty string" {
		t.Fatalf("Problems = %q", got)
	}
}

func TestPortableDropsTheEmptyStringAndKeepsTheRest(t *testing.T) {
	out := Portable(json.RawMessage(seedImport))
	if p := Problems(out); len(p) != 0 {
		t.Fatalf("still has problems: %q", p)
	}
	var v struct {
		Properties struct {
			Items struct {
				Items struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	props := v.Properties.Items.Items.Properties
	if e := props["expiring"].Enum; len(e) != 2 || e[0] != "recent" || e[1] != "role" {
		t.Fatalf("expiring enum = %q", e)
	}
	if e := props["kind"].Enum; len(e) != 2 {
		t.Fatalf("kind enum changed: %q", e)
	}
}

func TestPortableDropsAnEnumLeftEmpty(t *testing.T) {
	out := Portable(json.RawMessage(`{"type":"object","properties":{"a":{"type":"string","enum":[""]},"b":{"type":"boolean","enum":[true]}}}`))
	if string(out) != `{"properties":{"a":{"type":"string"},"b":{"enum":[true],"type":"boolean"}},"type":"object"}` {
		t.Fatalf("Portable = %s", out)
	}
}

func TestPortableLeavesACleanSchemaByteForByte(t *testing.T) {
	in := json.RawMessage(`{"type":"object", "properties":{"k":{"type":"string","enum":["a","b"]}}}`)
	if out := Portable(in); string(out) != string(in) {
		t.Fatalf("Portable rewrote a clean schema: %s", out)
	}
}

const linkWithOneOf = `{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"links":{"type":"array","items":{` +
	`"type":"object","properties":{"url":{"type":"string"},"kind":{"type":"string","enum":["issue","pull_request"]},"number":{"type":"string"}},` +
	`"oneOf":[{"required":["url"],"not":{"anyOf":[{"required":["kind"]},{"required":["number"]}]}},` +
	`{"required":["kind","number"],"not":{"required":["url"]}}]}}}}`

func TestProblemsNamesRequiredMissingFromProperties(t *testing.T) {
	got := Problems(json.RawMessage(linkWithOneOf))
	if len(got) == 0 {
		t.Fatal("expected problems for required fields missing from properties")
	}
	wantFirst := `.properties.links.items.oneOf[0].not.anyOf[0].required[0] "kind" is not defined in properties`
	if got[0] != wantFirst {
		t.Fatalf("Problems[0] = %q, want %q (all: %q)", got[0], wantFirst, got)
	}
}

func TestPortableDropsCombinatorWithUndefinedRequiredAndKeepsProperties(t *testing.T) {
	out := Portable(json.RawMessage(linkWithOneOf))
	if p := Problems(out); len(p) != 0 {
		t.Fatalf("still has problems: %q (schema: %s)", p, out)
	}
	var v struct {
		Required   []string `json:"required"`
		Properties struct {
			Links struct {
				Items struct {
					Properties map[string]any `json:"properties"`
					OneOf      any            `json:"oneOf"`
				} `json:"items"`
			} `json:"links"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Required) != 1 || v.Required[0] != "id" {
		t.Fatalf("top required = %q", v.Required)
	}
	if v.Properties.Links.Items.OneOf != nil {
		t.Fatalf("oneOf should be removed: %s", out)
	}
	for _, k := range []string{"url", "kind", "number"} {
		if _, ok := v.Properties.Links.Items.Properties[k]; !ok {
			t.Fatalf("property %q lost: %s", k, out)
		}
	}
}

func TestPortableKeepsValidUnionCombinator(t *testing.T) {
	in := json.RawMessage(`{"type":"object","properties":{"workspace":{"type":["string","object"],"oneOf":[` +
		`{"type":"string","enum":["new","none"]},` +
		`{"type":"object","required":["existing"],"properties":{"existing":{"type":"string"}}}` +
		`]}}}`)
	if p := Problems(in); len(p) != 0 {
		t.Fatalf("valid union flagged: %q", p)
	}
	if out := Portable(in); string(out) != string(in) {
		t.Fatalf("Portable rewrote valid union: %s", out)
	}
}

func TestPortablePrunesDirectUndefinedRequired(t *testing.T) {
	in := json.RawMessage(`{"type":"object","required":["id","ghost"],"properties":{"id":{"type":"string"}}}`)
	out := Portable(in)
	if p := Problems(out); len(p) != 0 {
		t.Fatalf("still has problems: %q", p)
	}
	if string(out) != `{"properties":{"id":{"type":"string"}},"required":["id"],"type":"object"}` {
		t.Fatalf("Portable = %s", out)
	}
}

func TestProblemsIgnoresPropertiesNamedRequiredOrEnum(t *testing.T) {
	in := json.RawMessage(`{"type":"object","required":["required","enum"],"properties":{"required":{"type":"boolean"},"enum":{"type":"string"}}}`)
	if p := Problems(in); len(p) != 0 {
		t.Fatalf("unexpected problems: %q", p)
	}
}

func TestPortableKeepsUnionWithoutSiblingPropertiesAndPrunesBranchRequired(t *testing.T) {
	in := json.RawMessage(`{"anyOf":[{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]},` +
		`{"type":"object","properties":{"b":{"type":"string"}},"required":["b","ghost"]}]}`)
	out := Portable(in)
	if p := Problems(out); len(p) != 0 {
		t.Fatalf("still has problems: %q (schema: %s)", p, out)
	}
	var v struct {
		AnyOf []struct {
			Required   []string       `json:"required"`
			Properties map[string]any `json:"properties"`
		} `json:"anyOf"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.AnyOf) != 2 || len(v.AnyOf[1].Required) != 1 || v.AnyOf[1].Required[0] != "b" {
		t.Fatalf("unexpected union output: %s", out)
	}
}

func TestPortablePreservesInstanceAnnotations(t *testing.T) {
	const instance = `{"count":9007199254740993,"enum":[""],"mode":"run","required":["keep"]}`
	const annotations = `"default":` + instance + `,"const":` + instance + `,"examples":[` + instance + `]`
	clean := json.RawMessage(`{"type":"object",` + annotations + `}`)
	if p := Problems(clean); len(p) != 0 {
		t.Errorf("instance annotations reported as schema issues: %v", p)
	}
	if out := Portable(clean); string(out) != string(clean) {
		t.Errorf("clean schema changed: %s", out)
	}

	// An actual schema change still has to preserve numbers and instance fields on re-encoding.
	in := json.RawMessage(`{"type":"object",` + annotations + `,"properties":{"mode":{"type":"string","enum":["","run"]}},` +
		`"oneOf":[{"default":` + instance + `,"required":["mode"],"properties":{"mode":{"type":"string"}}},` +
		`{"required":["fallback"],"properties":{"fallback":{"type":"boolean"}}}]}`)
	out := Portable(in)
	if p := Problems(out); len(p) != 0 {
		t.Fatalf("portable schema still has %q: %s", p, out)
	}
	var got struct {
		Default    json.RawMessage                     `json:"default"`
		Const      json.RawMessage                     `json:"const"`
		Examples   json.RawMessage                     `json:"examples"`
		OneOf      []struct{ Default json.RawMessage } `json:"oneOf"`
		Properties map[string]struct{ Enum []string }  `json:"properties"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.Default) != instance || string(got.Const) != instance || string(got.Examples) != `[`+instance+`]` {
		t.Errorf("instance annotations changed: %s", out)
	}
	if len(got.OneOf) != 2 || string(got.OneOf[0].Default) != instance {
		t.Errorf("valid oneOf or its branch default changed: %s", out)
	}
	if mode := got.Properties["mode"].Enum; len(mode) != 1 || mode[0] != "run" {
		t.Errorf("actual enum was not sanitized: %s", out)
	}
}

func TestPortableKeepsUsableInputsAfterPruningOneOf(t *testing.T) {
	const choice = `"oneOf":[{"required":["goal"]},{"properties":{"query":{"type":"string"}},"required":["query"]}]`
	const constrainedChoice = `{"type":"object","oneOf":[{"type":"object","properties":{"mode":{"type":"string"}},"required":["mode","goal"]},` +
		`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}]}`
	for _, test := range []struct{ name, in, want string }{
		{"unconstrained branch", `{"type":"object",` + choice + `}`, `{"type":"object"}`},
		{"with branch constraints", constrainedChoice,
			`{"anyOf":[{"properties":{"mode":{"type":"string"}},"required":["mode"],"type":"object"},` +
				`{"properties":{"query":{"type":"string"}},"required":["query"],"type":"object"}],"type":"object"}`},
		{"with existing anyOf", `{"type":"object",` + choice + `,"anyOf":[{"minProperties":2},{"maxProperties":0}]}`,
			`{"anyOf":[{"minProperties":2},{"maxProperties":0}],"type":"object"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			out := Portable(json.RawMessage(test.in))
			if string(out) != test.want || len(Problems(out)) != 0 {
				t.Fatalf("Portable = %s, want %s", out, test.want)
			}
		})
	}
}

func TestPortableLeavesInvalidJSONUnchanged(t *testing.T) {
	in := json.RawMessage(`{"enum":[""]} {}`)
	if out := Portable(in); string(out) != string(in) || len(Problems(in)) == 0 {
		t.Fatalf("invalid JSON was accepted: %s", out)
	}
}

func TestPortableDropsTautologicalAnyOfAndBrokenConditionals(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "anyOf unconstrained branch after pruning",
			in:   `{"type":"object","anyOf":[{"required":["goal"]},{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}]}`,
			want: `{"type":"object"}`,
		},
		{
			name: "if with undefined required drops entire conditional",
			in: `{"type":"object","properties":{"mode":{"type":"string"},"target":{"type":"string"}},` +
				`"if":{"required":["mode"]},` +
				`"then":{"properties":{"target":{"type":"string","enum":["prod"]}},"required":["target"]},` +
				`"else":{"properties":{"target":{"type":"string","enum":["dev"]}}}}`,
			want: `{"properties":{"mode":{"type":"string"},"target":{"type":"string"}},"type":"object"}`,
		},
		{
			name: "valid if with broken then and no else drops both",
			in: `{"type":"object","properties":{"mode":{"type":"string"},"target":{"type":"string"}},` +
				`"if":{"properties":{"mode":{"const":"strict"}},"required":["mode"]},` +
				`"then":{"required":["target"]}}`,
			want: `{"properties":{"mode":{"type":"string"},"target":{"type":"string"}},"type":"object"}`,
		},
		{
			name: "valid if with broken then and valid else keeps if and else",
			in: `{"type":"object","properties":{"mode":{"type":"string"},"target":{"type":"string"}},` +
				`"if":{"properties":{"mode":{"const":"strict"}},"required":["mode"]},` +
				`"then":{"required":["target"]},` +
				`"else":{"properties":{"target":{"type":"string"}}}}`,
			want: `{"else":{"properties":{"target":{"type":"string"}}},"if":{"properties":{"mode":{"const":"strict"}},"required":["mode"]},` +
				`"properties":{"mode":{"type":"string"},"target":{"type":"string"}},"type":"object"}`,
		},
		{
			name: "dependentSchemas drops broken entries and omits empty map",
			in: `{"type":"object","properties":{"mode":{"type":"string"},"target":{"type":"string"}},` +
				`"dependentSchemas":{"mode":{"required":["target"]}},` +
				`"dependencies":{"mode":{"required":["target"]},"valid":{"properties":{"mode":{"type":"string"}},"required":["mode"]}}}`,
			want: `{"dependencies":{"valid":{"properties":{"mode":{"type":"string"}},"required":["mode"]}},` +
				`"properties":{"mode":{"type":"string"},"target":{"type":"string"}},"type":"object"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Portable(json.RawMessage(tc.in))
			if p := Problems(out); len(p) != 0 {
				t.Fatalf("Problems(out) = %q (out = %s)", p, out)
			}
			if string(out) != tc.want {
				t.Fatalf("Portable =\n  %s\nwant\n  %s", out, tc.want)
			}
		})
	}
}

func TestPortableScopesUndefinedRequiredToSameInstanceAndKeepsOneOfFallback(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "nested property combinator inside allOf does not drop outer allOf",
			in: `{"type":"object","properties":{"id":{"type":"string"}},"allOf":[{"properties":{"links":{"type":"array","items":{` +
				`"type":"object","properties":{"url":{"type":"string"},"num":{"type":"string"}},` +
				`"oneOf":[{"required":["url"]},{"required":["num"]}]}}},"required":["links"]}]}`,
			want: `{"allOf":[{"properties":{"links":{"items":{"properties":{"num":{"type":"string"},"url":{"type":"string"}},"type":"object"},"type":"array"}},"required":["links"]}],` +
				`"properties":{"id":{"type":"string"}},"type":"object"}`,
		},
		{
			name: "nested property undefined required inside standalone oneOf keeps oneOf intact",
			in: `{"oneOf":[{"type":"object","properties":{"filter":{"type":"object","properties":{"ok":{"type":"string"}},"required":["ok","ghost"]}},"required":["filter"]},` +
				`{"type":"string"}]}`,
			want: `{"oneOf":[{"properties":{"filter":{"properties":{"ok":{"type":"string"}},"required":["ok"],"type":"object"}},"required":["filter"],"type":"object"},` +
				`{"type":"string"}]}`,
		},
		{
			name: "oneOf constrained fallback survives when sibling anyOf collapses to tautology",
			in: `{"type":"object","oneOf":[{"type":"object","properties":{"mode":{"type":"string"}},"required":["mode","ghost"]},` +
				`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}],` +
				`"anyOf":[{"required":["goal"]}]}`,
			want: `{"anyOf":[{"properties":{"mode":{"type":"string"}},"required":["mode"],"type":"object"},` +
				`{"properties":{"query":{"type":"string"}},"required":["query"],"type":"object"}],"type":"object"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Portable(json.RawMessage(tc.in))
			if p := Problems(out); len(p) != 0 {
				t.Fatalf("Problems(out) = %q (out = %s)", p, out)
			}
			if string(out) != tc.want {
				t.Fatalf("Portable =\n  %s\nwant\n  %s", out, tc.want)
			}
		})
	}
}
