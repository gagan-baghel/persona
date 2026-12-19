package memorylab

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func taskLoopEnv(master, loop string) func(string) string {
	return func(key string) string {
		switch key {
		case EnvMemoryLab:
			return master
		case EnvMemoryLabTaskLoop:
			return loop
		default:
			return ""
		}
	}
}

func useLiveTaskLoop(t *testing.T) *TaskLoopStore {
	t.Helper()
	previous := liveTaskLoop
	liveTaskLoop = NewTaskLoopStore()
	t.Cleanup(func() { liveTaskLoop = previous })
	return liveTaskLoop
}

func TestTaskLoopEnabledRequiresBothExactSwitches(t *testing.T) {
	if TaskLoopEnabled(nil) {
		t.Fatal("a nil environment reader enabled the task loop")
	}
	tests := []struct {
		master, loop string
		want         bool
	}{
		{master: "", loop: "", want: false},
		{master: "1", loop: "", want: false},
		{master: "", loop: "1", want: false},
		{master: "true", loop: "1", want: false},
		{master: "1", loop: "yes", want: false},
		{master: "1", loop: "1", want: true},
	}
	for _, test := range tests {
		if got := TaskLoopEnabled(taskLoopEnv(test.master, test.loop)); got != test.want {
			t.Errorf("master %q, loop %q: enabled = %v, want %v", test.master, test.loop, got, test.want)
		}
	}
}

func TestLessonReviewWindowMatchesLegacyStretch(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	reviews := []LessonReview{
		{at: t0, verdict: "rework"},
		{at: t0.Add(time.Hour), verdict: "accepted"},
		{at: t0.Add(2 * time.Hour), verdict: "rework"},
		{at: t0.Add(3 * time.Hour), verdict: "accepted"},
	}
	start, since := LessonReviewWindow(reviews, 8)
	if start != 2 || !since.Equal(t0.Add(time.Hour)) {
		t.Fatalf("start = %d, since = %v; want 2, %v", start, since, t0.Add(time.Hour))
	}
	start, since = LessonReviewWindow(reviews, 1)
	if start != 3 || !since.Equal(t0.Add(time.Hour)) {
		t.Fatalf("bounded start = %d, since = %v; want 3 with the same stretch start", start, since)
	}
	start, since = LessonReviewWindow(reviews[:1], 8)
	if start != 0 || !since.IsZero() {
		t.Fatalf("first close start = %d, since = %v; want zero values", start, since)
	}
	reviews[0].verdict = "cancelled"
	start, since = LessonReviewWindow(reviews[:2], 8)
	if start != 1 || !since.Equal(t0) {
		t.Fatalf("cancelled predecessor start = %d, since = %v; want 1, %v", start, since, t0)
	}
}

func TestLegacyLessonFrictionIsUnchangedWhenGateOff(t *testing.T) {
	overrun := &LessonBrief{expectNow: 30, actualMinutes: 60}
	scope := &LessonBrief{log: []LessonBriefEvent{{kind: "scope"}}}
	estimate := &LessonBrief{log: []LessonBriefEvent{{kind: "estimate"}}}
	for _, switches := range [][2]string{{"", ""}, {"1", ""}, {"", "1"}} {
		getenv := taskLoopEnv(switches[0], switches[1])
		if !LessonEvidenceAllowed(getenv, []LessonReview{{verdict: "rework"}}, nil, time.Time{}, 0) {
			t.Fatalf("switches %v: legacy rework was rejected", switches)
		}
		if !LessonEvidenceAllowed(getenv, []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: false}}}}, nil, time.Time{}, 0) {
			t.Fatalf("switches %v: legacy unmet check was rejected", switches)
		}
		for name, brief := range map[string]*LessonBrief{"overrun": overrun, "scope": scope, "estimate": estimate} {
			if !LessonEvidenceAllowed(getenv, nil, brief, time.Time{}, 0) {
				t.Fatalf("switches %v: legacy %s was rejected", switches, name)
			}
		}
		if LessonEvidenceAllowed(getenv, []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: true}}}},
			&LessonBrief{expectNow: 30, actualMinutes: 59}, time.Time{}, 0) {
			t.Fatalf("switches %v: smooth in-time acceptance gained friction", switches)
		}
	}
}

