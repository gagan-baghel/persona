//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func TestCoreTaskToolLoading(t *testing.T) {
	ft := newFleetTest(t)
	ft.f.hello.Assistant.MachineID = "mac"
	s := ft.s
	setSettings(t, s, func(v *Settings) {
		v.Main = "main0001"
		v.Leaders = []string{"lead0001"}
		v.ToolFolding = ptr(false) // exercise DeferLoading marks
		v.TasksKernel.state = labsOff
		v.TodosV2 = new(false)
	})
	discover := func(ctx context.Context, session string) []proto.Tool {
		t.Helper()
		in, err := json.Marshal(map[string]any{"assistant": true, "session_id": session})
		if err != nil {
			t.Fatal(err)
		}
		list := visibilityDiscovery(t, s, ctx, string(in))
		return list.Tools
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	main, leader := discover(ctx, "main0001"), discover(ctx, "lead0001")
	for _, name := range toolfold.TaskKernelToolNames {
		if !toolListed(main, name) || !toolListed(leader, name) || !s.isOwnTool(ctx, name) {
			t.Errorf("Task Kernel tool %s is unavailable", name)
		}
	}
	taskEager := []string{"task_create", "task_get", "task_list", "task_update"}
	taskDeferred := []string{"agent_archive", "agent_supervise", "agent_transfer", "direction_name",
		"task_scope", "todo_get", "todo_list", "todo_update", "todo_create"}
	for _, tc := range []struct {
		role        string
		tools       []proto.Tool
		legacyEager []string
	}{
		{"main", main, toolfold.LegacyCoreTools},
		{"leader", leader, slices.Concat(toolfold.LegacyCoreTools, toolfold.LegacyLeaderCoreTools)},
	} {
		t.Run(tc.role, func(t *testing.T) {
			var want []string
			for _, tool := range tc.tools {
				if slices.Contains(tc.legacyEager, tool.Name) && tool.Name != toolfold.SettingsToolName && !slices.Contains(taskDeferred, tool.Name) {
					want = append(want, tool.Name)
				}
			}
			for _, name := range []string{"todo_create", "todo_get", "todo_list", "todo_update", "todo_split", "todo_merge", "todo_external_run"} {
				if !toolListed(tc.tools, name) || !s.isOwnTool(ctx, name) {
					t.Errorf("legacy tool %s is unavailable", name)
				}
			}
			want = append(want, taskEager...)
			slices.Sort(want)
			var got []string
			for _, tool := range tc.tools {
				if !tool.DeferLoading {
					got = append(got, tool.Name)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("Task Kernel on: eager tools = %v, want %v", got, want)
			}
		})
	}

	// A consumer without tool discovery uses all of the same definitions.
	catalog := s.withToolLoading(ctx, "main0001", main, false)
	for i, tool := range catalog {
		if tool.DeferLoading || tool.Name != main[i].Name {
			t.Errorf("non-deferred catalog entry %d: %s (deferred=%v)", i, tool.Name, tool.DeferLoading)
		}
	}
	setSettings(t, s, func(v *Settings) { v.LoadAllTools = ptr(true) })
	full := discover(ctx, "main0001")
	for _, tool := range full {
		if tool.DeferLoading {
			t.Errorf("load_all_tools deferred %s", tool.Name)
		}
	}
	if len(full) != len(main) || !toolListed(full, "task_list") || !toolListed(full, "todo_create") {
		t.Fatal("load_all_tools changed the visible inventory")
	}
}
