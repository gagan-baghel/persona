package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type reopenDeadlockHub struct {
	*settleIntegrationHub
	startMu         sync.Mutex
	nextSess        int
	onDeviceCall    func(context.Context, assistant.DeviceCall)
	afterDeviceCall func(assistant.DeviceCall)
}

func (h *reopenDeadlockHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	h.startMu.Lock()
	hook, after := h.onDeviceCall, h.afterDeviceCall
	h.startMu.Unlock()
	if hook != nil {
		hook(ctx, p)
	}
	if p.Method == "sessions.exists" {
		var args struct {
			SessionID string `json:"session_id"`
		}
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &args)
		h.resumeFakeHub.mu.Lock()
		exists := false
		for _, s := range h.resumeFakeHub.sessions[p.Device] {
			if s.SessionID == args.SessionID {
				exists = true
				break
			}
		}
		h.resumeFakeHub.mu.Unlock()
		return json.Marshal(map[string]any{"exists": exists})
	}
	if p.Method == assistantwire.DeviceSessionStart {
		h.startMu.Lock()
		h.nextSess++
		sid := fmt.Sprintf("wrk-reopen-%04d", h.nextSess)
		h.startMu.Unlock()
		var args map[string]any
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &args)
		cwd, _ := args["cwd"].(string)
		if cwd == "" {
			cwd = "/code/app"
		}
		sess := proto.Session{
			SessionID: sid, MachineID: p.Device, Agent: "claude",
			Status: proto.StatusIdle, State: proto.StateIdle, Cwd: cwd,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			UpdatedAt:    time.Now().UTC(), Rev: 10,
		}
		h.resumeFakeHub.mu.Lock()
		h.resumeFakeHub.sessions[p.Device] = append(h.resumeFakeHub.sessions[p.Device], sess)
		h.resumeFakeHub.mu.Unlock()
		return json.Marshal(map[string]any{"session": sess, "session_id": sid})
	}
	raw, err := h.settleIntegrationHub.DeviceCall(ctx, p)
	if after != nil {
		after(p)
	}
	return raw, err
}

func (h *reopenDeadlockHub) setJudge(reply string, fail bool) {
	h.settleIntegrationHub.mu.Lock()
	h.settleIntegrationHub.judgeReply = reply
	if fail {
		h.settleIntegrationHub.judgeStatus = http.StatusBadGateway
	} else {
		h.settleIntegrationHub.judgeStatus = 0
	}
	h.settleIntegrationHub.mu.Unlock()
}

func (h *reopenDeadlockHub) setNoJudgeModel() {
	h.resumeFakeHub.mu.Lock()
	h.hello.Models.AI = ai.Config{}
	h.resumeFakeHub.mu.Unlock()
}

type reopenTodoSnapshot struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	DoneAt     *time.Time `json:"done_at"`
	ReopenedAt *time.Time `json:"reopened_at"`
	Phase      string     `json:"phase"`
	Check      *struct {
		Verdict   string    `json:"verdict"`
		Reason    string    `json:"reason"`
		At        time.Time `json:"at"`
		WorkSince time.Time `json:"work_since"`
	} `json:"check"`
	Brief *struct {
		CompletionReportedAt *time.Time `json:"completion_reported_at"`
		Log                  []struct {
			Kind    string    `json:"kind"`
			RoundID string    `json:"round_id"`
			Source  string    `json:"source"`
			At      time.Time `json:"at"`
		} `json:"log"`
	} `json:"brief"`
	Supervision *struct {
		Supervisor string     `json:"supervisor"`
		State      string     `json:"state"`
		Round      int        `json:"round"`
		ResumedAt  *time.Time `json:"resumed_at"`
		Progress   *struct {
			Kind string    `json:"kind"`
			Text string    `json:"text"`
			At   time.Time `json:"at"`
		} `json:"progress"`
		Reviews []struct {
			At      string `json:"at"`
			Verdict string `json:"verdict"`
		} `json:"reviews"`
	} `json:"supervision"`
	Agents []struct {
		MachineID  string     `json:"machine_id"`
		SessionID  string     `json:"session_id"`
		ReleasedAt *time.Time `json:"released_at"`
	} `json:"agents"`
}