func TestLessonEvidenceGate(t *testing.T) {
	getenv := taskLoopEnv("1", "1")
	tests := []struct {
		name    string
		reviews []LessonReview
		brief   *LessonBrief
		answers int
		want    bool
	}{
		{name: "smooth", reviews: []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: true}}}}, want: false},
		{name: "explicit owner decision", answers: 1, want: true},
		{name: "rework with unmet check", reviews: []LessonReview{{verdict: "rework", checks: []LessonCheck{{met: false}}}}, want: true},
		{name: "needs user with unmet check", reviews: []LessonReview{{verdict: "needs_user"}, {verdict: "accepted", checks: []LessonCheck{{met: false}}}}, want: true},
		{name: "rework without unmet check", reviews: []LessonReview{{verdict: "rework", checks: []LessonCheck{{met: true}}}}, want: false},
		{name: "needs user without unmet check", reviews: []LessonReview{{verdict: "needs_user"}}, want: false},
		{name: "unmet check without adverse review", reviews: []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: false}}}}, want: false},
		{name: "estimate overrun only", brief: &LessonBrief{expectNow: 30, actualMinutes: 600}, want: false},
		{name: "scope change only", brief: &LessonBrief{log: []LessonBriefEvent{{kind: "scope"}}}, want: false},
		{name: "estimate change only", brief: &LessonBrief{log: []LessonBriefEvent{{kind: "estimate"}}}, want: false},
		{name: "owner decision with smooth acceptance", reviews: []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: true}}}}, answers: 1, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := LessonEvidenceAllowed(getenv, test.reviews, test.brief, time.Time{}, test.answers); got != test.want {
				t.Fatalf("allowed = %v, want %v", got, test.want)
			}
		})
	}
}

func TestLegacyLessonFrictionBoundsAndOwnerAnswers(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	oldScope := &LessonBrief{log: []LessonBriefEvent{{at: t0.Add(-time.Second), kind: "scope"}}}
	if LegacyLessonFriction(nil, oldScope, t0, 0) {
		t.Fatal("a scope edit before the current stretch counted")
	}
	if !LegacyLessonFriction(nil, nil, time.Time{}, 1) {
		t.Fatal("an owner answer did not preserve the legacy trigger")
	}
	if LegacyLessonFriction(nil, &LessonBrief{expectNow: 30, actualMinutes: 59}, time.Time{}, 0) ||
		!LegacyLessonFriction(nil, &LessonBrief{expectNow: 30, actualMinutes: 60}, time.Time{}, 0) {
		t.Fatal("the legacy estimate threshold changed")
	}
}

func TestOwnerLessonDecisionsFiltersAndBounds(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	decisions := []LessonDecision{
		{source: "agent", choice: "agent note", createdAt: t0.Add(5 * time.Minute)},
		{source: "outcome", choice: "model extraction", createdAt: t0.Add(6 * time.Minute)},
		{source: "manual", choice: "before this stretch", createdAt: t0.Add(-time.Second)},
		{source: "card", choice: "   ", createdAt: t0.Add(time.Minute)},
		{source: "card", question: "q1", choice: "one", createdAt: t0.Add(time.Minute)},
		{source: "manual", question: "q2", choice: "two", createdAt: t0.Add(2 * time.Minute)},
		{source: "thread", question: "q3", choice: "three", createdAt: t0.Add(3 * time.Minute)},
	}
	got := OwnerLessonDecisions(decisions, t0, 2)
	if len(got) != 2 || got[0].choice != "two" || got[1].choice != "three" {
		t.Fatalf("decisions = %+v, want the newest two explicit owner answers", got)
	}
	got[0].choice = "changed"
	if decisions[5].choice != "two" {
		t.Fatal("the returned decision aliased the input")
	}
	if got := OwnerLessonDecisions(nil, time.Time{}, 10); len(got) != 0 {
		t.Fatalf("empty decisions = %+v", got)
	}
}

