package integration_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
)

func TestTasksGAUnseededLegacyDatabase(t *testing.T) {
	store := taskModulePostgresStore(t)
	const personal, workspace = "personal-todos", "task-workspace"
	for _, tc := range []struct {
		name string
		want assistant.ModuleSwitch
	}{
		{"inherit both modules", assistant.ModuleSwitch{Disabled: []string{}, Enabled: []string{personal, workspace}}},
		{"keep the Workspace opt-out", assistant.ModuleSwitch{Disabled: []string{workspace}, Enabled: []string{personal}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			mustSeedSetting(t, store.TruncateForTest(ctx))
			mustSeedSetting(t, store.PutSetting(ctx, "assistant", json.RawMessage(`{"todos_v2":false,"tasks_kernel":false}`)))
			if len(tc.want.Disabled) > 0 {
				mustSeedSetting(t, store.PutSetting(ctx, "modules", assistant.ModuleSwitch{Disabled: tc.want.Disabled}))
			}
			seedTaskModuleRows(t, store, `INSERT INTO todos (id, title, due_date) VALUES ('legacy-reminder', 'Pay rent', '2026-09-01');
				INSERT INTO assistant_outside_directions (direction_id) VALUES ('legacy-direction')`)
			checkTaskModuleBoot(t, store, tc.want.Enabled, &tc.want, true)

			seedTaskModuleRows(t, store, `DELETE FROM todos; DELETE FROM assistant_outside_directions`)
			checkTaskModuleBoot(t, store, tc.want.Enabled, &tc.want, true)
			var profile map[string]bool
			found, err := store.Setting(ctx, "assistant", &profile)
			mustSeedSetting(t, err)
			todosV2, hasTodosV2 := profile["todos_v2"]
			tasksKernel, hasTasksKernel := profile["tasks_kernel"]
			if !found || !hasTodosV2 || !hasTasksKernel || todosV2 || tasksKernel {
				t.Fatalf("stored Labs preferences after both boots = %v, want both false", profile)
			}
		})
	}
}