func readReopenTodo(t *testing.T, s *assistant.Service, id string) reopenTodoSnapshot {
	t.Helper()
	code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", code, body)
	}
	var resp struct {
		Todos []reopenTodoSnapshot `json:"todos"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode todos: %v (%s)", err, body)
	}
	for _, td := range resp.Todos {
		if td.ID == id {
			return td
		}
	}
	t.Fatalf("todo %s not found in %s", id, body)
	return reopenTodoSnapshot{}
}

func completionEventsCount(td reopenTodoSnapshot) int {
	if td.Brief == nil {
		return 0
	}
	n := 0
	for _, e := range td.Brief.Log {
		if e.Kind == "completion" {
			n++
		}
	}
	return n
}

func setupReopenDeadlockEnv(t *testing.T, judgeReply string) (*assistant.Service, *reopenDeadlockHub, *db.DB, string, string) {
	t.Helper()
	database := openIsolatedManagerDB(t)
	ctx := t.Context()
	if err := database.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":    "server",
		"main":          "main0001",
		"done_delay_ms": 1,
	}); err != nil {
		t.Fatal(err)
	}
	base := newSettleIntegrationHub(t, judgeReply)
	hub := &reopenDeadlockHub{settleIntegrationHub: base}
	hub.setSessions("server", proto.Session{
		SessionID: "main0001", MachineID: "server", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant",
	})
	devs := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: base}
	s := assistant.New(assistant.Options{
		Hub: hub, Devices: devs, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
	})
	t.Cleanup(s.Close)

	todoID, sid := startPlannedReopenTask(t, s, "Fix supervision state machine", nil)
	now := time.Now().UTC()
	hub.setItems(sid, closedClaudeItems(now, "turn-1", "Round one complete.")...)
	setBoxSessions(s, hub, boxSession(sid, proto.StatusIdle, proto.StateIdle, 10, now, nil))
	return s, hub, database, todoID, sid
}

func startPlannedReopenTask(t *testing.T, s *assistant.Service, title string, existingIDs map[string]bool) (string, string) {
	t.Helper()
	res, err := runToolOn(t, s, "server", "main0001", "task_plan", map[string]any{
		"tasks": []map[string]any{{
			"title":          title,
			"role":           "worker",
			"goal":           title,
			"prompt":         title,
			"machine":        "box",
			"cwd":            "/code/app",
			"workspace":      "none",
			"why":            "repo lives on box",
			"done_when":      []string{"tests pass"},
			"expect_minutes": 30,
		}},
	})
	if err != nil {
		t.Fatalf("task_plan(%s): %v (%s)", title, err, res)
	}
	if planID := cleanupPlanID.FindString(res); planID != "" {
		code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
		if code != http.StatusOK && code != http.StatusConflict {
			t.Fatalf("start plan %s = %d: %s", planID, code, body)
		}
	}
	var todoID, sid string
	waitUntil(t, "planned task agent link: "+title, func() bool {
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var list struct {
			Todos []reopenTodoSnapshot `json:"todos"`
		}
		if json.Unmarshal(body, &list) != nil {
			return false
		}
		for _, td := range list.Todos {
			if existingIDs[td.ID] || len(td.Agents) == 0 {
				continue
			}
			todoID = td.ID
			sid = td.Agents[0].SessionID
			return todoID != "" && sid != ""
		}
		return false
	})
	return todoID, sid
}

type fleetDrainCanary struct {
	todoID string
	sid    string
	rev    int64
}

func newFleetDrainCanary(t *testing.T, s *assistant.Service, hub *reopenDeadlockHub, mainTodoID string) *fleetDrainCanary {
	t.Helper()
	todoID, sid := startPlannedReopenTask(t, s, "Fleet queue drain canary", map[string]bool{mainTodoID: true})
	c := &fleetDrainCanary{todoID: todoID, sid: sid, rev: 1}
	now := time.Now().UTC()
	// Keep an open transcript turn on the canary so transient Idle edges never settle or mutate the
	// canary's turn ledger between consecutive drains.
	hub.setItems(sid, proto.Item{ID: "u-canary-0", Role: "user", Kind: proto.KindText, Text: "Canary ready.", TS: now})
	s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: sid})
	return c
}

// waitOffQueueRead runs trigger and waits deterministically for an off-queue DeviceSessionItems
// call on targetSID to finish (signaled via hub.afterDeviceCall rather than polling).
func waitOffQueueRead(t *testing.T, hub *reopenDeadlockHub, targetSID string, trigger func()) {
	t.Helper()
	done := make(chan struct{})
	var once sync.Once
	hub.startMu.Lock()
	prev := hub.afterDeviceCall
	hub.afterDeviceCall = func(p assistant.DeviceCall) {
		if prev != nil {
			prev(p)
		}
		if p.Device == "box" && p.Method == assistantwire.DeviceSessionItems {
			raw, _ := json.Marshal(p.Params)
			if strings.Contains(string(raw), targetSID) {
				once.Do(func() { close(done) })
			}
		}
	}
	hub.startMu.Unlock()
	defer func() {
		hub.startMu.Lock()
		hub.afterDeviceCall = prev
		hub.startMu.Unlock()
	}()
	trigger()
	waitChan(t, "off-queue DeviceSessionItems for "+targetSID, 10*time.Second, done)
}

// drain queues a deterministic working edge on the canary session behind any prior box sessions.changed
// events and waits until the canary todo observes phase=="working", proving the single FIFO fleet queue
// has finished processing every earlier event on box.
func (c *fleetDrainCanary) drain(t *testing.T, s *assistant.Service, hub *reopenDeadlockHub, mainSess proto.Session) {
	t.Helper()
	if _, err := runAgentToolOn(t, s, "box", c.sid, "report_to_supervisor", map[string]any{
		"kind": "progress", "text": "canary reset", "phase": "done",
	}); err != nil {
		t.Fatalf("canary reset phase: %v", err)
	}
	now := time.Now().UTC()
	c.rev++
	setBoxSessions(s, hub, mainSess, boxSession(c.sid, proto.StatusIdle, proto.StateIdle, c.rev, now, nil))
	c.rev++
	setBoxSessions(s, hub, mainSess, boxSession(c.sid, proto.StatusWorking, proto.StateWorking, c.rev, now.Add(time.Millisecond), nil))
	waitUntil(t, "fleet queue drained via canary", func() bool {
		return readReopenTodo(t, s, c.todoID).Phase == "working"
	})
}

func closedClaudeItems(at time.Time, turnKey, reply string) []proto.Item {
	return []proto.Item{
		{ID: "u-" + turnKey, Role: "user", Kind: proto.KindText, Text: "Work on task", TS: at.Add(-2 * time.Second)},
		{ID: "a-" + turnKey, Role: "assistant", Kind: proto.KindText, Text: reply, TS: at.Add(-time.Second)},
		{ID: turnKey, Role: "system", Kind: "turn_duration", TS: at, TurnDuration: &proto.TurnDuration{DurationMS: 1000, Source: "claude_turn_duration", TurnID: turnKey}},
	}
}

func boxSession(sid, status, state string, rev int64, at time.Time, comp *proto.Compaction) proto.Session {
	return proto.Session{
		SessionID: sid, MachineID: "box", Agent: "claude",
		Status: status, State: state, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		UpdatedAt:    at, Rev: rev, Compaction: comp,
	}
}

func setBoxSessions(s *assistant.Service, hub *reopenDeadlockHub, sessions ...proto.Session) {
	hub.setSessions("box", sessions...)
	raw, _ := json.Marshal(map[string]any{"sessions": sessions})
	s.NodeEvent("box", "sessions.changed", raw)
}

func setBoxSession(s *assistant.Service, hub *reopenDeadlockHub, sid, status, state string, rev int64, at time.Time, comp *proto.Compaction) proto.Session {
	sess := boxSession(sid, status, state, rev, at, comp)
	setBoxSessions(s, hub, sess)
	return sess
}

// Root cause A: reopening an accepted task (by agent_send or PATCH {done:false}) preserves
// acceptanceStands until the new round is judged, while allowing the new round's done report
// to append a completion to brief.log, advance completion_reported_at, be judged to pending_review,
// and be accepted cleanly.
func TestReopenAfterAcceptedRecordsBriefCompletionAndJudgesNewRound(t *testing.T) {
	for _, via := range []string{"agent_send", "patch_reopen"} {
		t.Run(via, func(t *testing.T) {
			s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
			ctx := t.Context()
			ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

			// Round 1 completes, reports done, judged -> pending_review -> accepted.
			s.TurnStarted(ctx, ref)
			if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
				"kind": "done", "text": "Round 1 finished",
			}); err != nil {
				t.Fatalf("round 1 report_to_supervisor: %v", err)
			}
			runDoneCheck(t, s, todoID)
			if _, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Round 1 accepted", "checks": acceptChecks(),
			}); err != nil {
				t.Fatalf("round 1 accept: %v", err)
			}
			before := readReopenTodo(t, s, todoID)
			if before.DoneAt == nil || before.Supervision.State != "accepted" || completionEventsCount(before) != 1 || before.Brief.CompletionReportedAt == nil {
				t.Fatalf("after round 1 accept: %+v brief=%+v", before.Supervision, before.Brief)
			}
			firstCompletionAt := *before.Brief.CompletionReportedAt

			// Reopen the accepted task.
			if via == "agent_send" {
				if _, err := runToolOn(t, s, "server", "main0001", "agent_send", map[string]any{
					"machine": "box", "session_id": sid, "text": "Please also clean up the edge case",
				}); err != nil {
					t.Fatalf("agent_send reopen: %v", err)
				}
			} else {
				code, body := resumeHTTPJSON(t, s, http.MethodPatch, "/api/v1/todos/"+todoID, map[string]any{"done": false})
				if code != http.StatusOK {
					t.Fatalf("PATCH reopen = %d: %s", code, body)
				}
			}

			reopened := readReopenTodo(t, s, todoID)
			if reopened.DoneAt != nil || reopened.ReopenedAt == nil {
				t.Fatalf("expected reopened open todo, got done_at=%v reopened_at=%v", reopened.DoneAt, reopened.ReopenedAt)
			}
			// Prior acceptance stands until the new round is judged.
			if reopened.Supervision.State != "accepted" {
				t.Fatalf("reopen dropped standing accepted state: got %q, want accepted", reopened.Supervision.State)
			}
			if len(reopened.Supervision.Reviews) == 0 || reopened.Supervision.Reviews[len(reopened.Supervision.Reviews)-1].Verdict != "accepted" {
				t.Fatalf("reopen lost prior accepted review history: %+v", reopened.Supervision.Reviews)
			}

			// New round starts, calls report_to_supervisor(done), stops, and gets judged -> pending_review.
			t2 := time.Now().UTC().Add(time.Second)
			setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 20, t2, nil)
			s.TurnStarted(ctx, ref)
			if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
				"kind": "done", "text": "Edge case cleaned up and verified",
			}); err != nil {
				t.Fatalf("round 2 report_to_supervisor: %v", err)
			}
			hub.setItems(sid, closedClaudeItems(t2.Add(time.Second), "turn-2", "Edge case cleaned up and verified.")...)
			setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 25, t2.Add(time.Second), nil)
			hub.setJudge(`{"verdict":"done","reason":"round 2 done"}`, false)
			s.TurnEnded(ctx, ref)

			waitUntil(t, "round 2 judged pending_review", func() bool {
				cur := readReopenTodo(t, s, todoID)
				return cur.Supervision != nil && cur.Supervision.State == "pending_review" &&
					cur.Supervision.ResumedAt == nil && cur.Check != nil && cur.Check.Verdict == "done"
			})
			after := readReopenTodo(t, s, todoID)
			if completionEventsCount(after) < 2 {
				t.Fatalf("reopened round did not append completion to brief.log: %+v", after.Brief)
			}
			if after.Brief.CompletionReportedAt == nil || !after.Brief.CompletionReportedAt.After(firstCompletionAt) {
				t.Fatalf("completion_reported_at did not advance: before=%v after=%v", firstCompletionAt, after.Brief.CompletionReportedAt)
			}
			if _, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Round 2 accepted", "checks": acceptChecks(),
			}); err != nil {
				t.Fatalf("round 2 accept failed: %v", err)
			}
		})
	}
}

// Root cause B: report_to_supervisor(done) on a resumed round closes the loop (judged or lifted
// when the judge cannot run) when the Agent is stopped with no judgment pending/running, while
// genuinely running work, open transcript turns, and newly delivered agent_send remain refused.
func TestResumedDoneReportAndStoppedAgentDoNotDeadlockAccept(t *testing.T) {
	t.Run("done_report_on_resumed_round_judges_and_accepts", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		// Round 1 reaches pending_review with a first completion recorded.
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Round 1 finished",
		}); err != nil {
			t.Fatalf("round 1 report: %v", err)
		}
		runDoneCheck(t, s, todoID)
		first := readReopenTodo(t, s, todoID)
		if first.Supervision.State != "pending_review" || completionEventsCount(first) != 1 {
			t.Fatalf("after round 1: %+v brief=%+v", first.Supervision, first.Brief)
		}
		firstCompAt := *first.Brief.CompletionReportedAt

		// Resumed round starts -> agent reports done -> agent stops without TurnEnded delivering a fresh judgment.
		t2 := time.Now().UTC().Add(2 * time.Second)
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Resumed round finished",
		}); err != nil {
			t.Fatalf("resumed round report: %v", err)
		}
		hub.setItems(sid, closedClaudeItems(t2, "turn-2", "Resumed round finished.")...)
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 30, t2, nil)
		hub.setJudge(`{"verdict":"done","reason":"resumed round done"}`, false)

		// Even before a sweep runs, task_review(accepted) reconciles the stopped resumed round,
		// judges it (check.verdict set), records the new completion, and accepts.
		mid := readReopenTodo(t, s, todoID)
		if completionEventsCount(mid) != 2 || mid.Brief.CompletionReportedAt == nil || !mid.Brief.CompletionReportedAt.After(firstCompAt) {
			t.Fatalf("resumed round done report did not append completion: %+v", mid.Brief)
		}
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Resumed round verified", "checks": acceptChecks(),
		}); err != nil {
			t.Fatalf("task_review accepted after stopped resumed done report failed: %v (%s)", err, res)
		}
		final := readReopenTodo(t, s, todoID)
		if final.DoneAt == nil || final.Supervision.State != "accepted" || final.Check == nil || final.Check.Verdict != "done" {
			t.Fatalf("expected closed accepted todo with check.verdict=done, got done_at=%v sup=%+v check=%+v", final.DoneAt, final.Supervision, final.Check)
		}
	})

	t.Run("judge_unavailable_does_not_refuse_stopped_agent_forever", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		s.TurnStarted(ctx, ref)
		runDoneCheck(t, s, todoID)

		// Resumed round reports done, agent stops, and judge model is unconfigured.
		t2 := time.Now().UTC().Add(2 * time.Second)
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Confirmed complete",
		}); err != nil {
			t.Fatalf("resumed report: %v", err)
		}
		hub.setNoJudgeModel()
		hub.setItems(sid, closedClaudeItems(t2, "turn-2", "Confirmed complete.")...)
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 35, t2, nil)

		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Verified without judge", "checks": acceptChecks(),
		}); err != nil {
			t.Fatalf("stopped agent with unavailable judge deadlocked accept: %v (%s)", err, res)
		}
		if cur := readReopenTodo(t, s, todoID); cur.DoneAt == nil || cur.Supervision.State != "accepted" {
			t.Fatalf("expected closed accepted todo, got %+v", cur)
		}
	})

	t.Run("genuinely_running_round_still_refuses_accepted", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		s.TurnStarted(ctx, ref)
		runDoneCheck(t, s, todoID)

		// A genuinely new round is actively running (StatusWorking) and unjudged.
		t2 := time.Now().UTC().Add(2 * time.Second)
		hub.setItems(sid,
			proto.Item{ID: "u2", Role: "user", Kind: proto.KindText, Text: "Do additional work", TS: t2},
		)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 40, t2, nil)
		s.TurnStarted(ctx, ref)

		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Premature accept", "checks": acceptChecks(),
		}); err == nil || !strings.Contains(err.Error(), "new round of work") {
			t.Fatalf("expected refusal while genuinely new round is running, got res=%q err=%v", res, err)
		}
		if cur := readReopenTodo(t, s, todoID); cur.DoneAt != nil || cur.Supervision.ResumedAt == nil {
			t.Fatalf("refused accept mutated running task: done_at=%v sup=%+v", cur.DoneAt, cur.Supervision)
		}
	})

	t.Run("open_transcript_turn_and_delivered_send_stay_refused", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		s.TurnStarted(ctx, ref)
		runDoneCheck(t, s, todoID)

		// Resumed round reported done, then a new user prompt opened in the transcript while row is still idle.
		t2 := time.Now().UTC().Add(2 * time.Second)
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Resumed round done",
		}); err != nil {
			t.Fatalf("resumed report: %v", err)
		}
		openItems := append(closedClaudeItems(t2, "turn-2", "Resumed round done."),
			proto.Item{ID: "u-open-3", Role: "user", Kind: proto.KindText, Text: "Wait, redo the iPad layout", TS: t2.Add(time.Second)},
		)
		hub.setItems(sid, openItems...)
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 45, t2, nil)
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Over open turn", "checks": acceptChecks(),
		}); err == nil || !strings.Contains(err.Error(), "new round of work") {
			t.Fatalf("expected refusal while open transcript turn exists, got res=%q err=%v", res, err)
		}

		// Even with closed transcript, a newly delivered agent_send after resumed_at keeps refusal until next turn ends.
		hub.setItems(sid, closedClaudeItems(t2, "turn-2", "Resumed round done.")...)
		if _, err := runToolOn(t, s, "server", "main0001", "agent_send", map[string]any{
			"machine": "box", "session_id": sid, "text": "One more change before accept",
		}); err != nil {
			t.Fatalf("agent_send: %v", err)
		}
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Over delivered send", "checks": acceptChecks(),
		}); err == nil || !strings.Contains(err.Error(), "new round of work") {
			t.Fatalf("expected refusal while delivered agent_send has no subsequent turn end, got res=%q err=%v", res, err)
		}
	})
}

// Root cause C: automatic idle compaction (with no new user or supervisor input) does not bump
// supervision.resumed_at, does not set runtime_phase to working, and does not start a new round.
// Compaction during a real turn keeps today's working behavior, and an active Working row without
// a standalone compaction flag still refuses task_review(accepted).
func TestIdleCompactionDoesNotStartRoundOrBumpResumedAt(t *testing.T) {
	t.Run("standalone_compaction_flag_from_node", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		canary := newFleetDrainCanary(t, s, hub, todoID)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Done", "phase": "done",
		}); err != nil {
			t.Fatalf("report done: %v", err)
		}
		runDoneCheck(t, s, todoID)
		before := readReopenTodo(t, s, todoID)
		if before.Supervision.State != "pending_review" || before.Supervision.ResumedAt != nil || before.Phase == "working" {
			t.Fatalf("baseline before idle compaction: phase=%q sup=%+v", before.Phase, before.Supervision)
		}

		// Node reports Claude idle compaction: CompactionRunning, then CompactionDone with lagging spinner.
		cStart := time.Now().UTC().Add(time.Second)
		sess := setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 15, cStart, &proto.Compaction{
			State: proto.CompactionRunning, StartedAt: cStart,
		})
		canary.drain(t, s, hub, sess)
		cEnd := cStart.Add(2 * time.Second)
		sess = setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 16, cEnd, &proto.Compaction{
			State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
		})
		canary.drain(t, s, hub, sess)
		sess = setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 16, cEnd.Add(time.Second), &proto.Compaction{
			State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
		})
		canary.drain(t, s, hub, sess)

		after := readReopenTodo(t, s, todoID)
		if after.Supervision.ResumedAt != nil {
			t.Fatalf("idle compaction bumped supervision.resumed_at: %v", after.Supervision.ResumedAt)
		}
		if after.Phase == "working" {
			t.Fatalf("idle compaction set runtime_phase to working")
		}
		if after.Supervision.State != "pending_review" {
			t.Fatalf("idle compaction moved supervision.state off pending_review: %q", after.Supervision.State)
		}
	})

	t.Run("transcript_compact_boundary_without_compaction_flag", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		canary := newFleetDrainCanary(t, s, hub, todoID)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		t1 := time.Now().UTC()
		hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Round 1 done.")...)
		hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil))
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Done", "phase": "done",
		}); err != nil {
			t.Fatalf("report done: %v", err)
		}
		hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
		s.TurnEnded(ctx, ref)
		waitUntil(t, "round 1 settled pending_review", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
		})

		// Older node emits StatusWorking without Compaction flag while transcript only gained a recent
		// compact_boundary + compact_summary after turn-1's turn_duration.
		cAt := time.Now().UTC().Add(2 * time.Second)
		compactItems := append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
			proto.Item{ID: "cb-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: cAt},
			proto.Item{ID: "cs-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice, TS: cAt.Add(100 * time.Millisecond)},
		)
		hub.setItems(sid, compactItems...)
		var workingRow proto.Session
		waitOffQueueRead(t, hub, sid, func() {
			workingRow = setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 18, cAt.Add(200*time.Millisecond), nil)
		})
		canary.drain(t, s, hub, workingRow)

		// Must not bump resumed_at or set phase=working (fails on merge base).
		during := readReopenTodo(t, s, todoID)
		if during.Supervision.ResumedAt != nil {
			t.Fatalf("idle compaction tail bumped supervision.resumed_at: %v", during.Supervision.ResumedAt)
		}
		if during.Phase == "working" {
			t.Fatalf("idle compaction tail set runtime_phase to working")
		}
		// While the active row is still Working without a node Compaction flag, accept must stay refused (M1a).
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "While row still working", "checks": acceptChecks(),
		}); err == nil {
			t.Fatalf("accept succeeded while active agent row was Working without Compaction flag: %s", res)
		}

		// Once the row returns to Idle, accept succeeds cleanly.
		idleRow := setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 18, cAt.Add(time.Second), nil)
		canary.drain(t, s, hub, idleRow)
		if _, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Accept unaffected by idle compaction", "checks": acceptChecks(),
		}); err != nil {
			t.Fatalf("idle compaction tail blocked accept after idle: %v", err)
		}
	})

	t.Run("compaction_during_real_turn_keeps_working_behavior", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		t1 := time.Now().UTC()
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Done", "phase": "done",
		}); err != nil {
			t.Fatalf("report done: %v", err)
		}
		runDoneCheck(t, s, todoID)

		// A real turn starts (user prompt appended) and compacts mid-turn.
		t2 := t1.Add(3 * time.Second)
		inTurnItems := append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
			proto.Item{ID: "u-2", Role: "user", Kind: proto.KindText, Text: "Follow up change", TS: t2},
			proto.Item{ID: "cb-mid", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: t2.Add(time.Second)},
		)
		hub.setItems(sid, inTurnItems...)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 24, t2.Add(time.Second), nil)

		waitUntil(t, "real turn with mid-turn compaction marks resumed_at and working", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return cur.Supervision != nil && cur.Supervision.ResumedAt != nil && cur.Phase == "working"
		})
	})
}

// End-to-end production sequence on real Postgres:
// accepted -> reopen by agent_send -> initial completion -> idle compaction while idle ->
// real follow-up + report_to_supervisor(done) -> Agent stopped -> judged pending_review ->
// task_review(accepted) succeeds.
func TestEndToEndAcceptedReopenIdleCompactionDoneReportAccept(t *testing.T) {
	s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"initial round done"}`)
	canary := newFleetDrainCanary(t, s, hub, todoID)
	ctx := t.Context()
	ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

	// 1. Round 1 completes and supervisor accepts it (supervision.state == "accepted").
	t1 := time.Now().UTC()
	hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Initial work done.")...)
	setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil)
	s.TurnStarted(ctx, ref)
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Initial work done", "phase": "done",
	}); err != nil {
		t.Fatalf("round 1 report: %v", err)
	}
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil)
	s.TurnEnded(ctx, ref)
	waitUntil(t, "round 1 pending_review", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.State == "pending_review"
	})
	if _, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
		"todo_id": todoID, "verdict": "accepted", "note": "Initial round accepted", "checks": acceptChecks(),
	}); err != nil {
		t.Fatalf("step 1 accept: %v", err)
	}
	if cur := readReopenTodo(t, s, todoID); cur.DoneAt == nil || cur.Supervision.State != "accepted" {
		t.Fatalf("step 1 state = done_at=%v sup=%+v", cur.DoneAt, cur.Supervision)
	}

	// 2. Supervisor sends a follow-up via agent_send -> to-do reopens while standing acceptance remains until judged.
	if _, err := runToolOn(t, s, "server", "main0001", "agent_send", map[string]any{
		"machine": "box", "session_id": sid, "text": "Please double-check the follow-up item",
	}); err != nil {
		t.Fatalf("step 2 agent_send: %v", err)
	}
	reopened := readReopenTodo(t, s, todoID)
	if reopened.DoneAt != nil || reopened.ReopenedAt == nil || reopened.Supervision.State != "accepted" {
		t.Fatalf("step 2 reopen = done_at=%v reopened_at=%v sup=%+v", reopened.DoneAt, reopened.ReopenedAt, reopened.Supervision)
	}
	// Initial follow-up finishes and leaves the task at rest (phase=done, resumed_at=nil).
	t2 := time.Now().UTC().Add(time.Second)
	hub.setItems(sid, closedClaudeItems(t2, "turn-1b", "Initial follow-up handled.")...)
	setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 14, t2, nil)
	waitUntil(t, "step 2b working start processed", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.ResumedAt != nil && cur.Phase == "working"
	})
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Initial follow-up handled", "phase": "done",
	}); err != nil {
		t.Fatalf("step 2b report: %v", err)
	}
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 15, t2.Add(500*time.Millisecond), nil)
	s.TurnEnded(ctx, ref)
	waitUntil(t, "step 2b settled pending_review", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.State == "pending_review" &&
			cur.Supervision.ResumedAt == nil && cur.Phase == "done"
	})
	beforeCompact := readReopenTodo(t, s, todoID)
	if completionEventsCount(beforeCompact) != 2 || beforeCompact.Brief.CompletionReportedAt == nil {
		t.Fatalf("step 2b brief completions = %+v", beforeCompact.Brief)
	}
	secondCompAt := *beforeCompact.Brief.CompletionReportedAt

	// 3. Agent sits idle and goes through Claude Code automatic idle compaction (no user/supervisor input).
	cStart := t2.Add(2 * time.Second)
	compactItems := append(closedClaudeItems(t2, "turn-1b", "Initial follow-up handled."),
		proto.Item{ID: "cb-idle", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: cStart},
		proto.Item{ID: "cs-idle", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice, TS: cStart.Add(100 * time.Millisecond)},
	)
	hub.setItems(sid, compactItems...)
	sess := setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 16, cStart, &proto.Compaction{
		State: proto.CompactionRunning, StartedAt: cStart,
	})
	canary.drain(t, s, hub, sess)
	cEnd := cStart.Add(time.Second)
	sess = setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 16, cEnd, &proto.Compaction{
		State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
	})
	canary.drain(t, s, hub, sess)
	afterCompact := readReopenTodo(t, s, todoID)
	if afterCompact.Supervision.ResumedAt != nil {
		t.Fatalf("step 3 idle compaction bumped resumed_at: %v", afterCompact.Supervision.ResumedAt)
	}
	if afterCompact.Phase == "working" {
		t.Fatalf("step 3 idle compaction set runtime_phase to working")
	}

	// 4. Real follow-up turn runs and Agent calls report_to_supervisor(kind="done").
	t4 := cEnd.Add(time.Second)
	hub.setItems(sid, closedClaudeItems(t4.Add(time.Second), "turn-2", "Follow-up item verified and done.")...)
	setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 20, t4, nil)
	s.TurnStarted(ctx, ref)
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Follow-up item verified and done", "phase": "done",
	}); err != nil {
		t.Fatalf("step 4 report_to_supervisor(done): %v", err)
	}

	// 5. Agent stops -> judged done -> check.verdict == "done", brief.log gains completion,
	// supervision.state reaches pending_review, and task_review(verdict="accepted") succeeds.
	hub.setJudge(`{"verdict":"done","reason":"follow-up verified"}`, false)
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 25, t4.Add(time.Second), nil)
	s.TurnEnded(ctx, ref)
	waitUntil(t, "step 5 pending_review after done report", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.State == "pending_review" &&
			cur.Supervision.ResumedAt == nil && cur.Check != nil && cur.Check.Verdict == "done"
	})
	ready := readReopenTodo(t, s, todoID)
	if completionEventsCount(ready) < 3 || ready.Brief.CompletionReportedAt == nil || !ready.Brief.CompletionReportedAt.After(secondCompAt) {
		t.Fatalf("step 5 missing new completion in brief.log: %+v (prev=%v)", ready.Brief, secondCompAt)
	}
	if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
		"todo_id": todoID, "verdict": "accepted", "note": "Follow-up accepted", "checks": acceptChecks(),
	}); err != nil {
		t.Fatalf("step 5 task_review accepted failed: %v (%s)", err, res)
	}
	closed := readReopenTodo(t, s, todoID)
	if closed.DoneAt == nil || closed.Supervision.State != "accepted" {
		t.Fatalf("step 5 final state = done_at=%v sup=%+v", closed.DoneAt, closed.Supervision)
	}
}

