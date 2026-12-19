//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestCoreWorkspaceRetentionSettings(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), pureCoreStore(t))
	read := func(method, body string, status int) taskworkspace.Retention {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/assistant", strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, s.managerIdentity())
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s settings: %d %s", method, w.Code, w.Body)
		}
		return pureCoreJSON[assistantView](t, w.Body.Bytes()).WorkspaceCleanupRetention
	}
	if got := read("GET", "", 200); got != "24h" {
		t.Fatalf("default retention = %s", got)
	}
	for _, value := range []taskworkspace.Retention{"off", "immediate", "12h", "24h", "72h", "168h"} {
		if got := read("PATCH", `{"workspace_cleanup_retention":"`+string(value)+`"}`, 200); got != value {
			t.Fatalf("retention PATCH = %s, want %s", got, value)
		}
	}
	read("PATCH", `{"workspace_cleanup_retention":"0h"}`, 400)
	if got := read("PUT", `{"notes":"Keep my policy"}`, 200); got != "168h" {
		t.Fatalf("an unrelated settings write dropped retention: %s", got)
	}
}

func TestCoreWorkspaceImmediateReclaimWakesOnClosure(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(taskRecoveryDatabase(t))
	h := newWorkspaceTestHarness(t, st)
	const id, op = "todo_reclaim_wake", "op_reclaim_wake"
	now := time.Now().UTC()
	mustDo(t, st.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Delivered work", Origin: "conv1", CreatedAt: now, UpdatedAt: now}))
	mustDo(t, st.PutSetting(ctx, taskworkspace.RetentionSettingKey, taskworkspace.RetentionSetting{Since: now, Override: "immediate"}))
	h.f.answerNode("task.workspace.capabilities", func(string, json.RawMessage) (any, error) {
		return taskworkspace.Capabilities{Capability: taskworkspace.Capability, EmptyRepositories: true, SafeReclaim: true}, nil
	})
	c := h.s.managedWorkspace()
	_, err := c.PrepareIntent(ctx, id, namingRequest{OperationID: op, MachineID: "box", Layout: "container", SelectedRepoIDs: []string{}}.intent())
	mustDo(t, err)
	h.f.answerNode("task.workspace.reclaim", func(_ string, raw json.RawMessage) (any, error) {
		req := pureCoreJSON[taskworkspace.Request](t, raw)
		r := *h.physical[req.OperationID]
		r.State, r.ReclaimAttempt = "removed", req.Reclaim.Attempt
		r.Cleanup = &taskworkspace.CleanupResult{Removed: true}
		return r, nil
	})
	loop, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); c.RunReclaim(loop, &h.s.todos.reclaimWake, time.Hour) }()
	t.Cleanup(func() { cancel(); <-done })
	e := &todoEnv{t: t, s: h.s, f: h.f}
	e.must("PATCH", "/api/v1/todos/"+id, `{"done":true}`)
	waitFor(t, "the close event to trigger reclaim", func() bool {
		r, err := st.TaskWorkspace(ctx, id, op)
		return err == nil && r != nil && r.State == "removed"
	})
}
