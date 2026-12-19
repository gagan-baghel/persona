package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskWorkspaceShorthandAndExamples(t *testing.T) {
	for _, tc := range []struct {
		input string
		mode  string
	}{
		{`"none"`, WorkspaceModeNone},
		{`"scratch"`, WorkspaceModeScratch},
		{`{"none":true}`, WorkspaceModeNone},
		{`{"scratch":true}`, WorkspaceModeScratch},
		{`{"new":{"branch":"task/example"}}`, WorkspaceModeNew},
		{`{"existing":"/path/to/checkout","queue":false}`, WorkspaceModeExisting},
		{`{"backend":{"operation_id":"op-example"}}`, WorkspaceModeBackend},
		{`{"container":{"selected_repo_ids":["repo-example"]}}`, WorkspaceModeContainer},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var ws TaskWorkspace
			if err := json.Unmarshal([]byte(tc.input), &ws); err != nil || ws.Mode != tc.mode {
				t.Fatalf("workspace = %+v, err = %v; want %s", ws, err, tc.mode)
			}
			if tc.mode == WorkspaceModeNone || tc.mode == WorkspaceModeScratch {
				raw, err := json.Marshal(ws)
				if err != nil || string(raw) != `"`+tc.mode+`"` {
					t.Fatalf("canonical workspace = %s, err = %v", raw, err)
				}
			}
		})
	}
	for _, input := range []string{
		`{"none":false}`, `{"scratch":null}`, `{"none":"true"}`, `{"none":true,"scratch":true}`,
		`{"none":true,"existing":"/path/to/checkout"}`, `{"none":true,"queue":false}`,
		`{"none":false,"none":true}`, `{"scratch":true,"unknown":null}`, `"existing"`, `[]`,
		`{"new":"main"}`, `{"backend":{}}`, `{"container":{}}`,
	} {
		t.Run(input, func(t *testing.T) {
			var ws TaskWorkspace
			err := json.Unmarshal([]byte(input), &ws)
			if err == nil || !strings.Contains(err.Error(), `Examples: "none", "scratch", {"new":`) {
				t.Fatalf("want an invalid workspace error with examples, got %v", err)
			}
		})
	}
}

func TestTaskWorkspaceScratchJSONRoundTrip(t *testing.T) {
	for _, raw := range []string{`"scratch"`, `"new"`, `"none"`, `{"existing":"/code/app"}`, `{"existing":"/code/app","queue":true}`, `{"new":{"branch":"task/demo"}}`} {
		var cur TaskWorkspace
		if err := json.Unmarshal([]byte(raw), &cur); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if raw == `"scratch"` && cur.Mode != WorkspaceModeScratch {
			t.Fatalf("mode = %q, want %q", cur.Mode, WorkspaceModeScratch)
		}
		out, err := json.Marshal(cur)
		if err != nil || string(out) != raw {
			t.Fatalf("roundtrip %s -> %s, %v", raw, out, err)
		}
	}
	var space TaskWorkspace
	spaceRaw := `{"mode":"space","space":"example-space","target_subpath":"trips"}`
	if err := json.Unmarshal([]byte(spaceRaw), &space); err != nil || space.Mode != WorkspaceModeSpace ||
		space.Space != "example-space" || space.TargetSubpath != "trips" {
		t.Fatalf("unmarshal space: %+v %v", space, err)
	}
	if out, err := json.Marshal(space); err != nil || string(out) != spaceRaw {
		t.Fatalf("marshal space = %s, %v", out, err)
	}
	var bad TaskWorkspace
	if err := json.Unmarshal([]byte(`"unknown"`), &bad); err == nil {
		t.Fatal("accepted unknown string workspace mode")
	}
}
