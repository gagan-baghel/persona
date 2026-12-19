//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestNodeGoalWaitTracksTaskRuntime(t *testing.T) {
	s, f, _, c, now := runtimeWaitFixture(t)
	params, err := json.Marshal(assistantwire.GoalWaitQuery{SessionID: wireids.SessionID(c.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	check := func(machine string, waiting bool) {
		t.Helper()
		got, handled, err := s.NodeRequest(t.Context(), machine, assistantwire.NodeGoalWait, params)
		if err != nil || !handled || got != (assistantwire.GoalWaitReply{Waiting: waiting}) {
			t.Fatalf("goal wait = (%+v, %v, %v), want waiting=%v", got, handled, err, waiting)
		}
	}
	check(c.MachineID, false)
	c.State, c.Status = proto.StateWorking, proto.StatusWorking
	f.setSessions(c.MachineID, c)
	report := json.RawMessage(`{"kind":"progress","phase":"waiting","text":"Results recorded.","wait_state":{"waiting_on":"user","wait_target":{"ref":"approval"},"reason":"Approval"}}`)
	if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, report, now); err != nil {
		t.Fatal(err)
	}
	check(c.MachineID, true)
	check("unrelated-device", false)
	if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, json.RawMessage(`{"kind":"progress","phase":"working","text":"Approved and working."}`), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	check(c.MachineID, false)
}

func TestReportedTimedSupervisorActionParksAndWakes(t *testing.T) {
	for _, structured := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "structured"}[structured], func(t *testing.T) {
			s, f, task, c, now := runtimeWaitFixture(t)
			now = now.Add(-5 * time.Minute) // Leave the parked receipt before the real resumed turn.
			deadline := now.Add(10 * time.Minute).Truncate(time.Second)
			reason := "等到 " + deadline.Format(time.RFC3339) + " 后由主管读回完整 1 小时窗口。" // i18n-ignore: reproduces the requested Agent report.
			args := map[string]any{"kind": "blocked", "text": reason}
			if structured {
				args["wait_state"] = assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Ref: "supervisor"}, Reason: reason, Until: deadline}
			}
			raw, _ := json.Marshal(args)
			c.State, c.Status = proto.StateWorking, proto.StatusWorking
			f.setSessions(c.MachineID, c)
			if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
				t.Fatal(err)
			}
			got := todoNow(s, task.ID)
			if got.WaitState == nil || got.WaitState.WaitingOn != assistantwire.WaitDate || !got.WaitState.Until.Equal(deadline) {
				t.Fatalf("timed handoff lost: %+v", got.WaitState)
			}
			c.State, c.Status, c.UpdatedAt = proto.StateIdle, proto.StatusDone, now.Add(time.Minute)
			f.setSessions(c.MachineID, c)
			got, _ = s.backfillCloseout(t.Context(), todoNow(s, task.ID), machineSessions{c.MachineID: {list: []proto.Session{c}}}, now.Add(2*time.Minute))
			if p := got.Supervision.parking(); p == nil || p.Reason != reason || !p.Until.Equal(deadline) {
				t.Fatalf("not automatically parked: %+v", p)
			}
			if early := watchSignals(got, nil, deadline.Add(-time.Nanosecond)); len(early) != 0 {
				t.Fatalf("early wake: %+v", early)
			}
			due := watchSignals(got, nil, deadline)
			if len(due) != 1 || due[0].Kind != sigParkedDue {
				t.Fatalf("missing due wake: %+v", due)
			}
			if to := s.routeTo(t.Context(), s.settings(t.Context()), due[0], func(string) bool { return true }); to != task.Supervision.Supervisor {
				t.Fatalf("wrong supervisor: %s", to)
			}
			// Exercise the normal Agent-start event, not a direct rewrite of the parking ledger.
			c.State, c.Status, c.UpdatedAt = proto.StateWorking, proto.StatusWorking, time.Now().UTC()
			f.setSessions(c.MachineID, c)
			s.taskWorking(t.Context(), c.MachineID, c.SessionID, startRow{})
			resumed := todoNow(s, task.ID)
			if resumed.Supervision.parking() != nil || resumed.WaitState != nil || resumed.Phase != assistantwire.TaskPhaseWorking {
				t.Fatalf("new Agent turn retained the old wait: phase=%s wait=%+v supervision=%+v", resumed.Phase, resumed.WaitState, resumed.Supervision)
			}
			if _, ok := parkedDueSignal(resumed, deadline); ok {
				t.Fatal("old deadline still raises parked_due after a new Agent turn")
			}
			if _, ok := s.digestEntry(t.Context(), due[0], ""); ok {
				t.Fatal("stale parked_due remains deliverable after a new Agent turn")
			}
		})
	}
}

