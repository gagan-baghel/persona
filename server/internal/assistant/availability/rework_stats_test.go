package availability

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The tier x worker-model read (#31963): dispatches from model_routing, pass/rework/rounds/duration from the
// task_reviewed events that now carry the worker snapshot, and escalations from the ladder event.
func TestSummarizeRework(t *testing.T) {
	day := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	since := day.Add(-time.Hour)
	ev := func(at time.Time, kind string, detail map[string]any) db.WorkEvent {
		b, _ := json.Marshal(detail) // as the store returns them
		var d map[string]any
		_ = json.Unmarshal(b, &d)
		return db.WorkEvent{At: at, Kind: kind, Detail: d}
	}
	review := func(at time.Time, todo, verdict, tier, model, effort, kind string, rounds int) db.WorkEvent {
		return ev(at, TaskReviewedEvent, map[string]any{"todo": todo, "verdict": verdict, "round": rounds + 1,
			"rework_rounds": rounds, "tier": tier, "worker_model": model, "worker_effort": effort, "rework_kind": kind})
	}
	routing := func(at time.Time, todo, tier, model, effort string, active bool) db.ModelRoutingRow {
		return db.ModelRoutingRow{At: at, TodoID: todo, Tier: tier, Model: model, Effort: effort, Active: active}
	}
	routings := []db.ModelRoutingRow{
		// t1: seed at 08:30 (before the 09:00 window), then seed again at 09:10 and codex at 09:30.
		routing(day.Add(-90*time.Minute), "t1", "dev", "seed", "max", true),
		routing(day.Add(10*time.Minute), "t1", "dev", "seed", "max", true),
		routing(day.Add(30*time.Minute), "t1", "dev", "gpt-6.2-sol", "max", true),
		routing(day.Add(12*time.Minute), "", "main", "seed", "max", true),           // a conversation routing, not a task
		routing(day, "t2", "review", "sonnet", "medium", true),                      // t2's first dispatch, five minutes before acceptance
		routing(day.Add(13*time.Minute), "t2", "review", "sonnet", "medium", false), // inactive trial: not counted
	}
	events := []db.WorkEvent{
		// t1 reworked once on seed (repeated_error), then accepted on codex after one rework round: the acceptance
		// attributes to codex, and its duration runs from t1's first in-window dispatch (09:10).
		review(day.Add(20*time.Minute), "t1", reviewRework, "dev", "seed", "max", "repeated_error", 1),
		ev(day.Add(25*time.Minute), ReworkEscalatedEvent, map[string]any{"todo": "t1", "tier": "dev",
			"from_model": "seed", "from_effort": "max", "action": "next"}),
		review(day.Add(40*time.Minute), "t1", reviewAccepted, "dev", "gpt-6.2-sol", "max", "", 1),
		// t2: first-pass acceptance on sonnet, zero rounds.
		review(day.Add(5*time.Minute), "t2", reviewAccepted, "review", "sonnet", "medium", "", 0),
		// An acceptance without any routing row in the window still counts the review cell; no duration.
		review(day.Add(50*time.Minute), "t3", reviewAccepted, "core", "opus", "high", "", 0),
		// Old events before the window are ignored.
		review(since.Add(-time.Minute), "t4", reviewAccepted, "dev", "seed", "max", "", 0),
	}
	got := SummarizeRework(since, routings, events)
	want := reworkStats{ByTierModel: []reworkTierModel{
		{Tier: "dev", Model: "gpt-6.2-sol", Effort: "max", Dispatches: 1, Accepted: 1,
			ReworkRounds: 1, AvgReworkRounds: 1, AvgDurationSeconds: 30 * 60},
		{Tier: "review", Model: "sonnet", Effort: "medium", Dispatches: 1, Accepted: 1,
			FirstPass: 1, FirstPassRate: 1, AvgDurationSeconds: 5 * 60},
		{Tier: "dev", Model: "seed", Effort: "max", Dispatches: 1, ReworkEvents: 1, Escalations: 1},
		{Tier: "core", Model: "opus", Effort: "high", Accepted: 1, FirstPass: 1, FirstPassRate: 1},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rework stats\n got %+v\nwant %+v", got, want)
	}
}

// A task whose first dispatch is before the window gives no duration rather than an invented one.
func TestSummarizeReworkDurationNeedsInWindowDispatch(t *testing.T) {
	day := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	since := day.Add(-time.Hour)
	routings := []db.ModelRoutingRow{{At: day.Add(-2 * time.Hour), TodoID: "t1", Tier: "dev", Model: "seed", Active: true}}
	events := []db.WorkEvent{{At: day, Kind: TaskReviewedEvent, Detail: map[string]any{
		"todo": "t1", "verdict": reviewAccepted, "rework_rounds": 0, "tier": "dev", "worker_model": "seed"}}}
	got := SummarizeRework(since, routings, events)
	if len(got.ByTierModel) != 1 {
		t.Fatalf("one cell expected, got %+v", got.ByTierModel)
	}
	c := got.ByTierModel[0]
	if c.Dispatches != 0 || c.Accepted != 1 || c.FirstPass != 1 || c.AvgDurationSeconds != 0 {
		t.Fatalf("unexpected cell: %+v", c)
	}
}
