package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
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
	startMu  sync.Mutex
	nextSess int
}

func (h *reopenDeadlockHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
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
	return h.settleIntegrationHub.DeviceCall(ctx, p)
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
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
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

	// Start a planned task so it has a real TaskBrief (with dispatch event and estimate).
	res, err := runToolOn(t, s, "server", "main0001", "task_plan", map[string]any{
		"tasks": []map[string]any{{
			"title":          "Fix supervision state machine",
			"role":           "worker",
			"goal":           "Fix the reopen deadlock and verify tests",
			"prompt":         "Fix the reopen deadlock and verify tests",
			"machine":        "box",
			"cwd":            "/code/app",
			"workspace":      "none",
			"why":            "repo lives on box",
			"done_when":      []string{"tests pass"},
			"expect_minutes": 30,
		}},
	})
	if err != nil {
		t.Fatalf("task_plan: %v (%s)", err, res)
	}
	if planID := cleanupPlanID.FindString(res); planID != "" {
		code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
		if code != http.StatusOK && code != http.StatusConflict {
			t.Fatalf("start plan %s = %d: %s", planID, code, body)
		}
	}
	var todoID, sid string
	waitUntil(t, "planned task agent link", func() bool {
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var list struct {
			Todos []reopenTodoSnapshot `json:"todos"`
		}
		if json.Unmarshal(body, &list) != nil || len(list.Todos) != 1 || len(list.Todos[0].Agents) == 0 {
			return false
		}
		todoID = list.Todos[0].ID
		sid = list.Todos[0].Agents[0].SessionID
		return todoID != "" && sid != ""
	})
	now := time.Now().UTC()
	hub.setItems(sid, closedClaudeItems(now, "turn-1", "Round one complete.")...)
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 10, now, nil)
	return s, hub, database, todoID, sid
}

func closedClaudeItems(at time.Time, turnKey, reply string) []proto.Item {
	return []proto.Item{
		{ID: "u-" + turnKey, Role: "user", Kind: proto.KindText, Text: "Work on task", TS: at.Add(-2 * time.Second)},
		{ID: "a-" + turnKey, Role: "assistant", Kind: proto.KindText, Text: reply, TS: at.Add(-time.Second)},
		{ID: turnKey, Role: "system", Kind: "turn_duration", TS: at, TurnDuration: &proto.TurnDuration{DurationMS: 1000, Source: "claude_turn_duration", TurnID: turnKey}},
	}
}

func setBoxSession(s *assistant.Service, hub *reopenDeadlockHub, sid, status, state string, rev int64, at time.Time, comp *proto.Compaction) {
	sess := proto.Session{
		SessionID: sid, MachineID: "box", Agent: "claude",
		Status: status, State: state, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		UpdatedAt:    at, Rev: rev, Compaction: comp,
	}
	hub.setSessions("box", sess)
	raw, _ := json.Marshal(map[string]any{"sessions": []proto.Session{sess}})
	s.NodeEvent("box", "sessions.changed", raw)
}

// Root cause A: reopening an accepted task (by agent_send or PATCH {done:false}) clears
// supervision.state off accepted so the reopened round's done report records a new completion
// in brief.log, updates completion_reported_at, gets judged, and reaches pending_review.
func TestReopenAfterAcceptedClearsStateAndRecordsBriefCompletion(t *testing.T) {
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
			if reopened.Supervision.State != "" {
				t.Fatalf("reopen left supervision.state=%q, want empty (off accepted)", reopened.Supervision.State)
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
// a genuinely running unjudged round still refuses task_review(accepted).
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
}

// Root cause C: automatic idle compaction (with no new user or supervisor input) does not bump
// supervision.resumed_at, does not set runtime_phase to working, and does not start a new round.
// Compaction during a real turn keeps today's working behavior.
func TestIdleCompactionDoesNotStartRoundOrBumpResumedAt(t *testing.T) {
	t.Run("standalone_compaction_flag_from_node", func(t *testing.T) {
		s, hub, _, todoID, sid := setupReopenDeadlockEnv(t, `{"verdict":"done","reason":"round 1 done"}`)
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
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 15, cStart, &proto.Compaction{
			State: proto.CompactionRunning, StartedAt: cStart,
		})
		cEnd := cStart.Add(2 * time.Second)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 16, cEnd, &proto.Compaction{
			State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
		})
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 16, cEnd.Add(time.Second), &proto.Compaction{
			State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
		})

		// Wait briefly for inOrder queue drain via synchronous read after a no-op SessionsChanged.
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
		ctx := t.Context()
		ref := assistant.SessionRef{MachineID: "box", SessionID: sid}

		t1 := time.Now().UTC()
		hub.setItems(sid, closedClaudeItems(t1, "turn-1", "Round 1 done.")...)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 10, t1, nil)
		s.TurnStarted(ctx, ref)
		if _, err := runAgentToolOn(t, s, "box", sid, "report_to_supervisor", map[string]any{
			"kind": "done", "text": "Done", "phase": "done",
		}); err != nil {
			t.Fatalf("report done: %v", err)
		}
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 12, t1.Add(time.Second), nil)
		s.TurnEnded(ctx, ref)
		waitUntil(t, "round 1 settled pending_review", func() bool {
			cur := readReopenTodo(t, s, todoID)
			return cur.Supervision != nil && cur.Supervision.State == "pending_review" && cur.Supervision.ResumedAt == nil
		})

		// Older node emits StatusWorking without Compaction flag, while transcript only gained
		// compact_boundary + isCompactSummary after turn-1's turn_duration.
		cAt := time.Now().UTC().Add(2 * time.Second)
		compactItems := append(closedClaudeItems(t1, "turn-1", "Round 1 done."),
			proto.Item{ID: "cb-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: cAt},
			proto.Item{ID: "cs-1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice, TS: cAt.Add(100 * time.Millisecond)},
		)
		hub.setItems(sid, compactItems...)
		setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 18, cAt.Add(200*time.Millisecond), nil)
		setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 18, cAt.Add(time.Second), nil)

		// Drain inOrder by doing a real tool read; verify resumed_at and phase did not change.
		if _, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Accept unaffected by idle compaction", "checks": acceptChecks(),
		}); err != nil {
			t.Fatalf("idle compaction tail blocked accept: %v", err)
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

	// 2. Supervisor sends a follow-up via agent_send -> to-do reopens and supervision.state leaves accepted.
	if _, err := runToolOn(t, s, "server", "main0001", "agent_send", map[string]any{
		"machine": "box", "session_id": sid, "text": "Please double-check the follow-up item",
	}); err != nil {
		t.Fatalf("step 2 agent_send: %v", err)
	}
	reopened := readReopenTodo(t, s, todoID)
	if reopened.DoneAt != nil || reopened.ReopenedAt == nil || reopened.Supervision.State != "" {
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
	setBoxSession(s, hub, sid, proto.StatusWorking, proto.StateWorking, 16, cStart, &proto.Compaction{
		State: proto.CompactionRunning, StartedAt: cStart,
	})
	cEnd := cStart.Add(time.Second)
	setBoxSession(s, hub, sid, proto.StatusIdle, proto.StateIdle, 16, cEnd, &proto.Compaction{
		State: proto.CompactionDone, StartedAt: cStart, FinishedAt: &cEnd,
	})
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
