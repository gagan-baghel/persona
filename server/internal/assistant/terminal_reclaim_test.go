//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestTerminalReclaimGrace(t *testing.T) {
	now := time.Now()
	ft, _, _ := idleArchiveTestSetup(t, now, nil)
	res := httptest.NewRecorder()
	ft.s.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/api/v1/assistant",
		strings.NewReader(`{"herdr_terminal_grace_minutes":5}`)))
	if res.Code != http.StatusOK {
		t.Fatalf("settings update: %d %s", res.Code, res.Body)
	}
	idle := int64(299)
	q := assistantwire.TerminalReclaimQuery{GraceSeconds: 1800, IdleSeconds: &idle}
	allowed := func() bool { return ft.s.terminalReclaimAllowed(t.Context(), "mac", q, now) }
	if allowed() {
		t.Fatal("pane was eligible before the configured grace period")
	}
	idle++
	if !allowed() {
		t.Fatal("pane was still ineligible after the configured grace period")
	}
	q.GraceOverride = true
	if allowed() {
		t.Fatal("app grace period overrode the node environment")
	}
}

func TestTerminalReclaimProtectsTaskAndAttention(t *testing.T) {
	now := time.Now()
	ft, _, row := idleArchiveTestSetup(t, now, nil)
	q := assistantwire.TerminalReclaimQuery{SessionID: wireids.SessionID(row.SessionID), GraceSeconds: 600}
	row.UpdatedAt = now.Add(-time.Hour)
	ft.d.setSessions("mac", []proto.Session{row})
	allowed := func() bool {
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		out, handled, err := ft.s.NodeRequest(t.Context(), "mac", assistantwire.NodeTerminalReclaim, raw)
		reply, ok := out.(assistantwire.TerminalReclaimReply)
		if err != nil || !handled || !ok {
			t.Fatalf("reclaim request: handled=%v, reply=%v, err=%v", handled, out, err)
		}
		return reply.Allowed
	}
	if !allowed() {
		t.Fatal("old session without a task or pending interaction must be eligible")
	}
	for _, body := range []string{`{"herdr_terminal_reclaim":false}`, `{"herdr_terminal_reclaim":true}`} {
		want := strings.Contains(body, "true")
		res := httptest.NewRecorder()
		ft.s.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body)))
		var view struct {
			Enabled *bool `json:"herdr_terminal_reclaim"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil || res.Code != http.StatusOK || view.Enabled == nil || *view.Enabled != want {
			t.Fatalf("settings update %s: %d %s", body, res.Code, res.Body)
		}
		if got := allowed(); got != want {
			t.Fatalf("terminal reclaim permission = %v after %s", got, body)
		}
		if got := ft.s.terminalReclaimAllowed(t.Context(), "mac", assistantwire.TerminalReclaimQuery{GraceSeconds: 600}, now); got != want {
			t.Fatalf("terminal reclaim permission without a session ID = %v after %s", got, body)
		}
	}
	for _, state := range []string{proto.StateNeedsYou, proto.StateWorking} {
		row.State = state
		ft.d.setSessions("mac", []proto.Session{row})
		if allowed() {
			t.Fatalf("%s session was eligible", state)
		}
	}
	row.State = proto.StateUnknown
	ft.d.setSessions("mac", []proto.Session{row})
	task := &Todo{ID: "review", Agents: []TodoAgent{{MachineID: "mac", SessionID: row.SessionID}}}
	ft.s.todos.todos = map[string]*Todo{task.ID: task}
	if allowed() {
		t.Fatal("session linked to an open task was eligible")
	}
	task.DoneAt = &now
	if allowed() {
		t.Fatal("recently completed task's session was eligible")
	}
	old := now.Add(-time.Hour)
	task.DoneAt = &old
	if !allowed() {
		t.Fatal("session from a completed task past the grace period must be eligible")
	}
}

func TestTerminalReclaimKeepsAgentAwaitingOwnerVerification(t *testing.T) {
	s, _, task := acceptedForUserCheck(t)
	if task.Supervision.state(task) != reviewUserCheck || len(task.Agents) == 0 {
		t.Fatal("fixture must be awaiting owner verification with a linked agent")
	}
	agent := task.Agents[0]
	q := assistantwire.TerminalReclaimQuery{SessionID: wireids.SessionID(agent.SessionID), GraceSeconds: 600}
	if s.terminalReclaimAllowed(t.Context(), agent.MachineID, q, time.Now().Add(time.Hour)) {
		t.Fatal("agent awaiting owner verification must stay past the grace period")
	}
}

func TestTerminalReclaimAfterOrdinaryArchive(t *testing.T) {
	ft, row := closeTestService(t, func(s *proto.Session) {
		s.UpdatedAt = time.Now().Add(-time.Hour)
	})
	q := assistantwire.TerminalReclaimQuery{SessionID: wireids.SessionID(row.SessionID), GraceSeconds: 600}
	ctx := t.Context()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/mac/"+row.SessionID+"/archive", nil).WithContext(ctx)
	req.Header.Set(RoleHeader, roleFull)
	res := httptest.NewRecorder()
	ft.s.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("archive failed: %d %s", res.Code, res.Body)
	}
	archived, found, err := ft.s.archivedRow(ctx, "mac", row.SessionID)
	if err != nil || !found || !archived.Archived || archived.ArchiveChangedAt == nil {
		t.Fatalf("archive did not record its time: %v", err)
	}
	if ft.s.terminalReclaimAllowed(ctx, "mac", q, archived.ArchiveChangedAt.Add(time.Minute)) {
		t.Fatal("recently archived session was eligible")
	}
	if !ft.s.terminalReclaimAllowed(ctx, "mac", q, archived.ArchiveChangedAt.Add(time.Hour)) {
		t.Fatal("archived session past the grace period must be eligible")
	}
}

func TestTerminalReclaimAfterTaskCancellation(t *testing.T) {
	ft, row := closeTestService(t, func(s *proto.Session) {
		s.UpdatedAt = time.Now().Add(-time.Hour)
	})
	s, ctx := ft.s, t.Context()
	setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
	task, err := s.createTodo(ctx, "Disposable task", "Check the result", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.linkTodoAgent(ctx, task.ID, "mac", row.SessionID, row.Title, "/code", "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := runJSON(t, s, "conv1", "task_review", map[string]any{
		"todo_id": task.ID, "verdict": "cancelled", "note": "No longer needed",
	}); err != nil {
		t.Fatal(err)
	}
	done := todoNow(s, task.ID).DoneAt
	if done == nil {
		t.Fatal("cancellation did not close the task")
	}
	q := assistantwire.TerminalReclaimQuery{SessionID: wireids.SessionID(row.SessionID), GraceSeconds: 600}
	if s.terminalReclaimAllowed(ctx, "mac", q, done.Add(time.Minute)) {
		t.Fatal("recently cancelled task's session was eligible")
	}
	if !s.terminalReclaimAllowed(ctx, "mac", q, done.Add(time.Hour)) {
		t.Fatal("session from a cancelled task past the grace period must be eligible")
	}
}
