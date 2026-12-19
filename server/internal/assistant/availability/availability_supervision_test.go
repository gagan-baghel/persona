package availability

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The supervision read (#5086): acceptances, those settled, reopens within a day and rework rounds by the reviewer's
// model and effort, and a supervisor conversation's day of output next to that day's acceptances.
func TestSummarizeSupervision(t *testing.T) {
	day := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	since := day.Add(-time.Hour)
	now := since.Add(48 * time.Hour)
	ev := func(at time.Time, session, kind string, detail map[string]any) db.WorkEvent {
		b, _ := json.Marshal(detail) // as the store returns them
		var d map[string]any
		_ = json.Unmarshal(b, &d)
		machine := "server"
		if kind != RoundEvent {
			machine, session = "", ""
		}
		return db.WorkEvent{At: at, MachineID: machine, SessionID: session, Kind: kind, Detail: d}
	}
	reviewed := func(at time.Time, by, role, todo, verdict string, rounds int, model, effort string) db.WorkEvent {
		return ev(at, "", TaskReviewedEvent, map[string]any{"todo": todo, "verdict": verdict, "round": rounds + 5, "rework_rounds": rounds,
			"conversation": by, "role": role, "model": model, "effort": effort})
	}
	round := func(at time.Time, session string, tokens int, model, effort string) db.WorkEvent {
		d := map[string]any{"source": proto.SourceSupervision, "seconds": 10.0, "main": false, "model": model, "effort": effort}
		if tokens > 0 {
			d["output_tokens"] = tokens
		}
		return ev(at, session, RoundEvent, d)
	}
	events := []db.WorkEvent{
		// Before the window: only what the first difference is taken from; its acceptance is not counted.
		round(since.Add(-2*time.Hour), "bg", 1000, "small", "medium"),
		reviewed(since.Add(-2*time.Hour), "bg", SupervisorBackground, "old", reviewAccepted, 0, "small", "medium"),
		round(day, "bg", 1500, "small", "medium"),
		reviewed(day, "bg", SupervisorBackground, "t1", reviewRework, 1, "small", "medium"),
		reviewed(day.Add(time.Minute), "bg", SupervisorBackground, "t1", reviewAccepted, 1, "small", "medium"),
		reviewed(day.Add(2*time.Minute), "bg", SupervisorBackground, "t2", reviewAccepted, 2, "small", "medium"),
		round(day.Add(3*time.Minute), "bg", 1800, "small", "medium"),
		// t1 is reopened, twice: its acceptance counts as reopened once. A reopen of a task nobody accepted counts nothing.
		ev(day.Add(time.Hour), "", todoReopenedEvent, map[string]any{"todo": "t1"}),
		ev(day.Add(2*time.Hour), "", todoReopenedEvent, map[string]any{"todo": "t1"}),
		ev(day.Add(2*time.Hour), "", todoReopenedEvent, map[string]any{"todo": "t9"}),
		// Accepted again after one more round: a second acceptance, charged that round alone (the event's own count,
		// not the ledger's running one).
		reviewed(day.Add(3*time.Hour), "bg", SupervisorBackground, "t1", reviewAccepted, 1, "small", "medium"),
		// A reopen more than a day after the acceptance is not held against it.
		reviewed(day.Add(4*time.Minute), "bg", SupervisorBackground, "t5", reviewAccepted, 0, "small", "medium"),
		ev(day.Add(30*time.Hour), "", todoReopenedEvent, map[string]any{"todo": "t5"}),
		// A task leader's agent: a row by its model, no day of its own.
		reviewed(day.Add(5*time.Minute), "lead-agent", SupervisorTaskLeader, "w1", reviewRework, 1, "top", "medium"),
		reviewed(day.Add(6*time.Minute), "lead-agent", SupervisorTaskLeader, "w1", reviewAccepted, 1, "top", "medium"),
		// The next day it runs a stronger model: a new transcript counts from zero, and a round with no count adds nothing.
		round(day.Add(24*time.Hour), "bg", 400, "big", "high"),
		round(day.Add(24*time.Hour+time.Minute), "bg", 0, "big", "high"),
		// Its acceptance is less than a day old at the read: not settled, and its reopen waits with it.
		reviewed(day.Add(24*time.Hour+2*time.Minute), "bg", SupervisorBackground, "t3", reviewAccepted, 0, "big", "high"),
		ev(day.Add(25*time.Hour), "", todoReopenedEvent, map[string]any{"todo": "t3"}),
		// The main conversation accepted one on a model its node did not name; a conversation that reviewed nothing has no row.
		round(day, "main", 5000, "", ""),
		round(day.Add(time.Minute), "main", 9000, "", ""),
		ev(day.Add(2*time.Minute), "", TaskReviewedEvent, map[string]any{"todo": "t4", "verdict": reviewAccepted, "round": 0, "rework_rounds": 0, "conversation": "main", "role": SupervisorMain}),
		round(day, "side", 100, "small", "medium"),
		round(day.Add(time.Minute), "side", 300, "small", "medium"),
	}
	slices.SortStableFunc(events, func(a, b db.WorkEvent) int { return a.At.Compare(b.At) }) // oldest first, as the store gives them
	got := SummarizeSupervision(since, now, events, time.UTC)
	want := supervisionStats{
		ByModel: []supervisorModel{
			{Model: "small", Effort: "medium", Accepted: 4, Settled: 4, Reopened: 1, ReworkRounds: 4, ReworkRoundsPerTask: 1},
			{Model: "", Effort: "", Accepted: 1, Settled: 1},
			{Model: "big", Effort: "high", Accepted: 1},
			{Model: "top", Effort: "medium", Accepted: 1, Settled: 1, ReworkRounds: 1, ReworkRoundsPerTask: 1},
		},
		Days: []supervisorDay{
			{Day: "2026-03-03", Conversation: "bg", Role: SupervisorBackground, Model: "big", Effort: "high", Accepted: 1, OutputTokens: 400},
			{Day: "2026-03-02", Conversation: "bg", Role: SupervisorBackground, Model: "small", Effort: "medium", Accepted: 4, OutputTokens: 800},
			{Day: "2026-03-02", Conversation: "main", Role: SupervisorMain, Accepted: 1, OutputTokens: 4000},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("supervision\n got %+v\nwant %+v", got, want)
	}
	if all := SummarizeAvailability(48, since, events, time.UTC, nil, nil); !reflect.DeepEqual(all.Supervision, want) {
		t.Fatalf("the availability read's supervision: %+v", all.Supervision)
	}
}
