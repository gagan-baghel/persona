package directionwake

import (
	"testing"
	"time"
)

// All fixtures are fabricated placeholders.

func TestCountStates(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	future := now.Add(2 * time.Hour)

	cases := []struct {
		name string
		in   Inputs
		want State
	}{
		{
			name: "a running task",
			in:   NewInputs(now, 0, "", NewTodo("t1", Active())),
			want: State{active: 1},
		},
		{
			name: "a follow-up",
			in:   NewInputs(now, 1, ""),
			want: State{followups: 1},
		},
		{
			name: "a watch",
			in:   NewInputs(now, 0, "", NewTodo("t1", Watch())),
			want: State{watches: 1},
		},
		{
			name: "a future park",
			in:   NewInputs(now, 0, "", NewTodo("t1", ParkedUntil(future))),
			want: State{parked: 1},
		},
		{
			name: "nothing at all",
			in:   NewInputs(now, 0, ""),
			want: State{},
		},
		{
			name: "only a held can_wait decision blocks",
			in:   NewInputs(now, 0, "", NewTodo("t1", HeldAsk())),
			want: State{heldAsks: []string{"t1"}},
		},
		{
			name: "a past park does not count",
			in:   NewInputs(now, 0, "", NewTodo("t1", ParkedUntil(now.Add(-time.Minute)))),
			want: State{},
		},
		{
			name: "an already pushed owner ask is not a scheduled wake",
			in:   NewInputs(now, 0, "", NewTodo("t1", OwnerAsk())),
			want: State{ownerAsks: 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Count(tc.in)
			if got.Active() != tc.want.active || got.Followups() != tc.want.followups ||
				got.Watches() != tc.want.watches || got.Parked() != tc.want.parked ||
				got.OwnerAsks() != tc.want.ownerAsks {
				t.Fatalf("counts = %+v, want counts %+v", got, tc.want)
			}
			if len(got.HeldAsks()) != len(tc.want.heldAsks) {
				t.Fatalf("held asks = %v, want %v", got.HeldAsks(), tc.want.heldAsks)
			}
		})
	}
}

func TestNothingScheduledAndOnlyHeld(t *testing.T) {
	now := time.Now()
	heldOnly := Count(NewInputs(now, 0, "", NewTodo("t1", HeldAsk())))
	if !heldOnly.NothingScheduled() || !heldOnly.OnlyHeldDecisionLeft() {
		t.Fatalf("held-only state should be nothing-scheduled and only-held: %+v", heldOnly)
	}

	running := Count(NewInputs(now, 0, "", NewTodo("t1", Active(), HeldAsk())))
	if running.NothingScheduled() || running.OnlyHeldDecisionLeft() {
		t.Fatalf("a running task means work remains: %+v", running)
	}

	followup := Count(NewInputs(now, 1, "", NewTodo("t1", HeldAsk())))
	if followup.NothingScheduled() || followup.OnlyHeldDecisionLeft() {
		t.Fatalf("a follow-up means the leader left work scheduled: %+v", followup)
	}

	watch := Count(NewInputs(now, 0, "", NewTodo("t1", Watch(), HeldAsk())))
	if watch.NothingScheduled() || watch.OnlyHeldDecisionLeft() {
		t.Fatalf("a watch means a wake remains: %+v", watch)
	}

	park := Count(NewInputs(now, 0, "", NewTodo("t1", ParkedUntil(now.Add(time.Hour)), HeldAsk())))
	if park.NothingScheduled() || park.OnlyHeldDecisionLeft() {
		t.Fatalf("a future park means a wake remains: %+v", park)
	}

	noAsk := Count(NewInputs(now, 0, ""))
	if !noAsk.NothingScheduled() || noAsk.OnlyHeldDecisionLeft() {
		t.Fatalf("empty state is nothing-scheduled but has no held decision: %+v", noAsk)
	}
}

func TestExcludeTodoRemovesItsScheduledCountersButKeepsHeldAsk(t *testing.T) {
	now := time.Now()
	// The reviewed task itself is in needs_user, so the root already marks it inactive; the
	// explicit exclusion is the defense-in-depth "remove this task" the design asks for.
	w := Count(NewInputs(now, 0, "t1",
		NewTodo("t1", Active(), Watch(), ParkedUntil(now.Add(time.Hour)), HeldAsk()),
		NewTodo("t2", Active()),
	))
	if w.Active() != 1 || w.Watches() != 0 || w.Parked() != 0 {
		t.Fatalf("excluded task counters not removed: %+v", w)
	}
	if len(w.HeldAsks()) != 1 || w.HeldAsks()[0] != "t1" {
		t.Fatalf("the held ask must still be recorded: %v", w.HeldAsks())
	}
	if w.OnlyHeldDecisionLeft() {
		t.Fatalf("the other running task means it is not held-only: %+v", w)
	}
}

func TestWithActive(t *testing.T) {
	w := Count(NewInputs(time.Now(), 0, ""))
	if got := w.WithActive(3).Active(); got != 3 {
		t.Fatalf("WithActive = %d, want 3", got)
	}
}

func TestHeldFallbackDue(t *testing.T) {
	asked := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name        string
		asked, told time.Time
		now         time.Time
		want        bool
	}{
		{"not yet two hours", asked, time.Time{}, asked.Add(2*time.Hour - time.Minute), false},
		{"two hours one minute", asked, time.Time{}, asked.Add(2*time.Hour + time.Minute), true},
		{"exactly two hours", asked, time.Time{}, asked.Add(2 * time.Hour), true},
		{"already told", asked, asked.Add(time.Hour), asked.Add(5 * time.Hour), false},
		{"no asked time", time.Time{}, time.Time{}, asked.Add(3 * time.Hour), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := HeldFallbackDue(c.asked, c.told, c.now, 2*time.Hour); got != c.want {
				t.Fatalf("due = %v, want %v", got, c.want)
			}
		})
	}
}