// A FromList working edge that matches an idle-compaction transcript tail is persisted as an
// unconfirmed start: if a real prompt raced with the compaction notice, accept stays refused when
// the agent blocks on a permission prompt or across a hub restart before the first list, and the
// real round is still judged when it finishes.
func TestSuppressedCompactionRealPromptStaysRefusedAndJudged(t *testing.T) {
	setupSuppressed := func(t *testing.T) (*assistant.Service, *reopenDeadlockHub, *db.DB, *fleetDrainCanary, string, string, time.Time, []proto.Item) {
		t.Helper()
		s, hub, database, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
		canary := newFleetDrainCanary(t, s, hub, todoID)
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}
		t1 := time.Now().UTC()
		hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Round 1 done.")...)
		hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil))
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Done", "phase": "done",
		}); err != nil {
			t.Fatalf("report done: %v", err)
		}
		hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
		s.TurnEnded(ctx, ref)
		waitUntil(t, "round 1 pending_review", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
		})
		cAt := time.Now().UTC().Add(2 * time.Second)
		base := append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
			proto.Item{ID: "cb-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: cAt},
			proto.Item{ID: "cs-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice, TS: cAt.Add(100 * time.Millisecond)},
		)
		hub.setItems(sid, base...)
		var workingRow proto.Session
		waitOffQueueRead(t, hub, sid, func() {
			workingRow = setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 18, cAt.Add(200*time.Millisecond), nil)
		})
		canary.drain(t, s, hub, workingRow)
		later := append(append([]proto.Item(nil), base...),
			proto.Item{ID: "u-turn-2", Role: "user", Kind: proto.KindText, Text: "Redo iPad layout", TS: cAt.Add(time.Second)},
			proto.Item{ID: "tu-turn-2", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "toolu_f1", Text: "make ipad", TS: cAt.Add(2 * time.Second)},
		)
		return s, hub, database, canary, todoID, sid, cAt, later
	}

	t.Run("permission_prompt_refuses_accept", func(t *testing.T) {
		s, hub, _, canary, todoID, sid, cAt, later := setupSuppressed(t)
		hub.setItems(sid, later...)
		blocked := boxSession(sid, proto.StatusBlocked, proto.StateNeedsYou, 19, cAt.Add(3*time.Second), nil)
		blocked.PendingInteractions = 1
		setBoxSessions(s, hub, blocked)
		canary.drain(t, s, hub, blocked)
		res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Over permission prompt", "checks": acceptChecks(),
		})
		if err == nil {
			t.Fatalf("accepted while agent waited on permission prompt: %s", res)
		}
		if !strings.Contains(err.Error(), "needs_you") || strings.Contains(err.Error(), "all agents have stopped") {
			t.Fatalf("expected refusal detail to mention needs_you without claiming agents stopped, got: %v", err)
		}
	})

	t.Run("suppressed_real_round_done_report_records_brief_completion", func(t *testing.T) {
		s, _, _, _, todoID, sid, _, _ := setupSuppressed(t)
		before := readReopenTodo(t, s, todoID)
		beforeCount := completionEventsCount(before)
		if beforeCount == 0 {
			t.Fatalf("expected round 1 completion before suppressed round, got %+v", before.Brief)
		}
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Suppressed round done", "phase": "done",
		}); err != nil {
			t.Fatalf("suppressed report_to_supervisor(done): %v", err)
		}
		after := readReopenTodo(t, s, todoID)
		if got := completionEventsCount(after); got <= beforeCount {
			t.Fatalf("expected brief.log completion count to grow on suppressed real round: before=%d after=%d brief=%+v", beforeCount, got, after.Brief)
		}
	})

	t.Run("survives_hub_restart_before_first_list", func(t *testing.T) {
		s, _, database, _, todoID, sid, cAt, later := setupSuppressed(t)
		s.Close()

		hub2 := &reopenDeadlockHub{settleIntegrationHub: newSettleIntegrationHub(t, `{"verdict":"done","reason":"restarted"}`)}
		hub2.setSessions("server", proto.Session{
			SessionID: "main0001", MachineID: "server", Assistant: true,
			Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant",
		})
		hub2.setItems(sid, later...)
		hub2.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 20, cAt.Add(4*time.Second), nil))
		devs2 := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub2.settleIntegrationHub}
		restarted := assistant.New(assistant.Options{
			Hub: hub2, Devices: devs2, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
		})
		t.Cleanup(restarted.Close)
		if res, err := runToolOn(t, restarted, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Before first list", "checks": acceptChecks(),
		}); err == nil {
			t.Fatalf("accepted after hub restart before first list while real prompt ran: %s", res)
		}
	})

	t.Run("real_round_judged_after_end", func(t *testing.T) {
		s, hub, _, canary, todoID, sid, cAt, later := setupSuppressed(t)
		beforeCalls := hub.judgeCalls.Load()
		e2 := cAt.Add(5 * time.Second)
		hub.setItems(sid, append(later,
			proto.Item{ID: "tr-turn-2", Role: "user", Kind: proto.KindToolResult, ToolUseID: "toolu_f1", Text: "ok", TS: e2.Add(-2 * time.Second)},
			proto.Item{ID: "a-turn-2", Role: "assistant", Kind: proto.KindText, Text: "iPad layout done", TS: e2.Add(-time.Second)},
			proto.Item{ID: "turn-2", Role: "system", Kind: "turn_duration", TS: e2, TurnDuration: &proto.TurnDuration{DurationMS: 4000, Source: "claude_turn_duration", TurnID: "turn-2"}},
		)...)
		idle := boxSession(sid, proto.StatusIdle, proto.StateIdle, 22, e2, nil)
		idle.LastText = "iPad layout done"
		setBoxSessions(s, hub, idle)
		canary.drain(t, s, hub, idle)
		waitUntil(t, "real round turn-2 judged and pending_review", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return hub.judgeCalls.Load() > beforeCalls && cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
		})
	})
}

