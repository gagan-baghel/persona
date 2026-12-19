package journey

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var (
	t0 = time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Minute)
	t2 = t0.Add(2 * time.Minute)
	t3 = t0.Add(3 * time.Minute)
)

func TestBuildSynthesizesTypedOrderedEvents(t *testing.T) {
	recovered, resolved, released := t2, t2, t3
	in := Input{
		Now: t0.Add(time.Hour),
		Todo: Todo{
			ID: "todo-1", Title: "Ship journey", CreatedAt: t0, UpdatedAt: t3, ReopenedAt: t1,
			LifecycleState: "active", LastReviewedAt: t2, ReviewCount: 3, ReviewAt: t3, ExpiresAt: t0.Add(2 * time.Hour), ReviewIntervalSec: 900,
			Agents:      []Agent{{MachineID: "m1", SessionID: "s1", LinkedAt: t1, ReleasedAt: released}},
			Supervision: &Supervision{State: "accepted", UpdatedAt: t3, Reviews: []Review{{At: t3, Verdict: "accepted", UserCheck: true, Note: "ready"}}},
			PRStatus:    &PRStatus{URL: "https://github.com/o/r/pull/1", Title: "Journey", State: "merged", CheckedAt: t3},
		},
		Queue:     []QueueItem{{PlanID: "p1", PlanUpdatedAt: t1, TodoID: "todo-1", Queue: &Queue{Key: "todo_blockers", Reason: "waiting", QueuedAt: t1}}},
		Blockers:  []Blocker{{ID: "b1", Kind: "todo_done", TargetRef: "todo-0", State: "satisfied", Attempts: 2, CreatedAt: t1, ResolvedAt: resolved}},
		Recovery:  &Recovery{MachineID: "m1", SessionID: "s1", RecoveryAttempts: 1, LastRecoveredAt: recovered, UpdatedAt: t2},
		Decisions: []Decision{{ID: "d1", Question: "Scope?", Choice: "server", Source: "manual", CreatedAt: t2}},
	}
	got := Build(in)
	if got.Count != len(got.Events) || got.Count != 13 {
		t.Fatalf("Count = %d, events = %d; want 13", got.Count, len(got.Events))
	}
	for i, event := range got.Events {
		if event.ID == "" || event.Code == "" || event.At.IsZero() {
			t.Fatalf("event %d incomplete: %+v", i, event)
		}
		if i > 0 && (event.At.Before(got.Events[i-1].At) || event.At.Equal(got.Events[i-1].At) && event.ID < got.Events[i-1].ID) {
			t.Fatalf("events out of at/id order at %d", i)
		}
	}
	byCode := map[assistantwire.TodoJourneyEventCode]assistantwire.TodoJourneyEvent{}
	for _, event := range got.Events {
		byCode[event.Code] = event
	}
	if event := byCode[assistantwire.TodoJourneyEventQueuedBlocker]; event.Params.QueueReason != "waiting" || event.Params.QueueKey != "todo_blockers" {
		t.Fatalf("queue params = %+v", event.Params)
	}
	if event := byCode[assistantwire.TodoJourneyEventDecisionRecorded]; event.Params.Question != "Scope?" || event.Params.Choice != "server" {
		t.Fatalf("decision params = %+v", event.Params)
	}
	if event := byCode[assistantwire.TodoJourneyEventLifecycleObserved]; event.Params.ReviewCount != 3 || event.Params.ReviewIntervalSec != 900 {
		t.Fatalf("lifecycle params = %+v", event.Params)
	}
	if event := byCode[assistantwire.TodoJourneyEventRunFinished]; event.Params.MachineID != "m1" || event.DeepLink != "/s/m1/s1" {
		t.Fatalf("run link = %+v", event)
	}
	if got.Lifecycle.State != "active" || got.Lifecycle.ReviewCount != 3 || !got.Lifecycle.LastReviewedAt.Equal(t2) || got.Lifecycle.ReviewIntervalSec != 900 {
		t.Fatalf("lifecycle = %+v", got.Lifecycle)
	}
	if got.Progress.Runs != (assistantwire.TodoJourneyRunCounts{Total: 1, Succeeded: 1}) || got.Progress.Reviews != 1 || got.Progress.Decisions != 1 {
		t.Fatalf("progress = %+v", got.Progress)
	}
	if got.NextAction.Action != assistantwire.TodoJourneyActionVerifyWork || got.NextAction.Target != assistantwire.TodoJourneyTargetVerification {
		t.Fatalf("next_action = %+v", got.NextAction)
	}
	if len(got.HistoryLimits) != 6 || !slices.Contains(got.HistoryLimits, assistantwire.TodoJourneyHistoryFieldEdits) ||
		!slices.Contains(got.HistoryLimits, assistantwire.TodoJourneyHistoryRunOutcomes) || !slices.Contains(got.HistoryLimits, assistantwire.TodoJourneyHistoryRunActivity) {
		t.Fatalf("history limits = %+v", got.HistoryLimits)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"summary"`) || strings.Contains(string(raw), "Supervisor accepted") {
		t.Fatalf("journey leaked legacy human summary: %s", raw)
	}
}

func TestBuildTracePreservesLegacySummaryWithoutEnrichment(t *testing.T) {
	released := t2
	in := Input{Todo: Todo{ID: "t", Title: "Legacy", CreatedAt: t0, LastReviewedAt: t1,
		Agents: []Agent{{MachineID: "m", SessionID: "s", LinkedAt: t1, ReleasedAt: released}}}}
	got := BuildTrace(in)
	if len(got) != 1 || got[0].Kind != "created" || got[0].Summary != "To-do created" {
		t.Fatalf("legacy trace = %+v", got)
	}
}

func TestLifecycleObservationRequiresObservedTime(t *testing.T) {
	got := Build(Input{Todo: Todo{ID: "t", CreatedAt: t0, LifecycleState: "expired", ExpiresAt: t1}})
	for _, event := range got.Events {
		if event.Code == assistantwire.TodoJourneyEventLifecycleObserved {
			t.Fatal("observation without last_reviewed_at fabricated an event")
		}
	}
	if got.Lifecycle.State != "expired" || !got.Lifecycle.ExpiresAt.Equal(t1) {
		t.Fatalf("current lifecycle fields lost: %+v", got.Lifecycle)
	}
}

func TestNextActionPrecedence(t *testing.T) {
	now := t0.Add(2 * time.Hour)
	accepted := &Supervision{State: "user_check", UpdatedAt: t1, Reviews: []Review{{At: t1, Verdict: "accepted", UserCheck: true}}}
	needsUser := &Supervision{State: "needs_user", UpdatedAt: t1, Reviews: []Review{{At: t1, Verdict: "needs_user"}}}
	activeAgent := []Agent{{MachineID: "m", SessionID: "s", LinkedAt: t1, ObservedActive: true}}
	activeBlocker := []Blocker{{ID: "b", State: "active", CreatedAt: t1}}
	tests := []struct {
		name, reason string
		action       assistantwire.TodoJourneyAction
		mutate       func(*Input)
		age          int64
	}{
		{name: "recipient before everything", action: assistantwire.TodoJourneyActionRecipientInvalid, reason: "lifecycle_recipient_invalid", age: 5400, mutate: func(in *Input) {
			in.Todo.LifecycleState, in.Todo.LastReviewedAt, in.Todo.Supervision, in.Todo.Agents, in.Blockers = "recipient_invalid", now.Add(-90*time.Minute), accepted, activeAgent, activeBlocker
		}},
		{name: "expired before verification", action: assistantwire.TodoJourneyActionExpired, reason: "lifecycle_expired", age: 3600, mutate: func(in *Input) {
			in.Todo.LifecycleState, in.Todo.ExpiresAt, in.Todo.Supervision, in.Blockers = "expired", now.Add(-time.Hour), accepted, activeBlocker
		}},
		{name: "past expiry before lifecycle sweep", action: assistantwire.TodoJourneyActionExpired, reason: "lifecycle_expired", age: 60, mutate: func(in *Input) {
			in.Todo.ExpiresAt = now.Add(-time.Minute)
		}},
		{name: "verify before decision blocker and run", action: assistantwire.TodoJourneyActionVerifyWork, reason: "accepted_user_check", age: 7140, mutate: func(in *Input) {
			in.Todo.Supervision, in.Todo.Agents, in.Blockers = accepted, activeAgent, activeBlocker
		}},
		{name: "decision before blocker", action: assistantwire.TodoJourneyActionAnswerDecision, reason: "owner_decision_pending", mutate: func(in *Input) {
			in.Todo.Supervision, in.Blockers = needsUser, activeBlocker
		}},
		{name: "independent ask without supervision", action: assistantwire.TodoJourneyActionAnswerDecision, reason: "owner_decision_pending", age: 7140, mutate: func(in *Input) {
			in.AskWaiting, in.AskAskedAt = true, t1
		}},
		{name: "blocker before recheck and run", action: assistantwire.TodoJourneyActionUnblock, reason: "active_blocker", mutate: func(in *Input) {
			in.Todo.LifecycleState, in.Todo.Agents, in.Blockers = "needs_recheck", activeAgent, activeBlocker
		}},
		{name: "recheck before run", action: assistantwire.TodoJourneyActionRecheckStale, reason: "lifecycle_needs_recheck", mutate: func(in *Input) {
			in.Todo.LifecycleState, in.Todo.LastReviewedAt, in.Todo.Agents = "needs_recheck", t1, activeAgent
		}},
		{name: "review recheck is not answerable", action: assistantwire.TodoJourneyActionRecheckStale, reason: "lifecycle_needs_recheck", mutate: func(in *Input) {
			in.Todo.Supervision = &Supervision{State: "needs_user", Reviews: []Review{{At: t1, Verdict: "needs_user", RecheckAt: t2}}}
		}},
		{name: "running before queue", action: assistantwire.TodoJourneyActionMonitorRunning, reason: "agent_running", mutate: func(in *Input) {
			in.Todo.Agents, in.Queue = activeAgent, []QueueItem{{TodoID: "t"}}
		}},
		{name: "queued open idle", action: assistantwire.TodoJourneyActionStartOrPlan, reason: "execution_queued", mutate: func(in *Input) {
			in.Queue = []QueueItem{{TodoID: "t"}}
		}},
		{name: "failed open idle", action: assistantwire.TodoJourneyActionStartOrPlan, reason: "start_failed", mutate: func(in *Input) {
			in.Todo.StartError = "launch failed"
		}},
		{name: "closed suppresses stale lifecycle", action: assistantwire.TodoJourneyActionClosed, reason: "completed", mutate: func(in *Input) {
			in.Todo.LifecycleState, in.Todo.DoneAt = "expired", t2
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := Input{Now: now, Todo: Todo{ID: "t", CreatedAt: t0, UpdatedAt: t1}}
			test.mutate(&in)
			got := Build(in).NextAction
			if got.Action != test.action || string(got.Reason) != test.reason {
				t.Fatalf("next action = %+v; want %s/%s", got, test.action, test.reason)
			}
			if test.age > 0 && got.AgeSeconds != test.age {
				t.Fatalf("age = %d, want %d", got.AgeSeconds, test.age)
			}
		})
	}
}

func TestGraphCapPrivacyAndDeterminism(t *testing.T) {
	in := Input{Todo: Todo{ID: "current", Title: "Current", CreatedAt: t0, Origin: "conv", Agents: []Agent{{MachineID: "m", SessionID: "s", LinkedAt: t0}},
		PRStatus: &PRStatus{URL: "https://example.com/pr/1", Title: "PR"}}}
	for i := 0; i < 30; i++ {
		in.Neighbors = append(in.Neighbors, Todo{ID: assistantwire.TodoJourneyID(fmt.Sprintf("child-%02d", i)), Title: fmt.Sprintf("Child %02d", i), PartOf: "current"})
	}
	got := Build(in).Graph
	if len(got.Nodes) != graphNodeCap || !got.Truncated {
		t.Fatalf("graph nodes = %d, truncated = %v", len(got.Nodes), got.Truncated)
	}
	visible := map[assistantwire.TodoJourneyNodeID]bool{}
	for _, node := range got.Nodes {
		visible[node.ID] = true
	}
	for _, edge := range got.Edges {
		if !visible[edge.From] || !visible[edge.To] {
			t.Fatalf("edge crosses node cap: %+v", edge)
		}
	}
	again := Build(in).Graph
	if !reflect.DeepEqual(got, again) {
		t.Fatal("graph is not deterministic")
	}

	// The adapter prunes hidden neighbors before Build; a pruned input cannot leak labels or edges into the graph.
	visibleOnly := Input{Todo: Todo{ID: "public", Title: "Public"}, Neighbors: []Todo{{ID: "shown", Title: "Shown", PartOf: "public"}}}
	raw, err := json.Marshal(Build(visibleOnly).Graph)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Private") || strings.Contains(string(raw), "hidden") {
		t.Fatalf("pruned graph leaked a neighbor: %s", raw)
	}
}

func TestGraphEdgesPointFromCauseToConsequence(t *testing.T) {
	in := Input{Todo: Todo{ID: "current", Title: "Current", Origin: "origin", PartOf: "parent", After: []assistantwire.TodoJourneyID{"dependency"},
		SplitFrom: "splitSource", MergedInto: "mergeTarget"}, Neighbors: []Todo{
		{ID: "parent"}, {ID: "dependency"}, {ID: "splitSource"}, {ID: "mergeTarget"},
		{ID: "child", PartOf: "current"}, {ID: "dependent", After: []assistantwire.TodoJourneyID{"current"}},
		{ID: "splitChild", SplitFrom: "current"}, {ID: "mergeSource", MergedInto: "current"},
	}}
	got := Build(in).Graph
	want := []struct {
		relation assistantwire.TodoJourneyRelation
		from, to string
	}{
		{assistantwire.TodoJourneyRelationPartOf, "todo:parent", "todo:current"},
		{assistantwire.TodoJourneyRelationPartOf, "todo:current", "todo:child"},
		{assistantwire.TodoJourneyRelationAfter, "todo:dependency", "todo:current"},
		{assistantwire.TodoJourneyRelationAfter, "todo:current", "todo:dependent"},
		{assistantwire.TodoJourneyRelationSplitFrom, "todo:splitSource", "todo:current"},
		{assistantwire.TodoJourneyRelationSplitFrom, "todo:current", "todo:splitChild"},
		{assistantwire.TodoJourneyRelationMergedInto, "todo:current", "todo:mergeTarget"},
		{assistantwire.TodoJourneyRelationMergedInto, "todo:mergeSource", "todo:current"},
		{assistantwire.TodoJourneyRelationOrigin, "conversation:origin", "todo:current"},
	}
	if len(got.Edges) != len(want) {
		t.Fatalf("edges = %+v; want %d", got.Edges, len(want))
	}
	for _, expected := range want {
		if !slices.ContainsFunc(got.Edges, func(edge assistantwire.TodoJourneyEdge) bool {
			return edge.Relation == expected.relation && edge.From == assistantwire.TodoJourneyNodeID(expected.from) && edge.To == assistantwire.TodoJourneyNodeID(expected.to)
		}) {
			t.Errorf("missing directed edge %+v in %+v", expected, got.Edges)
		}
	}
	empty := Build(Input{Todo: Todo{ID: "solo"}}).Graph
	if empty.Nodes == nil || empty.Edges == nil {
		t.Fatalf("empty graph must use stable arrays: %+v", empty)
	}
}

func TestRunCountsConservative(t *testing.T) {
	released, dismissed := t1, t1
	got := runCounts([]Agent{
		{MachineID: "active", ObservedActive: true},
		{MachineID: "failed", StartError: "no launcher"},
		{MachineID: "released", ReleasedAt: released},
		{MachineID: "dismissed", DismissedAt: dismissed},
	})
	want := assistantwire.TodoJourneyRunCounts{Total: 4, Active: 1, Unreleased: 1, Succeeded: 1, Failed: 1}
	if got != want {
		t.Fatalf("run counts = %+v, want %+v", got, want)
	}
}

func TestParkedOldLinkReviewsRecordedWait(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	linked, parkedAt, wake := now.Add(-20*24*time.Hour), now.Add(-26*time.Hour), now.Add(2*time.Hour)
	got := Build(Input{Now: now, Todo: Todo{
		ID: "todo_synthetic_park", Title: "Synthetic parked work", CreatedAt: linked, UpdatedAt: parkedAt,
		Agents: []Agent{{MachineID: "machine-a", SessionID: "session-old", LinkedAt: linked}},
		Supervision: &Supervision{State: "parked", UpdatedAt: parkedAt,
			Parked:  &Parked{Reason: "Waiting for an upstream result", WaitingOn: "external_event", Until: wake},
			Reviews: []Review{{At: parkedAt, Verdict: "parked", Reason: "Waiting for an upstream result", Until: wake}}},
	}})
	if got.Progress.Runs != (assistantwire.TodoJourneyRunCounts{Total: 1, Unreleased: 1}) {
		t.Fatalf("old link became active work: %+v", got.Progress.Runs)
	}
	action := got.NextAction
	if action.Action != assistantwire.TodoJourneyActionReviewWait || action.Reason != assistantwire.TodoJourneyReasonParked ||
		action.Target != assistantwire.TodoJourneyTargetWait || action.AgeSeconds != int64(26*time.Hour/time.Second) {
		t.Fatalf("parked next action = %+v", action)
	}
	if action.Wait == nil || action.Wait.Reason != "Waiting for an upstream result" || !action.Wait.WakeAt.Equal(wake) || !action.Wait.Until.Equal(wake) {
		t.Fatalf("recorded wait details = %+v", action.Wait)
	}
	if !slices.Contains(got.HistoryLimits, assistantwire.TodoJourneyHistoryRunOutcomes) ||
		!slices.Contains(got.HistoryLimits, assistantwire.TodoJourneyHistoryRunActivity) {
		t.Fatalf("run provenance missing: %+v", got.HistoryLimits)
	}
}

func TestWaitingActionAndObservedRunPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	linked, wake := now.Add(-20*24*time.Hour), now.Add(time.Hour)
	in := Input{Now: now, Todo: Todo{
		ID: "todo_synthetic_wait", CreatedAt: linked, UpdatedAt: linked.Add(time.Hour), Phase: assistantwire.TaskPhaseWaiting,
		WaitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Reason: "Waiting for a provider response",
			Target: assistantwire.TaskWaitTarget{Kind: assistantwire.WaitTargetURL, Ref: "https://example.test/result", Summary: "Provider result"}, Until: wake},
		Agents: []Agent{{MachineID: "machine-a", SessionID: "session-old", LinkedAt: linked}},
	}}
	got := Build(in)
	if got.Progress.Runs.Active != 0 || got.Progress.Runs.Unreleased != 1 || got.NextAction.Action != assistantwire.TodoJourneyActionReviewWait ||
		got.NextAction.Reason != assistantwire.TodoJourneyReasonWaiting || got.NextAction.Wait == nil || got.NextAction.Wait.Target != "Provider result" ||
		!got.NextAction.Wait.WakeAt.Equal(wake) {
		t.Fatalf("waiting projection = runs %+v action %+v", got.Progress.Runs, got.NextAction)
	}

	withoutStateInput := in
	withoutStateInput.Todo.WaitState = nil
	withoutStateInput.Todo.WaitingKind = assistantwire.TodoJourneyWaitingExternal
	withoutStateInput.Todo.WaitingOn = "  Provider result  "
	withoutState := Build(withoutStateInput)
	if withoutState.NextAction.Action != assistantwire.TodoJourneyActionReviewWait || withoutState.NextAction.Wait == nil ||
		withoutState.NextAction.Wait.Target != "Provider result" {
		t.Fatalf("waiting_on fallback was lost: %+v", withoutState.NextAction)
	}

	in.Todo.Agents[0].ObservedActive = true
	running := Build(in)
	if running.Progress.Runs.Active != 1 || running.NextAction.Action != assistantwire.TodoJourneyActionMonitorRunning ||
		running.NextAction.Reason != assistantwire.TodoJourneyReasonRunning || running.NextAction.Target != assistantwire.TodoJourneyTargetAgents {
		t.Fatalf("actual active run lost = runs %+v action %+v", running.Progress.Runs, running.NextAction)
	}
}
