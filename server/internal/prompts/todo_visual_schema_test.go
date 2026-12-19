package prompts

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/jsonsubset"
	"github.com/nwverse/persona/server/internal/proto"
)

// agentTodoVisualTool is todo_visual as the manager lists it to an Agent: the same WireTools call over
// assistantwire.AgentToolNames that Service.AgentTools makes.
func agentTodoVisualTool(t *testing.T) proto.Tool {
	t.Helper()
	for _, tool := range WireTools(assistantwire.AgentToolNames, false) {
		if tool.Name == "todo_visual" {
			return tool
		}
	}
	t.Fatal("todo_visual is not in the Agent tool catalog")
	return proto.Tool{}
}

// serverAcceptsTodoVisual mirrors the checks visual.validate runs on a todo_visual write (UI v14 View, then the
// assistant view rules with the summary as fallback).
func serverAcceptsTodoVisual(raw string) error {
	view, err := wire.DecodeCheckedViewJSON([]byte(raw))
	if err != nil {
		return err
	}
	view.Fallback = "summary"
	return wire.CheckAssistantView(&view)
}

// TestTodoVisualSchemaCarriesTheViewContract pins #29214: the input schema an Agent sees must itself reject the
// shapes the server refuses (a canvas wrapper, a section with rows but no items, a component without type), so
// the first write is well formed. Its own minimal example must pass both the schema and the server.
func TestTodoVisualSchemaCarriesTheViewContract(t *testing.T) {
	tool := agentTodoVisualTool(t)
	schema, err := jsonsubset.Compile(tool.InputSchema)
	if err != nil {
		t.Fatalf("compile todo_visual input_schema: %v", err)
	}
	marker := "Minimal: "
	var viewSchema struct {
		Properties struct {
			View struct {
				Description string `json:"description"`
			} `json:"view"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool.InputSchema, &viewSchema); err != nil {
		t.Fatal(err)
	}
	type viewCase struct {
		name         string
		view         string
		schemaOK     bool
		serverOK     bool
		schemaReason string
	}
	var cases []viewCase
	desc := viewSchema.Properties.View.Description
	if at := strings.Index(desc, marker); at < 0 {
		t.Errorf("view description has no %q example: %s", marker, desc)
	} else {
		var example json.RawMessage
		if err := json.NewDecoder(strings.NewReader(desc[at+len(marker):])).Decode(&example); err != nil {
			t.Errorf("view description example is not JSON: %v", err)
		} else {
			cases = append(cases, viewCase{"described example", string(example), true, true, ""})
		}
	}
	cases = append(cases, []viewCase{
		{"table rows inside items", `{"sections":[{"items":[{"type":"table","columns":[{"title":"Step"},{"title":"State"}],"rows":[["Tests","pass"]]}]}]}`, true, true, ""},
		{"canvas wrapper", `{"canvas":{"sections":[{"items":[{"type":"text","text":"x"}]}]}}`, false, false, "sections"},
		{"section rows without items", `{"sections":[{"title":"Status","rows":[["Tests","pass"]]}]}`, false, false, "items"},
		{"component without type", `{"sections":[{"items":[{"text":"x"}]}]}`, false, false, "type"},
		// The server stores an empty section; the schema still steers the Agent to put something in it.
		{"empty items", `{"sections":[{"items":[]}]}`, false, true, "items"},
	}...)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := `{"view":` + tc.view + `,"summary":"Tests pass.","expected_hash":"rev"}`
			v, err := jsonsubset.Decode([]byte(input))
			if err != nil {
				t.Fatal(err)
			}
			got := jsonsubset.Validate(schema, v)
			if tc.schemaOK && got != "" {
				t.Errorf("exposed schema rejects %s: %s", tc.view, got)
			}
			if !tc.schemaOK {
				if got == "" {
					t.Errorf("exposed schema accepts %s, which the Agent must not send", tc.view)
				} else if !strings.Contains(got, tc.schemaReason) {
					t.Errorf("exposed schema rejects %s for %q, want a %q reason", tc.view, got, tc.schemaReason)
				}
			}
			if err := serverAcceptsTodoVisual(tc.view); (err == nil) != tc.serverOK {
				t.Errorf("server check of %s = %v, want ok=%v", tc.view, err, tc.serverOK)
			}
		})
	}
}

// TestTodoVisualSchemaSameInEveryLanguage: the View contract is part of the schema in every language a tool
// definition is rendered in, not only the default one.
func TestTodoVisualSchemaSameInEveryLanguage(t *testing.T) {
	want := string(agentTodoVisualTool(t).InputSchema)
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		if got := string(Tool("todo_visual", lang).InputSchema); got != want {
			t.Errorf("todo_visual input_schema in %s differs from the Agent catalog's:\n%s\nwant\n%s", lang, got, want)
		}
	}
}
