//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
	"github.com/nwverse/persona/server/internal/workspacenaming/workspacenamingtest"
)

func TestTaskWorkspaceStartResultWindowsPaths(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cwd            func(string) string
		startError     string
		wantError      string
		lostReply      bool
		legacyMismatch bool
	}{
		{name: "native spelling", cwd: func(p string) string { return p }},
		{name: "forward slashes", cwd: func(p string) string { return strings.ReplaceAll(p, `\`, "/") }},
		{name: "trailing separator", cwd: func(p string) string { return p + `\` }},
		{name: "case and trailing separator", cwd: func(p string) string { return strings.ToLower(p) + `\` }},
		{name: "lost reply with trailing separator", cwd: func(p string) string { return p + `\` }, lostReply: true},
		{name: "retry repairs a legacy mismatch", cwd: func(p string) string { return p + `\` }, legacyMismatch: true, wantError: "task_workspace_result_mismatch"},
		{name: "source checkout is different", cwd: func(string) string { return `E:\code\app` }, wantError: "task_workspace_result_mismatch"},
		{name: "different drive", cwd: func(p string) string { return "D" + p[1:] }, wantError: "task_workspace_result_mismatch"},
		{name: "missing directory", cwd: func(string) string { return "" }, wantError: "task_workspace_result_mismatch"},
		{name: "real start failure", cwd: func(p string) string { return p }, startError: "launcher refused the start", wantError: "launcher refused the start"},
		{name: "lost reply with real failure", cwd: func(p string) string { return p + `\` }, lostReply: true, startError: "launcher refused the start", wantError: "task_workspace_operation_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newContainerTestHarness(t)
			ctx := t.Context()
			h.f.devices[0].Home = `C:\Users\example`
			h.f.nodes["task.workspace.capabilities"] = func(string, json.RawMessage) (any, error) {
				return taskworkspace.Capabilities{Capability: taskworkspace.Capability, Start: true, LocalGit: true}, nil
			}
			h.f.nodes["worktree.status"] = func(string, json.RawMessage) (any, error) {
				return proto.WorktreeStatus{Path: `E:\code\app`, Branch: "main"}, nil
			}
			h.f.nodes[taskworkspace.LocalSourceMethod] = func(string, json.RawMessage) (any, error) {
				return taskworkspace.LocalSource{Repository: &repositorywire.PreparationRepository{
					RepoID: "local", DirectoryAlias: "app", RequestedRef: repositorywire.RequestedRef{Kind: "branch", Value: "main"},
					Local: &repositorywire.LocalCheckout{CommonDir: `E:\code\app\.git`, Commit: strings.Repeat("a", 40)},
				}}, nil
			}
			h.f.nodes["workspace.naming.resolve"] = func(_ string, raw json.RawMessage) (any, error) {
				var source workspacenaming.Source // answered as a Windows node does, on any host (#22866)
				err := json.Unmarshal(raw, &source)
				return workspacenamingtest.WindowsPreview(source, `C:\Users\example`), err
			}
			start := h.f.nodes[devicewire.MethodStartBackendSession]
			h.f.nodes[devicewire.MethodStartBackendSession] = func(machine string, raw json.RawMessage) (any, error) {
				out, err := start(machine, raw)
				if err != nil {
					return nil, err
				}
				reply := out.(map[string]any)
				row := reply["session"].(proto.Session)
				row.Cwd, row.StartError = tc.cwd(row.Cwd), tc.startError
				row.StartedByPersona = true
				reply["session"] = row
				h.f.sessions[machine] = []proto.Session{row}
				if tc.legacyMismatch {
					return taskworkspace.Record{Error: taskworkspace.Failure("result_mismatch", "start", "", "", row.Cwd)}, nil
				}
				if tc.lostReply {
					return nil, rpc.ErrDropped
				}
				return reply, nil
			}
			args := json.RawMessage(`{"tasks":[{"title":"Isolated task","prompt":"Complete the task","machine":"box","cwd":"E:\\code\\app","permission":"bypassPermissions","workspace":{"new":{"branch":"fix/example"}}}]}`)
			if _, err := h.s.toolTaskPlan(ctx, "workspace-chat", args); err != nil {
				t.Fatal(err)
			}
			plan := readonlyFeedPlan(t, h.s, "workspace-chat")
			id := plan.Tasks[0].ReservedTodoID
			if _, err := h.s.startPlan(ctx, plan.ID, nil, false); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "workspace start result", func() bool {
				todo, ok := h.s.todoNow(id)
				return ok && (len(todo.Agents) > 0 || todo.StartError != "")
			})
			todo, _ := h.s.todoNow(id)
			if tc.wantError != "" {
				if !strings.Contains(todo.StartError, tc.wantError) || len(todo.Agents) != 0 {
					t.Fatalf("expected failed start %q: error=%q agents=%+v", tc.wantError, todo.StartError, todo.Agents)
				}
				if !tc.legacyMismatch {
					return
				}
				waitFor(t, "legacy failure saved on plan", func() bool {
					saved, err := h.s.loadPlan(ctx, plan.ID)
					return err == nil && saved.Tasks[0].Error != ""
				})
				if _, err := h.s.retryTask(ctx, id); err != nil {
					t.Fatal(err)
				}
				waitFor(t, "legacy failure adopts running Agent", func() bool {
					todo, _ := h.s.todoNow(id)
					return todo.DoneAt == nil && todo.StartError == "" && len(todo.Agents) == 1
				})
				todo, _ = h.s.todoNow(id)
			}
			if todo.StartError != "" || todo.DoneAt != nil || len(todo.Agents) != 1 {
				t.Fatalf("running Agent marked failed: error=%q done=%v agents=%+v", todo.StartError, todo.DoneAt, todo.Agents)
			}
			saved, err := h.s.loadPlan(ctx, plan.ID)
			if err != nil || saved.Tasks[0].Error != "" {
				t.Fatalf("stale plan error: %+v, %v", saved, err)
			}
			if h.startCalls != 1 {
				t.Fatalf("started %d Agents", h.startCalls)
			}
		})
	}
}