// Reconciling a stopped resumed round during task_review(accepted) runs before acquiring the
// per-todo review and dismissal locks, so a concurrent review (or owner route) is never blocked
// waiting on the completion-judgment model call, and the round is judged at most once.
func TestStoppedResumedAcceptDoesNotHoldReviewLocksDuringJudgment(t *testing.T) {
	s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
	ctx := t.Context()
	ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

	s.TurnStarted(ctx, ref)
	runDoneCheck(t, s, todoID)

	// Start a resumed round, report done, and stop the agent without TurnEnded judging it.
	t2 := time.Now().UTC().Add(2 * time.Second)
	s.TurnStarted(ctx, ref)
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Resumed round finished",
	}); err != nil {
		t.Fatalf("resumed report: %v", err)
	}
	hub.setItems(sid, closedClaudeItems(t2, "turn-2", "Resumed round finished.")...)
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 30, t2, nil)

	// Hold the judge response open until we verify a second concurrent accept returns unblocked.
	var judgeCalls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, relOnce sync.Once
	free := func() { relOnce.Do(func() { close(release) }) }
	t.Cleanup(free)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "verdict") && judgeCalls.Add(1) == 1 {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content":     []any{map[string]any{"type": "text", "text": `{"verdict":"done","reason":"resumed round done"}`}},
			"stop_reason": "end_turn",
		})
	}))
	t.Cleanup(srv.Close)
	hub.resumeFakeHub.mu.Lock()
	hub.hello.Models.AI.BaseURL = srv.URL
	hub.resumeFakeHub.mu.Unlock()

	var aDone atomic.Bool
	var aErr error
	go func() {
		defer aDone.Store(true)
		_, aErr = runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "First accept", "checks": acceptChecks(),
		})
	}()
	waitUntil(t, "first accept enters judge", func() bool {
		select {
		case <-entered:
			return true
		default:
			return aDone.Load()
		}
	})
	if aDone.Load() {
		t.Fatalf("first accept returned before judge ran: err=%v", aErr)
	}

	// Second concurrent accept must NOT block on reviews / reviewDismissals locks while judge is held.
	var bDone atomic.Bool
	var bErr error
	go func() {
		defer bDone.Store(true)
		_, bErr = runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Concurrent accept", "checks": acceptChecks(),
		})
	}()
	waitUntil(t, "second accept returns while first judgment is still held", func() bool {
		return bDone.Load()
	})
	if bErr == nil || !strings.Contains(bErr.Error(), "new round of work") {
		t.Fatalf("expected concurrent accept refusal while judgment running, got err=%v", bErr)
	}

	free()
	waitUntil(t, "first accept finishes after judgment released", func() bool { return aDone.Load() })
	if aErr != nil {
		t.Fatalf("first accept failed after judgment released: %v", aErr)
	}
	if n := judgeCalls.Load(); n != 1 {
		t.Fatalf("judge calls = %d, want 1", n)
	}
	if cur := readReopenTodo(t, s, todoID); cur.DoneAt == nil || cur.Supervision.State != "accepted" {
		t.Fatalf("expected closed accepted todo, got done_at=%v sup=%+v", cur.DoneAt, cur.Supervision)
	}
}

