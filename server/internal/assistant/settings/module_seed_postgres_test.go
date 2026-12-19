package settings

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestTaskModuleSeedPostgres(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	st, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	for _, tc := range []struct {
		name         string
		legacyTodo   bool
		directions   string
		disabled     []string
		kernelWasOff bool
		wantEnabled  []string
		wantSeeded   bool
	}{
		{name: "fresh database", wantSeeded: true},
		{name: "undated personal todo", legacyTodo: true, wantEnabled: []string{personalTodosModule}, wantSeeded: true},
		{name: "saved direction without notes", directions: savedDirectionWithoutNotes, wantEnabled: []string{taskWorkspaceModule}, wantSeeded: true},
		{
			name: "explicit personal opt-out survives workspace inheritance", legacyTodo: true, directions: savedDirectionWithoutNotes,
			disabled: []string{personalTodosModule}, wantEnabled: []string{taskWorkspaceModule}, wantSeeded: true,
		},
		{
			name: "direction read error", directions: `[]`, wantEnabled: []string{taskWorkspaceModule},
		},
		{
			name: "first enabled boot after kernel was off", legacyTodo: true, directions: savedDirectionWithoutNotes,
			kernelWasOff: true, wantEnabled: []string{personalTodosModule, taskWorkspaceModule}, wantSeeded: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if err := st.TruncateForTest(ctx); err != nil {
				t.Fatal(err)
			}
			if tc.legacyTodo {
				now := time.Now().UTC()
				if err := st.CreateTodo(ctx, db.TodoRow{ID: "todo_checklist", Title: "Buy stamps", CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.directions != "" {
				if err := st.PutSetting(ctx, DirectionsKey, json.RawMessage(tc.directions)); err != nil {
					t.Fatal(err)
				}
			}
			if len(tc.disabled) > 0 {
				if err := st.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Disabled: tc.disabled}); err != nil {
					t.Fatal(err)
				}
			}
			var saved db.ModuleSwitch
			if _, err := st.Setting(ctx, db.ModulesSettingKey, &saved); err != nil {
				t.Fatal(err)
			}
			if tc.kernelWasOff {
				assertSeedModules(t, SeedModuleSwitch(ctx, st, saved, false, false, t.Logf))
				assertTaskModuleSeeded(t, st, false)
			}
			got := SeedModuleSwitch(ctx, st, saved, true, false, t.Logf)
			assertSeedModules(t, got, tc.wantEnabled...)
			if !slices.Equal(got.Disabled, tc.disabled) {
				t.Fatalf("disabled modules = %v, want %v", got.Disabled, tc.disabled)
			}
			assertTaskModuleSeeded(t, st, tc.wantSeeded)

			wantStored := tc.wantEnabled
			if !tc.wantSeeded {
				wantStored = nil
			}
			var persisted db.ModuleSwitch
			if found, err := st.Setting(ctx, db.ModulesSettingKey, &persisted); err != nil || found != (len(wantStored)+len(tc.disabled) > 0) {
				t.Fatalf("read persisted switch: found %v, error %v", found, err)
			}
			assertSeedModules(t, persisted, wantStored...)
			if !slices.Equal(persisted.Disabled, tc.disabled) {
				t.Fatalf("persisted disabled modules = %v, want %v", persisted.Disabled, tc.disabled)
			}
		})
	}
}