func TestClassifyTaskOutcome(t *testing.T) {
	tests := []struct {
		name    string
		reviews []LessonReview
		want    string
	}{
		{name: "smooth", reviews: []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: true}}}}, want: OutcomeSmooth},
		{name: "rework", reviews: []LessonReview{{verdict: "rework"}, {verdict: "accepted"}}, want: OutcomeRework},
		{name: "latest adverse is needs user", reviews: []LessonReview{{verdict: "rework"}, {verdict: "needs_user"}, {verdict: "accepted"}}, want: OutcomeNeedsUser},
		{name: "unmet acceptance is not smooth", reviews: []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: false}}}}, want: OutcomeRework},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ClassifyTaskOutcome(test.reviews); got != test.want {
				t.Fatalf("outcome = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDisabledTaskLoopWritesNothingAndReturnsOriginalEntries(t *testing.T) {
	entries := []proto.AssistantEntry{{ID: "entry-disabled", Text: "memory body that must not be retained"}}
	at := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	for _, switches := range [][2]string{{"", ""}, {"1", ""}, {"", "1"}, {"true", "1"}, {"1", "yes"}} {
		store := useLiveTaskLoop(t)
		getenv := taskLoopEnv(switches[0], switches[1])
		got := RecordTaskInjections(getenv, "task-disabled", "handoff", entries, at)
		if len(got) != 1 || &got[0] != &entries[0] {
			t.Fatalf("switches %v: disabled path copied or changed entries", switches)
		}
		RecordTaskOutcome(getenv, "task-disabled", at, []LessonReview{{verdict: "rework"}})
		if len(store.Deliveries()) != 0 || len(store.Results()) != 0 {
			t.Fatalf("switches %v: disabled path wrote experiment state", switches)
		}
	}
}

func TestTaskInjectionsAreIdempotentAndTextFree(t *testing.T) {
	store := useLiveTaskLoop(t)
	getenv := taskLoopEnv("1", "1")
	at := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	entries := []proto.AssistantEntry{
		{ID: "entry-a", Text: "first private memory body"},
		{ID: "entry-b", Text: "second private memory body"},
	}
	first := RecordTaskInjections(getenv, "task-a", "handoff", entries, at)
	second := RecordTaskInjections(getenv, "task-a", "handoff", entries, at.Add(time.Hour))
	if len(first) != 2 || len(second) != 0 {
		t.Fatalf("delivery lengths = first %d, second %d; want 2 and 0", len(first), len(second))
	}
	deliveries := store.Deliveries()
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %+v, want two", deliveries)
	}
	for i, id := range []string{"entry-a", "entry-b"} {
		if deliveries[i].EntryID() != id || deliveries[i].TaskID() != "task-a" || deliveries[i].Scene() != "handoff" ||
			deliveries[i].Bytes() != int64(len(entries[i].Text)) || !deliveries[i].DeliveredAt().Equal(at) {
			t.Errorf("delivery %d = %+v, want original metadata and first timestamp", i, deliveries[i])
		}
	}
	if text := fmt.Sprintf("%+v", deliveries); strings.Contains(text, "private memory") {
		t.Fatal("delivery metadata retained memory text")
	}
	if got := RecordTaskInjections(getenv, "", "handoff", entries, at); &got[0] != &entries[0] {
		t.Fatal("a taskless injection changed the old delivery input")
	}
	if got := RecordTaskInjections(getenv, "task-a", "standing", entries[:1], at); len(got) != 1 {
		t.Fatal("the same entry in a different scene was incorrectly suppressed")
	}
}

