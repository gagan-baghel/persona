package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgyNodeConfigureSkipsOnColdStartDBFailureAndRetriesAfterConnect(t *testing.T) {
	ctx := context.Background()
	st, setFail := settingFailing()
	setFail(settingsKey)
	f := newFakeHub()
	f.hello.Assistant.MachineID, f.hello.Assistant.Machines = "mac", []string{"mac"}
	d := newFleetDevs()
	d.add("mac", "Mac")
	s := New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Devices: d})

	// Cold-start DB failure before any valid read must not push default Enabled=true.
	if call, ok := s.agyNodeConfigureCall(ctx, "mac"); ok {
		t.Fatalf("expected agyNodeConfigureCall to skip on cold-start DB failure, got %+v", call)
	}
	s.syncAgyIdleCompactionToNodes(ctx)
	if calls := d.callsTo("mac", "node.configure"); len(calls) != 0 {
		t.Fatalf("syncAgyIdleCompactionToNodes pushed %d calls on cold-start DB failure, want 0", len(calls))
	}

	// Recover DB with agy_idle_auto_compact=false.
	off := false
	setFail()
	if err := st.PutSetting(ctx, settingsKey, Settings{MachineID: "mac", AgyIdleAutoCompact: &off}); err != nil {
		t.Fatal(err)
	}
	s.prefs.profile.Expire()

	call, ok := s.agyNodeConfigureCall(ctx, "mac")
	if !ok {
		t.Fatal("expected agyNodeConfigureCall to succeed once DB recovered")
	}
	var payload struct {
		Policy *assistantwire.AgyIdleCompaction `json:"agy_idle_compaction"`
	}
	if err := json.Unmarshal(call.Params, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Policy == nil || payload.Policy.Enabled {
		t.Fatalf("connect policy = %+v, want Enabled=false", payload.Policy)
	}

	// agyNodeConfigureCall must not prematurely latch lastPolicy before RPC delivery,
	// so syncAgyIdleCompactionToNodes still pushes Enabled=false if the connect-time RPC timed out.
	s.syncAgyIdleCompactionToNodes(ctx)
	waitFor(t, "syncAgyIdleCompactionToNodes delivered", func() bool {
		return len(d.callsTo("mac", "node.configure")) == 1
	})
	calls := d.callsTo("mac", "node.configure")
	var synced struct {
		Policy *assistantwire.AgyIdleCompaction `json:"agy_idle_compaction"`
	}
	if err := json.Unmarshal(calls[0], &synced); err != nil {
		t.Fatal(err)
	}
	if synced.Policy == nil || synced.Policy.Enabled {
		t.Fatalf("synced policy = %+v, want Enabled=false", synced.Policy)
	}
}

func TestAgyIdleAutoCompactChangeIsAuditLogged(t *testing.T) {
	e := newSupervisedEnv(t, true)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(`{"agy_idle_auto_compact":false}`))
	req.Header.Set("X-Persona-Client", "test-audit-client")
	rec := httptest.NewRecorder()
	e.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	if got := e.logged("agy_idle_auto_compact changed: true -> false", "test-audit-client"); len(got) == 0 {
		t.Fatalf("missing audit log for agy_idle_auto_compact toggle; logs=%v", e.logged("agy_idle_auto_compact"))
	}
}