func TestAmbiguousReportedWaitRequestsScheduling(t *testing.T) {
	for _, text := range []string{
		"Wait for a suitable time",
		"Wait until X for the supervisor to read the full window",
		"Wait 1 hour for the supervisor to verify",
		"Wait between 21:10 and 21:50 for the supervisor to verify",
		"Wait for upstream merge of https://github.com/example/project/pull/42 after I finish my review",
		"Wait for user approval of upstream merge of https://github.com/example/project/pull/42",
	} {
		t.Run(text, func(t *testing.T) {
			s, f, task, c, now := runtimeWaitFixture(t)
			raw, err := json.Marshal(map[string]any{"kind": "blocked", "text": text})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
				t.Fatal(err)
			}
			current := todoNow(s, task.ID)
			if current.WaitState != nil {
				t.Fatalf("unparseable wait acquired a schedule: %+v", current.WaitState)
			}
			c.UpdatedAt = now
			f.setSessions(c.MachineID, c)
			if s.parkCloseout(t.Context(), current, c, now) || todoNow(s, task.ID).Supervision.parking() != nil {
				t.Fatal("unparseable wait was automatically parked")
			}
			s.supervise.mu.Lock()
			defer s.supervise.mu.Unlock()
			for _, g := range s.supervise.pending {
				if g.Kind == sigReport && strings.Contains(g.Detail, "task_review parked") {
					return
				}
			}
			t.Fatal("ambiguous wait did not remind the supervisor to schedule it")
		})
	}
}

func TestCloseoutTimedSupervisorActionOverridesActorGate(t *testing.T) {
	now := time.Date(2026, 12, 1, 21, 0, 0, 0, time.FixedZone("local", 8*3600))
	reply := `### Persona 工作报告

- Status: blocked
- Merged: no
- Deployed: no
- Unblock: agent
- Waiting: 需主对话在 21:50 后读回完整 1 小时窗口

---` // i18n-ignore: reproduces Agent closeout input.
	p, ok := closeoutPark(reply, nil, now, now.Location())
	if !ok || p.WaitingOn != parkDate || p.Until.In(now.Location()).Format("15:04") != "21:50" {
		t.Fatalf("timed closeout not parked: %+v %t", p, ok)
	}
}

