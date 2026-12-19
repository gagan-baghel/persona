//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// poolRoutingFleet is two online computers that both run Claude Code and Codex, and the shared channel gw.
func poolRoutingFleet(t *testing.T) (*Service, http.Handler) {
	t.Helper()
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.devices = []Device{
		{ID: "m1", Name: "box-1", Online: true, Reachable: true, Home: "/home/u1"},
		{ID: "m2", Name: "box-2", Online: true, Reachable: true, Home: "/home/u2"},
	}
	f.sessions["m1"] = nil
	f.sessions["m2"] = nil
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"m2": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	if code, raw := launcherCall(t, s, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	return s, s
}

func resolvePool(t *testing.T, mux http.Handler, body string) proto.ExecutionPoolResolveResult {
	t.Helper()
	code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", body)
	if code != 200 {
		t.Fatalf("resolve %s = %d %s", body, code, raw)
	}
	var res proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// A candidate that names its launcher never starts under another one: a launcher that is gone blocks the candidate
// and the pool's next one is tried.
func TestExecutionPoolNamedLauncherIsNeverReplaced(t *testing.T) {
	needsPoolsModule(t)
	_, mux := poolRoutingFleet(t)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/gone", `{"launcher":"deleted-launcher"}`); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}
	res := resolvePool(t, mux, `{"pool":"gone"}`)
	if res.Verdict.Level != proto.CombinationBlocked || res.Reason != "no_ready_machine" {
		t.Fatalf("a pool whose only launcher is gone resolved to %s on %q (%s): %+v", res.Launcher, res.Machine, res.Reason, res.Verdict)
	}

	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/next", `{"candidates":[
		{"launcher":"deleted-launcher"},
		{"launcher":"gw-codex","spec":{"model":"m1"}}]}`); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}
	res = resolvePool(t, mux, `{"pool":"next"}`)
	if res.Machine == "" || res.Candidate != 1 || res.Launcher != "gw-codex" {
		t.Fatalf("the next candidate was not taken: candidate %d, launcher %q on %q", res.Candidate, res.Launcher, res.Machine)
	}
}

// A project route that names where its project runs holds while nothing is there.
func TestExecutionPoolProjectRouteToAnEmptyZone(t *testing.T) {
	needsPoolsModule(t)
	_, mux := poolRoutingFleet(t)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/coding", `{"spec":{"runtime":"codex","channel":"gw","model":"m1"}}`); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/topology", `{
		"zones": [{"id":"lab","name":"Lab","machines":[]}, {"id":"office","name":"Office","machines":["m2"]}],
		"project_routes": [{"id":"secret","name":"Secret","zone":"lab"}, {"id":"site","name":"Site","zone":"office"}]}`); code != 200 {
		t.Fatalf("save topology: %d %s", code, raw)
	}
	if res := resolvePool(t, mux, `{"pool":"coding","project":"secret"}`); res.Machine != "" || res.Reason != "no_ready_machine" {
		t.Fatalf("a project routed to an empty zone resolved to %q (%s)", res.Machine, res.Reason)
	}
	if res := resolvePool(t, mux, `{"pool":"coding","project":"site"}`); res.Machine != "m2" {
		t.Fatalf("a project routed to a zone resolved to %q, want m2", res.Machine)
	}
	if res := resolvePool(t, mux, `{"pool":"coding","project":"elsewhere"}`); res.Machine != "m1" {
		t.Fatalf("a project no route names resolved to %q, want m1", res.Machine)
	}
}

// A plan task in a pool runs on one of the pool's computers, in the mode the pool gave it.
func TestApplyTaskPoolStaysInsideThePool(t *testing.T) {
	needsPoolsModule(t)
	s, mux := poolRoutingFleet(t)
	ctx := context.Background()
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/only-m1", `{
		"member_mode":"explicit","machines":["m1"],
		"spec":{"runtime":"codex","channel":"gw","model":"m1"},"permission_mode":"plan"}`); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}

	outside := PlanTask{Pool: "only-m1", Machine: "box-2"}
	if err := s.applyTaskPool(ctx, &outside); err == nil {
		t.Fatalf("a task naming a computer outside its pool was placed on %q", outside.Machine)
	}

	none := ""
	inside := PlanTask{Pool: "only-m1", Machine: "box-1", MachinePolicy: machineFlexible, CallerPermission: &none}
	if err := s.applyTaskPool(ctx, &inside); err != nil {
		t.Fatal(err)
	}
	if inside.Machine != "m1" || inside.Launcher != "gw-codex" {
		t.Errorf("placed on %q with %q, want m1 with gw-codex", inside.Machine, inside.Launcher)
	}
	if inside.MachinePolicy != machineFixed {
		t.Errorf("machine_policy = %q: a detour could move the task to a computer outside its pool", inside.MachinePolicy)
	}
	if inside.Permission != proto.ModePlan || inside.CallerPermission == nil || *inside.CallerPermission != proto.ModePlan {
		t.Errorf("permission = %q, the start's own = %v: the start would not settle from the pool's mode", inside.Permission, inside.CallerPermission)
	}

	own := "acceptEdits"
	named := PlanTask{Pool: "only-m1", Permission: own, CallerPermission: &own}
	if err := s.applyTaskPool(ctx, &named); err != nil {
		t.Fatal(err)
	}
	if named.Permission != own || *named.CallerPermission != own {
		t.Errorf("a mode the task named was replaced: %q / %q", named.Permission, *named.CallerPermission)
	}
	readonly := PlanTask{Pool: "only-m1", Readonly: true, CallerPermission: &none}
	if err := s.applyTaskPool(ctx, &readonly); err != nil {
		t.Fatal(err)
	}
	if readonly.Permission != "" || *readonly.CallerPermission != "" {
		t.Errorf("a read-only task took the pool's mode: %q / %q", readonly.Permission, *readonly.CallerPermission)
	}
}

type cloneRepoTestStore struct {
	Store
	sets map[string]repository.TaskSet
}

func (c cloneRepoTestStore) TodoRepositories(_ context.Context, id string) (repository.TaskSet, error) {
	return c.sets[id], nil
}
func (c cloneRepoTestStore) CreateTodoWithRepositories(context.Context, db.TodoRow, repository.CreateBindings) error {
	return nil
}
func (c cloneRepoTestStore) SetTodoRepositories(context.Context, string, repository.SetInput) (repository.TaskSet, error) {
	return repository.TaskSet{}, nil
}
func (c cloneRepoTestStore) SetTodoRepositoryLinks(context.Context, string, string, repository.LinksInput) (repository.TaskSet, error) {
	return repository.TaskSet{}, nil
}

func TestApplyTaskPoolClonesOnPlacementConflictOrFails(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.devices = []Device{
		{ID: "m1", Name: "box-1", Online: true, Reachable: true, Home: "/home/u1"},
		{ID: "m2", Name: "box-2", Online: true, Reachable: true, Home: "/home/u2"},
	}
	f.sessions["m1"] = nil
	f.sessions["m2"] = nil
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"m2": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	if code, raw := launcherCall(t, s, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	if code, raw := launcherCall(t, s, "PUT", "/api/v1/execution/pools/only-m1", `{
		"member_mode":"explicit","machines":["m1"],
		"spec":{"runtime":"codex","channel":"gw","model":"m1"}}`); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}

	repoID := repository.Identity{Provider: "github", Path: "example/app", CanonicalURL: "https://github.com/example/app"}
	if err := s.store().PutSetting(ctx, repositoriesKey, repositoryDocument{
		Revision: 1,
		Repositories: []RepositoryBinding{{
			ID:       "repo_app",
			Identity: repoID,
			CloneURL: "https://github.com/example/app.git",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	wrappedStore := cloneRepoTestStore{
		Store: s.store(),
		sets: map[string]repository.TaskSet{
			"todo_clone": {
				TodoID: "todo_clone",
				Repositories: []repository.TaskRepository{{
					RepoID:        "repo_app",
					BindingOrigin: "explicit",
					SourceSnapshot: repository.SourceSnapshot{
						Identity: repoID,
						CloneURL: "https://github.com/example/app.git",
					},
				}},
			},
		},
	}
	s.setStore(func() Store { return wrappedStore })

	if f.nodes == nil {
		f.nodes = map[string]nodeAnswer{}
	}
	// 1. Without node-prepared workspace support on m1, a placement conflict fails closed.
	f.nodes["task.workspace.capabilities"] = func(string, json.RawMessage) (any, error) {
		return taskworkspace.Capabilities{}, nil
	}
	cannotClone := PlanTask{Pool: "only-m1", Machine: "m2", TodoID: "todo_clone", Cwd: "/home/u2/app"}
	if err := s.applyTaskPool(ctx, &cannotClone); err == nil {
		t.Fatal("expected pool placement conflict without node workspace support to fail closed")
	}

	// 2. When m1 supports node-prepared workspaces, the conflict resolves onto m1 with workspace.mode = "new".
	f.nodes["task.workspace.capabilities"] = func(machine string, _ json.RawMessage) (any, error) {
		if machine == "m1" {
			return taskworkspace.Capabilities{Capability: taskworkspace.Capability, LocalGit: true, Start: true}, nil
		}
		return taskworkspace.Capabilities{}, nil
	}
	canClone := PlanTask{Pool: "only-m1", Machine: "m2", TodoID: "todo_clone", Cwd: "/home/u2/app"}
	if err := s.applyTaskPool(ctx, &canClone); err != nil {
		t.Fatalf("applyTaskPool with cloneable repo: %v", err)
	}
	if canClone.Machine != "m1" || canClone.Workspace == nil || canClone.Workspace.Mode != workspaceNew {
		t.Fatalf("expected resolution onto m1 with workspace.mode=new, got machine=%q workspace=%+v", canClone.Machine, canClone.Workspace)
	}
}

// A candidate cannot name a launcher and a runtime that launcher does not run.
func TestExecutionPoolRejectsALauncherOfAnotherRuntime(t *testing.T) {
	needsPoolsModule(t)
	_, mux := poolRoutingFleet(t)
	for body, want := range map[string]int{
		`{"launcher":"gw-codex","spec":{"runtime":"codex","channel":"gw","model":"m1"}}`:  200,
		`{"launcher":"gw-codex","spec":{"model":"m1"}}`:                                   200,
		`{"launcher":"gw-codex","spec":{"runtime":"claude","channel":"gw","model":"m1"}}`: 400,
		// The same runtime on another channel: the pool would check one account and start on the other.
		`{"launcher":"gw-codex","spec":{"runtime":"codex","channel":"native:codex"}}`: 400,
	} {
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/coding", body); code != want {
			t.Errorf("PUT %s = %d %s, want %d", body, code, raw, want)
		}
	}
}