func TestSupervisedTasksQuietUnreadDefaultAndOptIn(t *testing.T) {
	ctx := context.Background()
	e := newSupervisedEnv(t, true)

	// Verify API view default is false (upstream behavior 100% preserved).
	getView := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		e.s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant = %d %s", rec.Code, rec.Body.String())
		}
		var view map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	if v := getView()["supervised_tasks_quiet_unread"]; v != false {
		t.Fatalf("default supervised_tasks_quiet_unread = %v, want false", v)
	}

	// Create a leader-dispatched supervised task linked to supAgent, plus a manual unsupervised task linked to manualAgent.
	todo := e.task("lead1", "lead1")
	const manualAgent = "manual01"
	manualTodo, err := e.s.createTodo(ctx, "手动待办", "主人手建的任务", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.linkTodoAgent(ctx, manualTodo.ID, "mac", manualAgent, "手动任务", "/code/app", "claude"); err != nil {
		t.Fatal(err)
	}
	e.s.publish(ctx)

	doneRow := func(id string) proto.Session {
		return proto.Session{
			SessionID: id,
			MachineID: "mac",
			Cwd:       "/code/app",
			Status:    proto.StatusDone,
			UpdatedAt: time.Now().UTC(),
		}
	}
	rowByID := func(list []proto.Session, id string) proto.Session {
		t.Helper()
		for _, s := range list {
			if s.SessionID == id {
				return s
			}
		}
		t.Fatalf("session %q not found in decorated list", id)
		return proto.Session{}
	}

	// 1. Default (setting off): supervised task stays in StateUnread and todo.supervised is false.
	outOff := e.s.decorateInventory("mac", []proto.Session{doneRow(supAgent), doneRow(manualAgent)}, true)
	supOff := rowByID(outOff, supAgent)
	if supOff.State != proto.StateUnread {
		t.Fatalf("default mode supervised state = %q, want %q", supOff.State, proto.StateUnread)
	}
	if supOff.Todo == nil || supOff.Todo.Supervised {
		t.Fatalf("default mode supervised todo = %+v, want non-nil with Supervised=false", supOff.Todo)
	}

	// 2. Enable opt-in supervised_tasks_quiet_unread via PUT /api/v1/assistant.
	putRec := httptest.NewRecorder()
	e.s.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(`{"supervised_tasks_quiet_unread":true}`)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT supervised_tasks_quiet_unread = %d %s", putRec.Code, putRec.Body.String())
	}
	if v := getView()["supervised_tasks_quiet_unread"]; v != true {
		t.Fatalf("opt-in supervised_tasks_quiet_unread = %v, want true", v)
	}

	outOn := e.s.decorateInventory("mac", []proto.Session{doneRow(supAgent), doneRow(manualAgent)}, true)
	supOn := rowByID(outOn, supAgent)
	if supOn.State != proto.StateIdle {
		t.Fatalf("opt-in supervised state = %q, want %q", supOn.State, proto.StateIdle)
	}
	if supOn.Quiet {
		t.Fatal("opt-in supervised mode must not overload row.Quiet (which suppresses needs_you)")
	}
	if supOn.Todo == nil || !supOn.Todo.Supervised {
		t.Fatalf("opt-in supervised todo = %+v, want Supervised=true", supOn.Todo)
	}
	// Manual unsupervised todo stays in StateUnread.
	manOn := rowByID(outOn, manualAgent)
	if manOn.State != proto.StateUnread || (manOn.Todo != nil && manOn.Todo.Supervised) {
		t.Fatalf("manual unsupervised todo affected by opt-in: state=%q todo=%+v", manOn.State, manOn.Todo)
	}

	// 3. Escalations (PendingInteractions / StatusBlocked) MUST still surface in StateNeedsYou.
	blocked := doneRow(supAgent)
	blocked.Status = proto.StatusBlocked
	outBlocked := e.s.decorateInventory("mac", []proto.Session{blocked}, true)
	if got := rowByID(outBlocked, supAgent); got.State != proto.StateNeedsYou {
		t.Fatalf("blocked supervised task state = %q, want %q", got.State, proto.StateNeedsYou)
	}

	// 4. Owner direct reply surfaces the supervised task back into StateUnread.
	e.s.recordSessionUserMessageAt(ctx, "mac", supAgent, time.Now().UTC().Add(time.Second))
	outEngaged := e.s.decorateInventory("mac", []proto.Session{doneRow(supAgent)}, true)
	supEngaged := rowByID(outEngaged, supAgent)
	if supEngaged.State != proto.StateUnread {
		t.Fatalf("owner-replied supervised task state = %q, want %q", supEngaged.State, proto.StateUnread)
	}
	if supEngaged.Todo != nil && supEngaged.Todo.Supervised {
		t.Fatalf("owner-replied supervised task should clear Todo.Supervised: %+v", supEngaged.Todo)
	}

	// 5. Completed supervised task (when not owner-engaged) also stays quiet in CompletedTodo.
	e.s.fleet.mu.Lock()
	delete(e.s.fleet.engagement, [2]string{"mac", supAgent})
	e.s.fleet.mu.Unlock()
	doneAt := time.Now().UTC()
	e.s.todos.mu.Lock()
	if cur := e.s.todos.todos[todo.ID]; cur != nil {
		cur.DoneAt = &doneAt
		delete(e.s.todos.activeBySession, [2]string{"mac", supAgent})
	}
	e.s.todos.mu.Unlock()
	e.s.publish(ctx)
	outDone := e.s.decorateInventory("mac", []proto.Session{doneRow(supAgent)}, true)
	supDone := rowByID(outDone, supAgent)
	if supDone.State != proto.StateIdle {
		t.Fatalf("completed supervised task state = %q, want %q", supDone.State, proto.StateIdle)
	}
	if ct := supDone.CompletedTodo(); ct == nil || !ct.Supervised {
		t.Fatalf("completed supervised task CompletedTodo = %+v, want Supervised=true", ct)
	}
}

func TestSupervisedTasksQuietUnreadSettingsTool(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t, newFakeHub().withMachine())
	tool := settingsToolAs(ctx, s, "c1")
	if got, isErr := tool(`{"action":"get","key":"assistant.supervised_tasks_quiet_unread"}`); isErr || got != "false" {
		t.Fatalf("default get = %q err=%v, want false", got, isErr)
	}
	if out, isErr := tool(`{"action":"set","key":"assistant.supervised_tasks_quiet_unread","value":null}`); !isErr || strings.TrimSpace(out) == "" {
		t.Fatalf("invalid set null: out=%q isErr=%v", out, isErr)
	}
}
