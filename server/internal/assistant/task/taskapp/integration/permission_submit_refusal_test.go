package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// task_plan refuses, when it is submitted, a plan whose Start card would show a task nobody can start, and names what
// the task's computer does take; it no longer refuses a task its card can start. These are the review's cases (a plain
// Codex task with capability=full, the refusal text for workspace and plan, a task that names only a permission mode,
// a machine-free task where no computer can start it), on real Postgres.

// multiDevicePermHub answers launchers.list per computer.
type multiDevicePermHub struct {
	*permTestHub
	perDevice map[string][]proto.Launcher
}

func (h *multiDevicePermHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == w.DeviceLaunchersList {
		var in struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(p.Params, &in)
		if in.Source == proto.ExternalLauncherSource {
			return json.Marshal(models.LauncherListing{Source: proto.ExternalLauncherSource, Launchers: []proto.Launcher{}})
		}
		h.mu.Lock()
		list := slices.Clone(h.perDevice[p.Device])
		h.mu.Unlock()
		if len(list) > 0 {
			return json.Marshal(map[string]any{"launchers": list})
		}
	}
	return h.permTestHub.DeviceCall(ctx, p)
}

func setupMultiDevicePermService(t *testing.T, hub *multiDevicePermHub, adm map[string]any) *assistant.Service {
	t.Helper()
	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id":    "server",
		"main":          "conv1",
		"done_delay_ms": 1,
	}); err != nil {
		t.Fatal(err)
	}
	if adm != nil {
		if err := database.PutSetting(t.Context(), "assistant.admission", adm); err != nil {
			t.Fatal(err)
		}
	}
	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return database },
		Logf:  safeTestLogf(t),
	})
	t.Cleanup(svc.Close)
	return svc
}

