//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExternalReviewParkPollsConfiguredGitLab(t *testing.T) {
	for _, state := range []string{"merged", "closed"} {
		t.Run(state, func(t *testing.T) {
			s, _, task := newSupervisedService(t)
			holdDigest(s)
			const address = "https://gitlab.example.test/team/app/-/merge_requests/7"
			gl := &fakeGitLab{state: state}
			s.gitlabReview = gl.read
			gitlabConfig(t, s, "https://gitlab.example.test", "test-token")
			if _, err := reviewErr(s, task.ID, externalPRParkArgs(address)); err != nil {
				t.Fatal(err)
			}
			s.sweepPRStatuses(t.Context(), time.Now())
			got := todoNow(s, task.ID)
			if len(gl.asked) != 1 || got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) {
				t.Fatalf("external MR did not wake: reads=%v state=%s signals=%v", gl.asked, got.Supervision.State, pendingKinds(s, task.ID))
			}
			if got.DoneAt != nil || got.PRURL != "" {
				t.Fatal("observation completed task or invented a delivery association")
			}
			s.sweepPRStatuses(t.Context(), time.Now().Add(deployRecheck))
			if len(gl.asked) != 1 {
				t.Fatalf("completed subscription polled again: %v", gl.asked)
			}
		})
	}
}

func TestUnobservedExternalParkDefaultsRecheck(t *testing.T) {
	now := time.Now()
	for _, address := range []string{"https://forge.example.test/team/app/merge_requests/7", "https://gitlab.example.test/team/app/-/merge_requests/7", "https://build.example.test/jobs/7"} {
		e := &ParkEvidence{Kind: "external_event", NextActor: nextActorExternal, Target: "External job", URL: address, Wake: "The external result changes"}
		if p, err := readPark("Waiting for the external result", "", parkExternalEvent, e, now); err != nil || !p.Until.Equal(now.Add(2*time.Hour)) {
			t.Fatalf("unobserved wait default: %s %+v %v", address, p, err)
		}
		if _, err := readPark("Waiting for the external result", "1h", parkExternalEvent, e, now); err != nil {
			t.Fatal(err)
		}
	}
	reviewOnly := &ParkEvidence{Kind: "external_event", NextActor: nextActorExternal, Target: "Review", URL: "https://gitlab.example.test/team/app/-/merge_requests/7", Wake: "Review changes", PREvent: prEventTerminalOrReview}
	if _, err := readPark("Waiting for review", "1h", parkExternalEvent, reviewOnly, now); err == nil {
		t.Fatal("state-only MR reader promised review events instead of requiring watch")
	}
	e := &ParkEvidence{Kind: "watch", NextActor: nextActorExternal, Target: "External job", Wake: "The result changes", Watch: &parkWatch{Machine: "box", Command: "gh run list", Trigger: "changed"}}
	if _, err := readPark("Waiting for watched result", "", parkExternalEvent, e, now); err != nil {
		t.Fatalf("existing bounded watch refused: %v", err)
	}
}