func TestReportedMergeWaitUsesExistingEventBinding(t *testing.T) {
	s, f, task, c, now := runtimeWaitFixture(t)
	url := "https://github.com/example/project/pull/42"
	s.todos.mu.Lock()
	row := s.todos.todos[task.ID]
	row.PRURL = url
	row.PRStatus = &TodoPRStatus{URL: url, State: "open", HeadOID: "head-1", CheckedAt: now}
	s.todos.mu.Unlock()
	if _, err := s.updateTaskRuntime(t.Context(), task.ID, func(_ Todo, st *todoStage) (bool, error) {
		st.bindPR(url)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Wait for upstream merge of " + url})
	if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
		t.Fatal(err)
	}
	got := todoNow(s, task.ID)
	if got.WaitState == nil || got.WaitState.Target.Ref != url {
		t.Fatalf("missing event wait: %+v", got.WaitState)
	}
	if err := s.applyPRStatus(t.Context(), got, TodoPRStatus{URL: url, State: "open", HeadOID: "head-1", CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	got = todoNow(s, task.ID)
	c.UpdatedAt = now.Add(time.Minute)
	f.setSessions(c.MachineID, c)
	if !s.parkCloseout(t.Context(), got, c, c.UpdatedAt) {
		t.Fatal("reported merge wait was not parked")
	}
	got = todoNow(s, task.ID)
	if p := got.Supervision.parking(); p == nil || p.Evidence.PREvent != prEventMerged || externalParkPRURL(p) != url {
		t.Fatalf("lost exact merge subscription: %+v", p)
	}
}

func TestDoneReportWithHistoricalDateDoesNotSchedule(t *testing.T) {
	s, _, task, c, now := runtimeWaitFixture(t)
	raw, _ := json.Marshal(map[string]any{"kind": "done", "text": "Verified build timestamp " + now.Add(time.Hour).Format(time.RFC3339)})
	if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
		t.Fatal(err)
	}
	if got := todoNow(s, task.ID); got.WaitState != nil {
		t.Fatalf("ordinary completion became a schedule: %+v", got.WaitState)
	}
}

// Recovery honors an accepted deadline even if the worker settles late or the manager restarts.
func TestReportedDateWaitLateBackfillKeepsDeadline(t *testing.T) {
	for _, delay := range []time.Duration{30 * time.Second, 2 * time.Minute} {
		t.Run(delay.String(), func(t *testing.T) {
			s, f, task, c, now := runtimeWaitFixture(t)
			deadline := now.Add(time.Minute)
			raw, _ := json.Marshal(map[string]any{"kind": "progress", "text": "The observation window is pending.",
				"wait_state": assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitDate,
					Target: assistantwire.TaskWaitTarget{Kind: assistantwire.WaitTargetTime, Ref: deadline.Format(time.RFC3339)},
					Reason: "Recheck the observation window", Until: deadline}})
			c.Status, c.State = proto.StatusWorking, proto.StateWorking
			f.setSessions(c.MachineID, c)
			if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
				t.Fatal(err)
			}
			c.Status, c.State, c.UpdatedAt = proto.StatusDone, proto.StateIdle, now.Add(time.Second)
			f.setSessions(c.MachineID, c)
			recovered, _ := s.backfillCloseout(t.Context(), todoNow(s, task.ID), machineSessions{c.MachineID: {list: []proto.Session{c}}}, now.Add(delay))
			p := recovered.Supervision.parking()
			if p == nil || !p.Until.Equal(deadline) {
				t.Fatalf("accepted deadline lost on late recovery: %+v", p)
			}
			dueAt := now.Add(delay)
			if dueAt.Before(deadline) {
				dueAt = deadline
			}
			if g, ok := parkedDueSignal(recovered, dueAt); !ok || g.Kind != sigParkedDue {
				t.Fatalf("overdue wait not handed back: %+v %v", g, ok)
			}
		})
	}
}

func TestReportedWaitInferenceRetainsDeclarationAndByteBound(t *testing.T) {
	for _, tc := range []struct {
		name       string
		waiting    string
		structured bool
		wantWait   bool
	}{
		{name: "CJK reason", waiting: strings.Repeat("観測", 150), wantWait: true}, // i18n-ignore: CJK report data exercises UTF-8 byte admission.
		{name: "ASCII reason", waiting: strings.Repeat("observation ", 70), wantWait: true},
		{name: "structured CJK reason", waiting: strings.Repeat("観測", 150), structured: true, wantWait: true}, // i18n-ignore: CJK report data exercises UTF-8 byte admission.
		{name: "late owner gate", waiting: strings.Repeat("observation ", 12) + " user approval is required", structured: true},
		{name: "oversized declaration", waiting: strings.Repeat("observation ", 70) + " user approval is required", structured: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, task, c, now := runtimeWaitFixture(t)
			text := "Wait until " + now.Add(10*time.Minute).Format(time.RFC3339) + " " + tc.waiting
			if tc.structured {
				text = "<closeout status=\"blocked\">\nwaiting: " + text + "\n</closeout>"
			}
			raw, _ := json.Marshal(map[string]any{"kind": "blocked", "text": text})
			if _, err := s.reportToSupervisor(t.Context(), c.MachineID, c.SessionID, raw, now); err != nil {
				t.Fatal(err)
			}
			wait := todoNow(s, task.ID).WaitState
			if (wait != nil) != tc.wantWait {
				t.Fatalf("wait=%+v, want inferred=%v", wait, tc.wantWait)
			}
			if wait != nil && len(wait.Reason) > 600 {
				t.Fatalf("reason exceeds byte admission: %d", len(wait.Reason))
			}
		})
	}
}