// Second production pattern: dispatched -> report_to_supervisor(done) -> parked on PR ->
// agent_send follow-up ends park and sets supervision.resumed_at -> hub check judges that round
// (check.verdict=done, check.at & work_since cover resumed_at, completion_reported_at unchanged,
// resumed_at retained) -> supervisor parks again on the same PR -> PR merges and park wakes to
// pending_review with agent idle/stopped -> task_review(accepted) must succeed, while a genuinely
// running unjudged round stays refused.
func TestParkedPRWakeAfterCheckDoneResumedRoundAccepts(t *testing.T) {
	const prURL = "https://github.com/o/r/pull/99"
	parkPR := func(t *testing.T, s *assistant.Service, todoID string) {
		t.Helper()
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id":    todoID,
			"verdict":    "parked",
			"reason":     "Waiting for PR #99 to merge",
			"until":      "2h",
			"waiting_on": "external_event",
			"evidence": map[string]any{
				"kind":       "external_event",
				"url":        prURL,
				"pr_event":   "terminal",
				"target":     "PR #99",
				"wake":       "PR #99 merges",
				"next_actor": "external",
			},
		}); err != nil {
			t.Fatalf("task_review(parked): %v (%s)", err, res)
		}
	}

	setupParkedPRWake := func(t *testing.T) (*assistant.Service, *reopenDeadlockHub, *db.DB, string, string, time.Time) {
		t.Helper()
		s, hub, database, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"PR #99 ready"}`)
		ctx := t.Context()
		if err := database.PutSetting(ctx, "assistant", map[string]any{
			"machine_id":    "server",
			"main":          "main0001",
			"done_delay_ms": 1,
			"delivery_gate": "off",
		}); err != nil {
			t.Fatal(err)
		}
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		// 1. Dispatched -> report_to_supervisor(done) -> brief.log completion & completion_reported_at.
		t1 := time.Now().UTC()
		hub.setItems(sid, closedClaudeItems(t1, "turn-1", "PR "+prURL+" opened and ready.")...)
		hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil))
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "PR " + prURL + " ready", "phase": "done",
		}); err != nil {
			t.Fatalf("step 1 report_to_supervisor: %v", err)
		}
		hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
		s.TurnEnded(ctx, ref)
		waitUntil(t, "step 1 pending_review", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return cur.Supervision != nil && cur.Supervision.State == "pending_review" && completionEventsCount(cur) == 1
		})
		step1 := readReopenTodo(t, s, todoID)
		firstCompAt := *step1.Brief.CompletionReportedAt

		// 2. Supervisor parks on the PR (external_event, pr_event=terminal).
		parkPR(t, s, todoID)
		if cur := readReopenTodo(t, s, todoID); cur.Supervision.State != "parked" {
			t.Fatalf("step 2 state = %q, want parked", cur.Supervision.State)
		}

		// 3. Supervisor sends a follow-up -> park ends and supervision.resumed_at is set.
		if _, err := runToolOn(t, s, "server", "main0001", "agent_send", map[string]any{
			"machine": "box", "session_id": sid, "text": "Please address the nit on PR #99",
		}); err != nil {
			t.Fatalf("step 3 agent_send: %v", err)
		}
		t3 := time.Now().UTC().Add(time.Second)
		hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 20, t3, nil))
		s.TurnStarted(ctx, ref)
		afterStep3 := readReopenTodo(t, s, todoID)
		if afterStep3.Supervision.State == "parked" || afterStep3.Supervision.ResumedAt == nil {
			t.Fatalf("step 3 expected park ended and resumed_at set, got %+v", afterStep3.Supervision)
		}
		resumedAt := *afterStep3.Supervision.ResumedAt

		// 4. Agent stops without TurnEnded advancing task_turns; the hub's own check judges the
		// resumed round (check.verdict=done, check.at & work_since cover resumed_at;
		// completion_reported_at stays at step 1), while resumed_at remains set on supervision.
		hub.setItems(sid, closedClaudeItems(t3.Add(2*time.Second), "turn-2", "Addressed nit on "+prURL)...)
		hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 25, t3.Add(2*time.Second), nil))
		hub.setJudge(`{"verdict":"done","reason":"PR #99 follow-up done"}`, false)
		runDoneCheck(t, s, todoID)
		afterStep4 := readReopenTodo(t, s, todoID)
		if afterStep4.Check == nil || afterStep4.Check.Verdict != "done" ||
			afterStep4.Check.At.Before(resumedAt) || afterStep4.Check.WorkSince.Before(resumedAt) {
			t.Fatalf("step 4 expected check.verdict=done covering resumed_at=%v, got %+v", resumedAt, afterStep4.Check)
		}
		if completionEventsCount(afterStep4) != 1 || !afterStep4.Brief.CompletionReportedAt.Equal(firstCompAt) {
			t.Fatalf("step 4 expected completion_reported_at unchanged at %v, got %+v", firstCompAt, afterStep4.Brief)
		}

		// Retain resumed_at (matching the production state where step 4 left resumed_at set and
		// task_turns still points to step 1's earlier turn).
		rows, err := database.ListTodoSupervision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.TodoID == todoID {
				r.ResumedAt = &resumedAt
				if err := database.PutTodoSupervision(ctx, r); err != nil {
					t.Fatalf("re-seed retained resumed_at: %v", err)
				}
			}
		}
		s.Close()
		hub2 := &reopenDeadlockHub{settleIntegrationHub: newSettleIntegrationHub(t, `{"verdict":"done","reason":"PR #99 follow-up done"}`)}
		hub2.setSessions("server", proto.Session{
			SessionID: "main0001", MachineID: "server", Assistant: true,
			Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant",
		})
		hub2.setItems(sid, closedClaudeItems(t3.Add(2*time.Second), "turn-2", "Addressed nit on "+prURL)...)
		hub2.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 25, t3.Add(2*time.Second), nil))
		devs2 := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub2.settleIntegrationHub}
		s = assistant.New(assistant.Options{
			Hub: hub2, Devices: devs2, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
		})
		t.Cleanup(s.Close)

		// 5. Supervisor parks again on the same PR; parked review leaves resumed_at set.
		parkPR(t, s, todoID)
		afterStep5 := readReopenTodo(t, s, todoID)
		if afterStep5.Supervision.State != "parked" || afterStep5.Supervision.ResumedAt == nil {
			t.Fatalf("step 5 expected parked with retained resumed_at, got %+v", afterStep5.Supervision)
		}

		// 6. PR merges -> park ends into pending_review, delivery.state=merged, agent idle/stopped.
		mergedAt := time.Now().UTC()
		var stages map[string]map[string]any
		if _, err := database.Setting(ctx, db.TodoStagesKey, &stages); err != nil {
			t.Fatal(err)
		}
		if stages == nil {
			stages = map[string]map[string]any{}
		}
		st := stages[todoID]
		if st == nil {
			st = map[string]any{}
		}
		st["pr"] = prURL
		st["pr_status"] = assistant.TodoPRStatus{URL: prURL, State: "merged", CheckedAt: mergedAt}
		st["delivery"] = assistant.TodoDelivery{State: "merged", At: mergedAt}
		stages[todoID] = st
		if err := database.PutSetting(ctx, db.TodoStagesKey, stages); err != nil {
			t.Fatal(err)
		}
		rows, err = database.ListTodoSupervision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.TodoID == todoID {
				r.State = "pending_review"
				r.UpdatedAt = mergedAt
				if err := database.PutTodoSupervision(ctx, r); err != nil {
					t.Fatal(err)
				}
			}
		}
		s.Close()
		s = assistant.New(assistant.Options{
			Hub: hub2, Devices: devs2, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
		})
		t.Cleanup(s.Close)
		afterStep6 := readReopenTodo(t, s, todoID)
		if afterStep6.Supervision.State != "pending_review" || afterStep6.Supervision.ResumedAt == nil ||
			afterStep6.Check == nil || afterStep6.Check.Verdict != "done" {
			t.Fatalf("step 6 expected pending_review + retained resumed_at + check.verdict=done, got sup=%+v check=%+v", afterStep6.Supervision, afterStep6.Check)
		}
		return s, hub2, database, todoID, sid, afterStep6.Check.At
	}

	// 7a. Agent is idle/stopped with no new turn -> task_review(accepted) must succeed (without a redundant re-judge).
	t.Run("stopped_agent_accepts_after_pr_merge_wake", func(t *testing.T) {
		s, hub, _, todoID, _, _ := setupParkedPRWake(t)
		beforeJudge := hub.judgeCalls.Load()
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "PR #99 merged and verified", "checks": acceptChecks(),
		}); err != nil {
			t.Fatalf("step 7 task_review(accepted) refused after check.verdict=done + PR merge wake: %v (%s)", err, res)
		}
		if got := hub.judgeCalls.Load(); got != beforeJudge {
			t.Fatalf("step 7 ran %d redundant judge call(s) even though check.verdict=done already covered resumed_at", got-beforeJudge)
		}
		final := readReopenTodo(t, s, todoID)
		if final.DoneAt == nil || final.Supervision.State != "accepted" {
			t.Fatalf("expected closed accepted todo, got done_at=%v sup=%+v", final.DoneAt, final.Supervision)
		}
	})

	// 7b. Same setup, but a genuinely new unjudged round is running -> accept must stay refused.
	t.Run("genuinely_running_round_still_refused", func(t *testing.T) {
		s, hub, _, todoID, sid, checkAt := setupParkedPRWake(t)
		openAt := checkAt.Add(2 * time.Second)
		hub.setItems(sid, append(closedClaudeItems(checkAt.Add(-time.Second), "turn-2", "Addressed nit"),
			proto.Item{ID: "u-turn-3", Role: "user", Kind: proto.KindText, Text: "Follow up after merge", TS: openAt},
		)...)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 30, openAt, nil)
		if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Premature accept", "checks": acceptChecks(),
		}); err == nil || !strings.Contains(err.Error(), "new round of work") {
			t.Fatalf("expected refusal while genuinely new round is running, got res=%q err=%v", res, err)
		}
	})
}

// A session-list working edge on a supervised task must never read the agent's transcript
// synchronously on the fleet queue: a slow node RPC must not stall other machines' session updates,
// and once the off-queue transcript read proves a real prompt, resumed_at and working phase land.
func TestListWorkingEdgeVerifiesOffFleetQueueWithoutStallingOtherMachines(t *testing.T) {
	s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
	canary := newFleetDrainCanary(t, s, hub, todoID)
	ctx := t.Context()
	ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

	t1 := time.Now().UTC()
	hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Round 1 done.")...)
	hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil))
	s.TurnStarted(ctx, ref)
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Done", "phase": "done",
	}); err != nil {
		t.Fatalf("report done: %v", err)
	}
	hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
	s.TurnEnded(ctx, ref)
	waitUntil(t, "round 1 pending_review", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
	})

	// Block box's transcript read while a FromList working edge for a real prompt is delivered.
	readEntered, releaseRead := make(chan struct{}), make(chan struct{})
	var once, rel sync.Once
	free := func() { rel.Do(func() { close(releaseRead) }) }
	t.Cleanup(free)
	hub.startMu.Lock()
	hub.onDeviceCall = func(_ context.Context, p assistant.DeviceCall) {
		if p.Device == "box" && p.Method == assistantwire.DeviceSessionItems {
			raw, _ := json.Marshal(p.Params)
			if strings.Contains(string(raw), sid) {
				once.Do(func() { close(readEntered) })
				<-releaseRead
			}
		}
	}
	hub.startMu.Unlock()

	t2 := time.Now().UTC().Add(2 * time.Second)
	hub.setItems(sid, append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
		proto.Item{ID: "u-turn-2", Role: "user", Kind: proto.KindText, Text: "Redo iPad layout", TS: t2},
	)...)
	workingRow := setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 20, t2, nil)

	// Wait for the off-queue probe to enter the blocked RPC, then prove the fleet queue still
	// drains another session's update without waiting on the blocked RPC.
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case <-readEntered:
	case <-waitCtx.Done():
		t.Fatalf("timed out waiting for off-queue transcript verification RPC")
	}

	drained := make(chan struct{})
	go func() {
		canary.drain(t, s, hub, workingRow)
		close(drained)
	}()
	drainCtx, drainCancel := context.WithTimeout(ctx, 5*time.Second)
	defer drainCancel()
	select {
	case <-drained:
	case <-drainCtx.Done():
		free()
		<-drained
		t.Fatalf("fleet queue stalled behind slow DeviceSessionItems RPC during FromList working edge")
	}

	// Release the transcript read and confirm the real start lands resumed_at and working phase.
	free()
	waitUntil(t, "off-queue real start recorded", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.ResumedAt != nil && cur.Phase == "working"
	})
}

// Stopping the manager while an off-queue FromList working-edge verification is in flight must
// cancel the transcript read context immediately and write nothing after stop, leaving the
// persisted unconfirmed_start marker intact for the next service.
func TestManagerStopDuringOffQueueListStartCheckWritesNothing(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	s, hub, database, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
	ctx := t.Context()
	ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

	t1 := time.Now().UTC()
	hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Round 1 done.")...)
	hub.setSessions("box", boxSession(sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil))
	s.TurnStarted(ctx, ref)
	if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
		"kind": "done", "text": "Done", "phase": "done",
	}); err != nil {
		t.Fatalf("report done: %v", err)
	}
	hub.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
	s.TurnEnded(ctx, ref)
	waitUntil(t, "round 1 pending_review", func() bool {
		cur := readReopenTodo(t, s, todoID)
		return cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
	})

	// Restart cleanly on the same Postgres store so no queued round-1 supervision signals remain
	// in memory to delay BusHub.Run shutdown drain.
	s.Close()
	hub2 := &reopenDeadlockHub{settleIntegrationHub: newSettleIntegrationHub(t, `{"verdict":"done","reason":"round 1 done"}`)}
	hub2.setSessions("server", proto.Session{
		SessionID: "main0001", MachineID: "server", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant",
	})
	hub2.setSessions("box", boxSession(sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil))
	devs2 := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub2.settleIntegrationHub}
	s = assistant.New(assistant.Options{
		Hub: hub2, Devices: devs2, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
	})
	t.Cleanup(s.Close)

	stopMgr, stopped, _ := startBusHubRun(t, s, helloHub(t))

	readEntered, releaseRead := make(chan struct{}), make(chan struct{})
	var ctxCancelled atomic.Bool
	var once, rel sync.Once
	free := func() { rel.Do(func() { close(releaseRead) }) }
	t.Cleanup(free)
	hub2.startMu.Lock()
	hub2.onDeviceCall = func(callCtx context.Context, p assistant.DeviceCall) {
		if p.Device == "box" && p.Method == assistantwire.DeviceSessionItems {
			raw, _ := json.Marshal(p.Params)
			if strings.Contains(string(raw), sid) {
				once.Do(func() { close(readEntered) })
				select {
				case <-callCtx.Done():
					ctxCancelled.Store(true)
				case <-releaseRead:
				}
			}
		}
	}
	hub2.startMu.Unlock()

	t2 := time.Now().UTC().Add(2 * time.Second)
	hub2.setItems(sid, append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
		proto.Item{ID: "u-turn-2", Role: "user", Kind: proto.KindText, Text: "Redo iPad layout", TS: t2},
	)...)
	setBoxSession(s, hub2, sid, proto.StatusWorking, proto.StateWorking, 20, t2, nil)
	waitChan(t, "off-queue check entered DeviceSessionItems", 10*time.Second, readEntered)

	type unconfLedger struct {
		UnconfirmedStart map[string]string `json:"unconfirmed_start"`
	}
	var beforeDoc unconfLedger
	beforeRev, found, err := database.SettingWithRevision(ctx, "assistant.task_turns", &beforeDoc)
	if err != nil || !found {
		t.Fatalf("read assistant.task_turns before stop: found=%v err=%v", found, err)
	}
	if _, ok := beforeDoc.UnconfirmedStart[todoID]; !ok {
		t.Fatalf("expected unconfirmed_start marker persisted before stop, got %+v", beforeDoc.UnconfirmedStart)
	}

	stopAt := time.Now()
	stopMgr()
	waitChan(t, "BusHub.Run stop", 10*time.Second, stopped)
	elapsed := time.Since(stopAt)
	free()

	if !ctxCancelled.Load() {
		t.Errorf("off-queue transcript read context was not cancelled by stop")
	}
	if elapsed >= 3*time.Second {
		t.Errorf("shutdown drain overrun (%s >= 3s) while off-queue check was in flight", elapsed)
	}

	var afterDoc unconfLedger
	afterRev, found, err := database.SettingWithRevision(ctx, "assistant.task_turns", &afterDoc)
	if err != nil || !found {
		t.Fatalf("read assistant.task_turns after stop: found=%v err=%v", found, err)
	}
	if afterRev != beforeRev {
		t.Errorf("assistant.task_turns revision advanced after stop: %d -> %d", beforeRev, afterRev)
	}
	if _, ok := afterDoc.UnconfirmedStart[todoID]; !ok {
		t.Errorf("unconfirmed_start marker was cleared after stop; must remain for next service")
	}
	rows, err := database.ListTodoSupervision(ctx)
	if err != nil {
		t.Fatalf("list todo supervision after stop: %v", err)
	}
	for _, r := range rows {
		if r.TodoID == todoID && r.ResumedAt != nil {
			t.Errorf("supervision.resumed_at was written after stop: %v", r.ResumedAt)
		}
	}
	if cur := readReopenTodo(t, s, todoID); cur.Phase == "working" {
		t.Errorf("todo phase was moved to working after stop")
	}
}

type reopenDeadlockDevices struct {
	*settleIntegrationDevices
	hub2 *reopenDeadlockHub
}

func (d *reopenDeadlockDevices) CurrentConnectionListed(id string) bool { return d.Has(id) }
func (d *reopenDeadlockDevices) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.hub2.DeviceCall(ctx, assistant.DeviceCall{Device: id, Method: method, Params: params})
}

// Reproduces the production stuck task where a follow-up set supervision.resumed_at = T0, an
// earlier check returned not_done ("PR not merged yet") with check.at = T0+11m and work_since = T0,
// the delivery PRs later merged (delivery.state = merged at T0+31m), and the only worker session
// is stopped and archived (no open turn, no pending input). task_review(accepted) must not be
// refused forever with "its agent started a new round of work that has not been judged yet", while
// a genuinely new open turn after the check must still keep accept refused.
func TestNotDoneBeforePRMergeThenMergedArchivedWorkerAccepts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		listed   bool
		openTurn bool
		wantErr  bool
	}{
		{"archived_row_listed", true, false, false},
		{"archived_row_unlisted", false, false, false},
		{"open_turn_after_not_done_still_refused", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, database, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"PRs merged"}`)
			ctx := t.Context()

			t0 := time.Now().UTC().Add(-24 * time.Hour)
			checkAt := t0.Add(11 * time.Minute)
			mergedAt := t0.Add(31 * time.Minute)
			followedAt := t0.Add(time.Second)

			// Seed exact production DB state: supervision.resumed_at = T0 (follow-up sent),
			// check.verdict = not_done at T0+11m with work_since = T0, delivery.state = merged at T0+31m.
			rows, err := database.ListTodoSupervision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				if r.TodoID == todoID {
					r.State = "pending_review"
					r.ResumedAt = &t0
					r.FollowedUpAt = &followedAt
					r.UpdatedAt = mergedAt
					if err := database.PutTodoSupervision(ctx, r); err != nil {
						t.Fatalf("seed supervision: %v", err)
					}
				}
			}
			if err := database.PutSetting(ctx, db.TodoStagesKey, map[string]any{
				todoID: map[string]any{
					"stage": "merge",
					"check": map[string]any{
						"verdict":    "not_done",
						"reason":     "PR not merged yet",
						"at":         checkAt,
						"work_since": t0,
					},
					"delivery": map[string]any{
						"state": "merged",
						"at":    mergedAt,
					},
				},
			}); err != nil {
				t.Fatalf("seed todo_stages: %v", err)
			}

			// Restart cleanly so in-memory working/receipted maps are empty (24h later).
			s.Close()
			hub2 := &reopenDeadlockHub{settleIntegrationHub: newSettleIntegrationHub(t, `{"verdict":"done","reason":"PRs merged"}`)}
			hub2.setSessions("server", proto.Session{
				SessionID: "main0001", MachineID: "server", Assistant: true,
				Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant",
			})
			items := closedClaudeItems(t0.Add(10*time.Minute), "turn-followup", "Opened PRs #42 and #43, waiting for merge.")
			if tc.openTurn {
				items = append(items, proto.Item{ID: "u-after", Role: "user", Kind: proto.KindText, Text: "Post-merge follow-up", TS: mergedAt.Add(time.Minute)})
			}
			hub2.setItems(sid, items...)
			if tc.listed {
				arch := proto.Session{
					SessionID: sid, MachineID: "box", Agent: "claude",
					Status: proto.StatusOffline, State: proto.StateIdle, Cwd: "/code/app",
					Archived: true, Capabilities: &proto.SessionCapabilities{Read: true, Send: false},
					UpdatedAt: t0.Add(10 * time.Minute), Rev: 25,
				}
				hub2.setSessions("box", arch)
			} else {
				hub2.setSessions("box")
			}
			devs2 := &reopenDeadlockDevices{
				settleIntegrationDevices: &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub2.settleIntegrationHub},
				hub2:                     hub2,
			}
			s2 := assistant.New(assistant.Options{
				Hub: hub2, Devices: devs2, Store: func() assistant.Store { return database }, Logf: safeTestLogf(t),
			})
			t.Cleanup(s2.Close)

			res, err := runToolOn(t, s2, "server", "main0001", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Delivery PRs merged and verified", "checks": acceptChecks(),
			})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "new round of work") {
					t.Fatalf("expected refusal while open turn exists after not_done check, got res=%q err=%v", res, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("task_review(accepted) refused after not_done + merged delivery + archived worker: %v (%s)", err, res)
			}
			final := readReopenTodo(t, s2, todoID)
			if final.DoneAt == nil || final.Supervision == nil || final.Supervision.State != "accepted" {
				t.Fatalf("expected accepted closed todo, got done_at=%v sup=%+v", final.DoneAt, final.Supervision)
			}
			_ = hub
		})
	}
}