func TestProgressExternalWaitDefaultsDeadline(t *testing.T) {
	for _, kind := range []string{"progress", "blocked"} {
		t.Run(kind, func(t *testing.T) {
			s, _, task := newSupervisedService(t)
			a := task.Agents[0]
			report := map[string]any{"kind": kind, "phase": "waiting", "text": "Waiting for build and deployment", "wait_state": map[string]any{"waiting_on": "external", "wait_target": map[string]any{"ref": "build and deployment"}, "reason": "The build and deployment must finish"}}
			raw, _ := json.Marshal(report)
			now := time.Now().UTC()
			if _, err := s.reportToSupervisor(t.Context(), a.MachineID, a.SessionID, raw, now); err != nil {
				t.Fatal(err)
			}
			if got := todoNow(s, task.ID); got.WaitState == nil || !got.WaitState.Until.Equal(now.Add(2*time.Hour)) {
				t.Fatalf("missing two-hour default: %+v", got.WaitState)
			}
			report["wait_state"].(map[string]any)["until"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
			raw, _ = json.Marshal(report)
			if _, err := s.reportToSupervisor(t.Context(), a.MachineID, a.SessionID, raw, time.Now()); err != nil {
				t.Fatal(err)
			}
			current := todoNow(s, task.ID)
			current.Agents = append(current.Agents, TodoAgent{MachineID: a.MachineID, SessionID: "peer", LinkedAt: current.runtimeAt.Add(-time.Minute)})
			agents := []proto.Session{
				{MachineID: a.MachineID, SessionID: a.SessionID, Status: proto.StatusIdle, State: proto.StateIdle},
				{MachineID: a.MachineID, SessionID: "peer", Status: proto.StatusIdle, State: proto.StateWorking},
			}
			signals := watchSignals(current, agents, time.Now().Add(2*time.Hour))
			if !slices.ContainsFunc(signals, func(g superviseSignal) bool { return g.reportedBlock() && g.Session == a.SessionID }) {
				t.Fatalf("progress deadline lost its reporter among multiple Agents: %+v", signals)
			}
		})
	}
}

func TestLegacyProgressWaitDeadlineProducesStableSupervisorSignal(t *testing.T) {
	now := time.Now().UTC()
	since := now.Add(-3 * time.Hour)
	for _, tc := range []struct {
		name string
		edit func(*Todo, *proto.Session)
		want bool
	}{
		{"due progress receipt", nil, true},
		{"legacy missing deadline", func(t *Todo, _ *proto.Session) { t.WaitState.Until = time.Time{} }, true},
		{"before deadline", func(t *Todo, _ *proto.Session) { t.WaitState.Until = now.Add(time.Hour) }, false},
		{"worker is active", func(_ *Todo, c *proto.Session) { c.State = proto.StateWorking }, false},
		{"accepted personal check", func(t *Todo, _ *proto.Session) { t.Supervision.State = reviewUserCheck }, false},
		{"closed task", func(t *Todo, _ *proto.Session) { t.DoneAt = &now }, false},
		{"newer session binding", func(t *Todo, _ *proto.Session) { t.Agents[0].LinkedAt = now }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := Todo{ID: "todo_wait", Supervision: &Supervision{Supervisor: "conv1"}, Phase: assistantwire.TaskPhaseWaiting, runtimeAt: since,
				Agents:    []TodoAgent{{MachineID: "box", SessionID: "worker", LinkedAt: since.Add(-time.Hour)}},
				WaitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Ref: "build and deployment"}, Reason: "Waiting for external completion", Until: now.Add(-time.Minute)}}
			c := proto.Session{MachineID: "box", SessionID: "worker", State: proto.StateIdle, Status: proto.StatusIdle, UpdatedAt: since}
			if tc.edit != nil {
				tc.edit(&task, &c)
			}
			find := func(todo Todo) *superviseSignal {
				signals := watchSignals(todo, []proto.Session{c}, now)
				i := slices.IndexFunc(signals, func(g superviseSignal) bool { return g.reportedBlock() })
				if i < 0 {
					return nil
				}
				return &signals[i]
			}
			signal := find(task)
			if (signal != nil) != tc.want {
				t.Fatalf("reported deadline signal=%+v want=%t", signal, tc.want)
			}
			if !tc.want {
				return
			}
			// Simulate the persisted runtime fields being reloaded without any blocked receipt.
			raw, _ := json.Marshal(todoStage{Phase: task.Phase, WaitState: task.WaitState, RuntimeAt: task.runtimeAt})
			var stage todoStage
			if err := json.Unmarshal(raw, &stage); err != nil {
				t.Fatal(err)
			}
			stage.applyRuntime(&task)
			reloaded := find(task)
			if reloaded == nil || reloaded.Key != signal.Key {
				t.Fatalf("deadline identity changed after reload: %+v %+v", signal, reloaded)
			}
		})
	}
}

func TestExternalReviewParkPollsInstalledProvider(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	provider := &prStatusProvider{mergeRequestProvider: &mergeRequestProvider{acmeProvider: newAcmeProvider()}, prState: "merged"}
	s.repoExt = provider
	if _, err := reviewErr(s, task.ID, externalPRParkArgs(acmeMR)); err != nil {
		t.Fatal(err)
	}
	s.sweepPRStatuses(t.Context(), time.Now())
	got := todoNow(s, task.ID)
	if got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) {
		t.Fatalf("installed provider did not wake: %s %v", got.Supervision.State, pendingKinds(s, task.ID))
	}
	if receipt := externalPRReceipt(t, got); receipt["url"] != acmeMR || receipt["state"] != "merged" {
		t.Fatal(receipt)
	}
}

func TestExternalReviewEventWithoutProviderRegistersTimedRecheck(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	args := parkEvidenceArgs("merge_review")
	evidence := args["evidence"].(map[string]any)
	evidence["url"] = "https://forge.example.test/team/app/merge_requests/7"
	evidence["pr_event"] = "terminal_or_review"
	out, err := reviewErr(s, task.ID, args)
	if err != nil || !strings.Contains(out, "A timed recheck is registered") {
		t.Fatalf("timed recheck receipt: %q, %v", out, err)
	}
	got := todoNow(s, task.ID)
	park := got.Supervision.parking()
	if park == nil || park.Evidence.PREvent != "" || park.Evidence.URL != evidence["url"] {
		t.Fatalf("unexpected park: %+v", park)
	}
	if _, due := parkedDueSignal(got, park.Until); !due {
		t.Fatal("the fallback did not schedule a due signal")
	}
}