func savedPlanIDs(t *testing.T, svc *assistant.Service) []string {
	t.Helper()
	body := permHTTP(t, svc, http.MethodGet, "/api/v1/task-plans", nil, "", http.StatusOK)
	var list struct {
		Plans []struct {
			ID string `json:"id"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range list.Plans {
		ids = append(ids, p.ID)
	}
	return ids
}

func planReview(t *testing.T, svc *assistant.Service, planID string) w.PlanPermissionReview {
	t.Helper()
	raw := permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/permission-preview", map[string]any{}, "", http.StatusOK)
	var rev w.PlanPermissionReview
	if err := json.Unmarshal(raw, &rev); err != nil {
		t.Fatal(err)
	}
	return rev
}

func refusedPlan(t *testing.T, svc *assistant.Service, hub *permTestHub, err error, out string, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("task_plan accepted a task its card cannot start: %s", out)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal = %q, want it to say %q", err, want)
		}
	}
	if ids := savedPlanIDs(t, svc); len(ids) != 0 {
		t.Fatalf("a refused plan was saved: %v", ids)
	}
	if starts := hub.startedList(); len(starts) != 0 {
		t.Fatalf("a refused plan started %v", starts)
	}
}

// A Codex launcher with Full access and a task that names capability=full and no permission mode: the task settles Full
// access, its card can start it, and it starts in bypassPermissions. It used to settle the hub's default mode, which
// its card could not confirm, and task_plan then refused it saying it should ask for Full access.
func TestTaskPlanCapabilityFullStartsCodexInFullAccess(t *testing.T) {
	hub := newPermTestHub(proto.Launcher{Name: "codex", Agent: "codex"})
	svc, _ := setupPermService(t, hub)
	out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{
		"tasks": []map[string]any{{
			"title": "Codex full work", "prompt": "Run full access", "machine": "box", "cwd": "/code/app",
			"launcher": "codex", "capability": "full", "role": "worker", "done_when": []string{"Done"},
		}},
	})
	if err != nil {
		t.Fatalf("task_plan refused a Codex task with capability=full: %v", err)
	}
	ids := savedPlanIDs(t, svc)
	if len(ids) != 1 {
		t.Fatalf("plans = %v (%s)", ids, out)
	}
	rev := planReview(t, svc, ids[0])
	if p := rev.Permissions[0]; rev.ReadyCount != 1 || p.Reason != "" || p.Effective != proto.ModeBypass || p.Agent != "codex" {
		t.Fatalf("card review = %+v, want Codex ready in %s", rev, proto.ModeBypass)
	}
	permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+ids[0]+"/permission-start", map[string]any{"permissions": rev.Permissions}, "", http.StatusOK)
	waitWorkspaceCond(t, "Codex Full access start", func() bool { return len(hub.startedList()) == 1 })
	if got := hub.startedList()[0]["permission_mode"]; got != proto.ModeBypass {
		t.Fatalf("started in %v, want %s", got, proto.ModeBypass)
	}
}

// The refusal names the capability the task asked, as asked (plan, not readonly), and everything the computer's
// launcher takes, Full access included where the card would offer only what the capability asked allows.
func TestTaskPlanRefusalNamesWhatTheComputerTakes(t *testing.T) {
	t.Run("workspace on Codex", func(t *testing.T) {
		hub := newPermTestHub(proto.Launcher{Name: "codex", Agent: "codex"})
		svc, _ := setupPermService(t, hub)
		out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{
			"tasks": []map[string]any{{
				"title": "Journal", "prompt": "Write a journal", "machine": "box", "cwd": "/code/app",
				"launcher": "codex", "capability": "workspace", "role": "worker", "done_when": []string{"Done"},
			}},
		})
		refusedPlan(t, svc, hub, err, out, "task 1: ", "codex on box runs Codex", "default (capability=workspace)",
			"capability=readonly (plan), capability=full (bypassPermissions)")
	})
	t.Run("plan on a Codex launcher without plan", func(t *testing.T) {
		hub := newPermTestHub(proto.Launcher{Name: "codex", Agent: "codex", PermissionModes: proto.PermissionModeSetOf(proto.ModeBypass)})
		svc, _ := setupPermService(t, hub)
		out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{
			"tasks": []map[string]any{{
				"title": "Plan work", "prompt": "Plan changes", "machine": "box", "cwd": "/code/app",
				"launcher": "codex", "capability": "plan", "role": "worker", "done_when": []string{"Done"},
			}},
		})
		refusedPlan(t, svc, hub, err, out, "task 1: ", "plan (capability=plan)", "capability=full (bypassPermissions)")
		if strings.Contains(err.Error(), "capability=readonly") {
			t.Fatalf("refusal = %q names readonly for a task that asked capability=plan", err)
		}
	})
}

// A plan with one task nobody can start is refused whole: nothing is saved or started. A task that names only a
// permission mode (no capability) is judged too: Codex cannot confirm a named default.
func TestTaskPlanRefusesAWholePlanForOneUnstartableTask(t *testing.T) {
	t.Run("a named capability", func(t *testing.T) {
		hub := newPermTestHub(
			proto.Launcher{Name: "claude", Agent: "claude"},
			proto.Launcher{Name: "codex", Agent: "codex", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault)},
		)
		svc, _ := setupPermService(t, hub)
		out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{"tasks": []map[string]any{
			{"title": "T1 valid full", "prompt": "Do 1", "machine": "box", "launcher": "claude", "capability": "full", "workspace": "scratch", "role": "worker", "done_when": []string{"Done"}},
			{"title": "T2 bad codex full", "prompt": "Do 2", "machine": "box", "launcher": "codex", "capability": "full", "cwd": "/code/app", "role": "worker", "done_when": []string{"Done"}},
			{"title": "T3 valid workspace", "prompt": "Do 3", "machine": "box", "launcher": "claude", "capability": "workspace", "cwd": "/code/app", "role": "worker", "done_when": []string{"Done"}},
		}})
		refusedPlan(t, svc, hub, err, out, "task 2: ", "bypassPermissions (capability=full)", "Persona can confirm no start there")
	})
	t.Run("a named permission mode", func(t *testing.T) {
		hub := newPermTestHub(
			proto.Launcher{Name: "claude", Agent: "claude"},
			proto.Launcher{Name: "codex", Agent: "codex"},
		)
		svc, _ := setupPermService(t, hub)
		out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{"tasks": []map[string]any{
			{"title": "T1 perm-only", "prompt": "Do 1", "machine": "box", "launcher": "codex", "permission": proto.ModeDefault, "cwd": "/code/app", "role": "worker", "done_when": []string{"Done"}},
			{"title": "T2 valid named cap", "prompt": "Do 2", "machine": "box", "launcher": "claude", "capability": "full", "workspace": "scratch", "role": "worker", "done_when": []string{"Done"}},
		}})
		refusedPlan(t, svc, hub, err, out, "task 1: ", "codex on box runs Codex", "default (permission source: explicit)", "capability=full (bypassPermissions)")
	})
}

// A hub-side launcher entry still decides by its agent: a herdr-hosted Claude Code one with a listed set starts in
// Full access, while a Codex one whose list lacks Allow all is refused.
func TestTaskPlanCapabilityWithLauncherOverride(t *testing.T) {
	t.Run("herdr Claude Code with listed modes starts in Full access", func(t *testing.T) {
		hub := newPermTestHub(proto.Launcher{Name: "claude", DisplayName: "Claude Code"})
		hub.devices[1].Engine = proto.EngineHerdr
		hub.hello.Models.Launchers = map[string][]w.ConfiguredLauncher{"box": {{
			Launcher:  proto.Launcher{Name: "claude-team", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault, "acceptEdits")},
			AgentType: "claude",
		}}}
		svc, _ := setupPermService(t, hub)
		planID := createPlanID(t, svc, []map[string]any{{
			"title": "Override Claude", "prompt": "Run task", "machine": "box", "cwd": "/code/app", "launcher": "claude-team", "capability": "full",
		}})
		rev := planReview(t, svc, planID)
		if p := rev.Permissions[0]; rev.ReadyCount != 1 || p.Reason != "" || p.Effective != proto.ModeBypass || p.Launcher != "claude-team" || p.Agent != "claude" {
			t.Fatalf("herdr custom Claude Code review = %+v", rev)
		}
		permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/permission-start", map[string]any{"permissions": rev.Permissions}, "", http.StatusOK)
		waitWorkspaceCond(t, "custom Claude Code start", func() bool { return len(hub.startedList()) == 1 })
		if got := hub.startedList()[0]["permission_mode"]; got != proto.ModeBypass {
			t.Fatalf("started in %v, want %s", got, proto.ModeBypass)
		}
	})
	t.Run("a Codex entry without Allow all is refused", func(t *testing.T) {
		hub := newPermTestHub(proto.Launcher{Name: "claude", Agent: "claude"})
		hub.hello.Models.Launchers = map[string][]w.ConfiguredLauncher{"box": {{
			Launcher:  proto.Launcher{Name: "codex-capped", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault)},
			AgentType: "codex",
		}}}
		svc, _ := setupPermService(t, hub)
		out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title": "Override Codex", "prompt": "Run task", "machine": "box", "cwd": "/code/app", "launcher": "codex-capped", "capability": "full",
			"role": "worker", "done_when": []string{"Done"},
		}}})
		refusedPlan(t, svc, hub, err, out, "codex-capped on box", "bypassPermissions (capability=full)")
	})
}

// The original report's shape: a task that names neither a capability nor a permission mode, on Codex, with the hub's
// default mode. Codex's own settings decide a mode Persona cannot confirm there, as they do without the card, so the
// card shows the task as the Agent's own settings and starts it instead of leaving a pending row nobody can start.
func TestTaskPlanHubDefaultOnCodexStartsFromItsCard(t *testing.T) {
	hub := newPermTestHub(proto.Launcher{Name: "codex", Agent: "codex"})
	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id": "server", "main": "conv1", "done_delay_ms": 1, "default_permission_mode": proto.ModeDefault,
	}); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t)})
	t.Cleanup(svc.Close)
	planID := createPlanID(t, svc, []map[string]any{{
		"title": "Hub default", "prompt": "Run task", "machine": "box", "cwd": "/code/app", "launcher": "codex",
	}})
	rev := planReview(t, svc, planID)
	if p := rev.Permissions[0]; rev.ReadyCount != 1 || rev.BlockedCount != 0 || p.Reason != "" || p.Source != "native" {
		t.Fatalf("card review = %+v, want the task ready on the Agent's own settings", rev)
	}
	permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/permission-start", map[string]any{"permissions": rev.Permissions}, "", http.StatusOK)
	waitWorkspaceCond(t, "Codex start from the card", func() bool { return len(hub.startedList()) == 1 })
}

// A machine-free task where no computer it may go to can start it is refused when it is submitted, whatever computers
// are offline: the card would place it on one that cannot, and it used to be saved as an unverified row.
func TestTaskPlanRefusesAMachineFreeTaskNoComputerStarts(t *testing.T) {
	base := newPermTestHub()
	base.devices = []assistant.Device{
		{ID: "server", Name: "Server", Home: "/home/server", Online: true, Reachable: true},
		{ID: "box1", Name: "Box1", Home: "/home/me", Online: true, Reachable: true, ScratchWorkspace: true, ClaudeVersion: "2.1.0"},
		{ID: "offline-box", Name: "Offline", Home: "/home/me", Online: false, Reachable: false},
	}
	hub := &multiDevicePermHub{
		permTestHub: base,
		perDevice: map[string][]proto.Launcher{
			"server": {{Name: "codex", Agent: "codex", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault)}},
			"box1":   {{Name: "codex", Agent: "codex", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault)}},
		},
	}
	svc := setupMultiDevicePermService(t, hub, map[string]any{"enabled": true})
	out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title": "Flexible full offline peer", "prompt": "Run full", "cwd": "/code/app",
		"launcher": "codex", "capability": "full", "permission": proto.ModeBypass, "role": "worker", "done_when": []string{"Done"},
	}}})
	refusedPlan(t, svc, base, err, out, "task 1: no computer this task may go to can start it", "bypassPermissions (capability=full)")
}

// An explicit capability=readonly is judged too: a read-only task that waits for the owner's Start (here an outward
// owner step) on a Codex launcher whose list has no plan mode is refused, naming capability=readonly as asked.
func TestTaskPlanRefusesReadonlyWhereNoPlanModeStarts(t *testing.T) {
	hub := newPermTestHub(proto.Launcher{Name: "codex", Agent: "codex", PermissionModes: proto.PermissionModeSetOf(proto.ModeBypass)})
	svc, _ := setupPermService(t, hub)
	out, err := runToolOn(t, svc, "server", "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title": "Read", "prompt": "Read the code", "machine": "box", "cwd": "/code/app", "launcher": "codex", "capability": "readonly",
		"readonly": true, "role": "worker", "goal": "Findings", "owner_step": "outward",
	}}})
	refusedPlan(t, svc, hub, err, out, "task 1: ", "plan (capability=readonly)", "capability=full (bypassPermissions)")
}