func TestTaskOutcomeReplayKeepsMemoryQualityIndependent(t *testing.T) {
	store := useLiveTaskLoop(t)
	getenv := taskLoopEnv("1", "1")
	at := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	RecordTaskInjections(getenv, "task-smooth", "handoff", []proto.AssistantEntry{{ID: "entry-smooth", Text: "12345"}}, at)
	RecordTaskOutcome(getenv, "task-smooth", at, []LessonReview{{verdict: "accepted", checks: []LessonCheck{{met: true}}}})
	RecordTaskOutcome(getenv, "task-rework", at, []LessonReview{{verdict: "rework", checks: []LessonCheck{{met: false}}}})
	RecordTaskOutcome(getenv, "task-needs-user", at, []LessonReview{{verdict: "needs_user", checks: []LessonCheck{{met: false}}}})
	RecordTaskOutcome(getenv, "task-smooth", at, []LessonReview{{verdict: "rework"}})
	if got := store.Results(); len(got) != 3 || got[0].Outcome() != OutcomeNeedsUser {
		t.Fatalf("results = %+v, want three stable results with duplicate completion ignored", got)
	}
	bundle := LiveTaskLoopReplay()
	report, err := Evaluate(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if report.totalInjections != 1 || report.totalInjectionBytes != 5 || report.labeledInjections != 0 {
		t.Fatalf("replay injections = total %d, bytes %d, labeled %d", report.totalInjections, report.totalInjectionBytes, report.labeledInjections)
	}
	if report.outcomeTasks != 3 || report.outcomeSuccessful != 1 || report.hitRate != 0 {
		t.Fatalf("replay outcomes = %d/%d, hit rate %v; task results must not label memory", report.outcomeSuccessful, report.outcomeTasks, report.hitRate)
	}
}

func TestTaskLoopStoreZeroValueRejectsInvalidObservations(t *testing.T) {
	var store TaskLoopStore
	at := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	valid := NewTaskDelivery("entry", "task", "handoff", 1, at)
	invalid := []TaskDelivery{
		NewTaskDelivery("", "task", "handoff", 1, at),
		NewTaskDelivery("entry", "", "handoff", 1, at),
		NewTaskDelivery("entry", "task", "", 1, at),
		NewTaskDelivery("entry", "task", "handoff", -1, at),
		NewTaskDelivery("entry", "task", "handoff", 1, time.Time{}),
	}
	for _, delivery := range invalid {
		if store.RecordDelivery(delivery) {
			t.Fatalf("invalid delivery was recorded: %+v", delivery)
		}
	}
	if !store.RecordDelivery(valid) || store.RecordDelivery(valid) || len(store.Deliveries()) != 1 {
		t.Fatal("zero-value store did not preserve first-write idempotency")
	}
	if store.RecordResult(NewTaskResult("", OutcomeSmooth, at)) ||
		store.RecordResult(NewTaskResult("task", "", at)) ||
		store.RecordResult(NewTaskResult("task", OutcomeSmooth, time.Time{})) {
		t.Fatal("an invalid result was recorded")
	}
}

func TestTaskLoopStoreConcurrentUpdatesLoseNothing(t *testing.T) {
	store := NewTaskLoopStore()
	base := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	const updates = 1000
	var wg sync.WaitGroup
	for i := range updates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("%04d", i)
			at := base.Add(time.Duration(i) * time.Nanosecond)
			delivery := NewTaskDelivery("entry-"+id, "shared-task", "handoff", int64(i), at)
			if !store.RecordDelivery(delivery) || store.RecordDelivery(delivery) {
				t.Errorf("delivery %d was not recorded exactly once", i)
			}
			outcomes := []string{OutcomeSmooth, OutcomeRework, OutcomeNeedsUser}
			result := NewTaskResult("shared-task", outcomes[i%len(outcomes)], at)
			if !store.RecordResult(result) || store.RecordResult(result) {
				t.Errorf("result %d was not recorded exactly once", i)
			}
			if i%100 == 0 {
				_ = store.ReplayBundle()
			}
		}()
	}
	wg.Wait()
	deliveries, results := store.Deliveries(), store.Results()
	if len(deliveries) != updates || len(results) != updates {
		t.Fatalf("concurrent updates retained %d deliveries and %d results, want %d each", len(deliveries), len(results), updates)
	}
	for i, delivery := range deliveries {
		if delivery.EntryID() != fmt.Sprintf("entry-%04d", i) || delivery.Bytes() != int64(i) {
			t.Fatalf("sorted delivery %d = %+v, want entry-%d with %d bytes", i, delivery, i, i)
		}
	}
	for i, result := range results {
		wantAt := base.Add(time.Duration(i) * time.Nanosecond)
		if result.TaskID() != "shared-task" || !result.At().Equal(wantAt) {
			t.Fatalf("sorted result %d = %+v, want timestamp %v", i, result, wantAt)
		}
	}
	bundle := store.ReplayBundle()
	if !slices.EqualFunc(bundle.Injections(), store.ReplayBundle().Injections(), func(a, b Injection) bool {
		return a.Bytes() == b.Bytes() && a.Label() == b.Label()
	}) {
		t.Fatal("concurrent snapshot produced an unstable replay")
	}
}
