package assistantskills

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/agentprompt"
	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The task_plan tool's schema and the persona-work skill's task-plan.md agree: every argument and accepted workspace
// form is documented, and the enums are the ones the validators outside the assistant package accept. The checks that
// need the assistant package's own types and validators are its TestTaskPlanSchemaStructAndDocParity.
func TestTaskPlanSchemaMatchesItsDoc(t *testing.T) {
	type node struct {
		Enum       []string        `json:"enum"`
		Properties map[string]node `json:"properties"`
		Items      *node           `json:"items"`
	}
	var schema node
	if err := json.Unmarshal(prompts.Tool("task_plan").InputSchema, &schema); err != nil {
		t.Fatalf("unmarshal task_plan schema: %v", err)
	}
	const docPath = "builtin/persona-work/references/task-plan.md"
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	doc := string(raw)

	// Top-level properties from taskPlanFrom and agentwait.WaitDuration.
	top := slices.Sorted(maps.Keys(schema.Properties))
	if want := []string{"preview_parents", "supervisor", "tasks", "wait_seconds"}; !slices.Equal(top, want) {
		t.Fatalf("task_plan top-level schema properties = %v, want %v", top, want)
	}
	for _, field := range top {
		if !strings.Contains(doc, field) {
			t.Errorf("task-plan.md missing top-level argument %q", field)
		}
	}
	if schema.Properties["tasks"].Items == nil {
		t.Fatal("task_plan schema missing tasks.items")
	}
	props := schema.Properties["tasks"].Items.Properties
	for prop := range props {
		if !strings.Contains(doc, "`"+prop+"`") && !strings.Contains(doc, "`"+prop+":") {
			t.Errorf("task_plan schema property %q is not documented in %s", prop, docPath)
		}
	}
	for sub := range props["placement_constraints"].Properties {
		if !strings.Contains(doc, "`"+sub+"`") {
			t.Errorf("placement_constraints.%s is not documented in %s", sub, docPath)
		}
	}

	// Enums against the Go values and validators that own them.
	placement := props["placement_constraints"].Properties
	for _, e := range []struct {
		field     string
		got, want []string
		valid     func(string) bool // nil: the listed values are the whole contract
	}{
		{"placement_constraints.os", placement["os"].Enum, []string{"linux", "darwin", "windows"}, nil},
		{"placement_constraints.workload", placement["workload"].Enum, []string{"light", "standard", "heavy"}, nil},
		{"capability", props["capability"].Enum, []string{"readonly", "plan", "workspace", "full"},
			func(v string) bool { return launch.ParseCapability(v).IsOk() }},
		{"permission", props["permission"].Enum, proto.PermissionModes, nil},
		{"agy_mode", props["agy_mode"].Enum, []string{agentprompt.AgyModeBoost, agentprompt.AgyModeGoal, agentprompt.AgyModeTeamwork},
			agentprompt.ValidAgyMode},
		{"work_mode", props["work_mode"].Enum, []string{string(assistantwire.WorkModeExecute), string(assistantwire.WorkModeResearch),
			string(assistantwire.WorkModeCoordinate)}, func(v string) bool { return assistantwire.WorkMode(v).Valid() }},
		{"completion_mode", props["completion_mode"].Enum, []string{string(assistantwire.CompletionModeInherit),
			string(assistantwire.CompletionModeDraft), string(assistantwire.CompletionModeReady), string(assistantwire.CompletionModeLanded),
			string(assistantwire.CompletionModeVerified)}, func(v string) bool { return assistantwire.CompletionMode(v).Valid() }},
		{"speed", props["speed"].Enum, proto.Speeds, proto.ValidSpeed},
	} {
		if got, want := slices.Sorted(slices.Values(e.got)), slices.Sorted(slices.Values(e.want)); !slices.Equal(got, want) {
			t.Errorf("task_plan enum %s = %v, want %v", e.field, got, want)
		}
		for _, v := range e.got {
			if e.valid != nil && !e.valid(v) {
				t.Errorf("%s schema value %q rejected by its Go validator", e.field, v)
			}
		}
	}

	// Every workspace form TaskWorkspace accepts (the assistant package's test unmarshals the same list) is documented.
	for _, form := range []string{`"new"`, `"none"`, `"scratch"`, `{"none": true}`, `{"scratch": true}`,
		`{"new": {"branch": "task/example"}}`, `{"existing": "/path/to/checkout", "queue": false}`,
		`{"backend": {"operation_id": "op-example"}}`, `{"container": {"selected_repo_ids": ["repo-example"]}}`} {
		if !strings.Contains(doc, form) {
			t.Errorf("task-plan.md missing workspace form %s", form)
		}
	}
}
