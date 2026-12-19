//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// A scheduled task that inherits Main chat's launcher on the assistant's own computer follows the same recovery
// policy as Main chat: a launcher missing from one discovery snapshot gets a bounded fresh read, and only a substitute
// listed in that computer's launcher_recovery may replace it. The saved default never changes.
func TestScheduledTaskRecoversInheritedDefaultLauncher(t *testing.T) {
	fastLauncherBudget(t)
	for _, tc := range []struct {
		name         string
		recovers     bool
		emptyCatalog bool
		fallbacks    []string
		wantLauncher string
		wantModel    string
		wantEffort   string
		override     ModelBinding
	}{
		{name: "refresh recovers the default before substitution", recovers: true, fallbacks: []string{"standby"}, wantLauncher: "primary-shell", wantModel: "primary-model", wantEffort: "low"},
		{name: "refresh recovers the default from an empty catalog", recovers: true, emptyCatalog: true, wantLauncher: "primary-shell", wantModel: "primary-model", wantEffort: "low"},
		{name: "configured substitute runs its own defaults", fallbacks: []string{"standby"}, wantLauncher: "standby"},
		{name: "unconfigured substitute is refused"},
		{name: "explicit task binding keeps its own launcher and model", fallbacks: []string{"standby"}, override: ModelBinding{Provider: "launcher.standby", Model: "task-model", Effort: "low", PermissionMode: "plan"}, wantLauncher: "standby", wantModel: "task-model", wantEffort: "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := readyHub()
			f.zshrc = map[string][]proto.Launcher{"server": {{Name: "primary-shell", Agent: "claude", Source: "zshrc"}}}
			s := newTestService(t, f)
			task := schedule.Task{ID: "job", Prompt: "Check files", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true}
			if tc.wantLauncher == "standby" && tc.override == (ModelBinding{}) {
				task.StartGrant = &schedule.StartGrant{Basis: task.GrantBasis(), Kinds: []string{"server|example|edit"}}
			}
			setTasks(s, task)
			if tc.override != (ModelBinding{}) {
				setModel(t, s, "task."+task.ID, tc.override)
			}
			binding := ModelBinding{Provider: "launcher.primary-shell", Model: "primary-model", Effort: "low", PermissionMode: "plan"}
			setModel(t, s, "assistant", binding)
			// Keep the main conversation ready independently of the launcher's temporary absence for the task.
			setModel(t, s, models.PurposeMain, ModelBinding{Provider: "launcher.claude"})
			f.setHello(func(h *Hello) {
				h.Models.LauncherRecovery = map[string]LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"primary-shell": tc.fallbacks}}}
			})
			// An earlier discovery identified the alias as a Claude Code launcher, so a substitute's kind can be checked.
			s.models().ZshrcLaunchers(t.Context(), true, "server")
			var refreshed atomic.Bool // the fake hub holds its own lock while it answers
			f.answerNode(DeviceLaunchersList, func(machine string, raw json.RawMessage) (any, error) {
				var args struct{ Refresh bool }
				if err := json.Unmarshal(raw, &args); err != nil {
					return nil, err
				}
				launchers := []proto.Launcher{}
				if !tc.emptyCatalog {
					launchers = append(launchers, proto.Launcher{Name: "standby", Agent: "claude", Source: "zshrc"})
				}
				if machine == "server" && args.Refresh {
					refreshed.Store(true)
					if tc.recovers {
						launchers = append(launchers, proto.Launcher{Name: "primary-shell", Agent: "claude", Source: "zshrc"})
					}
				}
				return map[string]any{"launchers": launchers}, nil
			})
			s.models().InvalidateLauncherListCache("server")

			now := time.Now()
			got, err := s.schedule().RunTask(task, now, now, false, false)
			if tc.override == (ModelBinding{}) && !refreshed.Load() {
				t.Error("a missing inherited launcher did not prompt fresh discovery")
			}
			if tc.wantLauncher == "" {
				if err == nil || f.sent() != 0 {
					t.Fatalf("expected a refusal without a configured substitute, got sends=%d err=%v", f.sent(), err)
				}
			} else {
				if err != nil || got.MachineID != "server" || f.sent() != 1 {
					t.Fatalf("expected one dispatch to server, got machine=%q sends=%d err=%v", got.MachineID, f.sent(), err)
				}
				p := f.lastSend(t)
				if task.StartGrant != nil {
					if p["new_session_id"] != nil {
						t.Error("the temporary substitute used the normal route's grant")
					}
					stored, _ := taskByID(s, task.ID)
					if stored.StartGrant == nil || stored.StartGrant.Basis != task.StartGrant.Basis {
						t.Error("launcher recovery changed the stored grant")
					}
				}
				model, _ := p["model"].(string)
				effort, _ := p["effort"].(string)
				if p["launcher"] != tc.wantLauncher || model != tc.wantModel || effort != tc.wantEffort || p["permission_mode"] != "plan" {
					t.Errorf("sent launcher/model/effort/permission = %v/%q/%q/%v, want %s/%q/%q/plan", p["launcher"], model, effort, p["permission_mode"], tc.wantLauncher, tc.wantModel, tc.wantEffort)
				}
			}
			if current := modelRecordOf(t, s, "assistant"); current.Binding != binding {
				t.Errorf("recovery changed the saved default: %+v", current)
			}
		})
	}
}
