package meetingsession_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession"
)

func TestJustMeLifecycleAndContinue(t *testing.T) {
	j := fixedJustMe(t, 0)
	if !j.AwaitingStart() || j.HasStarted() || j.HasEnded() || j.IsHeld() {
		t.Fatal("fresh Just me must be awaiting, open and released")
	}

	started := j.MarkStarted()
	if !started.HasStarted() || started.AwaitingStart() {
		t.Fatal("MarkStarted must start the Just me mark")
	}

	end := at(2 * time.Minute)
	held := started.EndAt(end, meetingsession.HoldHeld())
	if !held.HasEnded() || !held.IsHeld() {
		t.Fatal("EndAt with HoldHeld must record end and hold")
	}
	parts := readJustMe(t, held)
	if !parts.ended || !parts.held || !parts.endedAt.Equal(end) {
		t.Fatalf("unexpected held end parts: %+v", parts)
	}

	// A repeated end keeps the first time and the first hold.
	again := held.EndAt(at(9*time.Minute), meetingsession.HoldReleased())
	if got := readJustMe(t, again); !got.endedAt.Equal(end) || !got.held {
		t.Fatalf("repeat EndAt changed the record: %+v", got)
	}

	// Continuing same work reopens and releases the hold.
	reopened := held.ContinueSameWork()
	if reopened.HasEnded() || reopened.IsHeld() || !reopened.HasStarted() {
		t.Fatal("ContinueSameWork must clear the end and hold while keeping started stage")
	}
}

func TestZeroJustMeRaisesDefect(t *testing.T) {
	var zero meetingsession.JustMe
	raises(t, "meetingsession.JustMe.MarkStarted: the zero JustMe", func() { zero.MarkStarted() })
	raises(t, "meetingsession.JustMe.EndAt: the zero JustMe", func() {
		zero.EndAt(at(0), meetingsession.HoldReleased())
	})
}

func TestJustMeStartDecisionTable(t *testing.T) {
	awaiting := fixedJustMe(t, -time.Minute)
	if v := meetingsession.JustMeStartDecision(awaiting, meetingsession.StartKindNew(), meetingsession.WakeStateLive()); !v.Begins() {
		t.Errorf("awaiting must Begin, got verdict")
	}

	startedOpen := awaiting.MarkStarted()
	// An open (not ended) mark never reopens or drops; it keeps.
	for _, kind := range []meetingsession.StartKind{meetingsession.StartKindSame(), meetingsession.StartKindNew()} {
		if v := meetingsession.JustMeStartDecision(startedOpen, kind, meetingsession.WakeStateLive()); !v.Keeps() {
			t.Errorf("open started + %v must Keep", kind)
		}
	}

	endedReleased := startedOpen.EndAt(at(0), meetingsession.HoldReleased())

	// Ended + new turn + ordinary live start + released => drop.
	if v := meetingsession.JustMeStartDecision(endedReleased, meetingsession.StartKindNew(), meetingsession.WakeStateLive()); !v.Drops() {
		t.Error("ended released + new + live must Drop")
	}
	// Ended + new + woken by report => reopen even though the stored hold was released.
	if v := meetingsession.JustMeStartDecision(endedReleased, meetingsession.StartKindNew(), meetingsession.WakeStateFromReport()); !v.Reopens() {
		t.Error("ended released + new + woken must Reopen")
	}
	// Ended + new + still held => reopen.
	endedHeld := startedOpen.EndAt(at(0), meetingsession.HoldHeld())
	if v := meetingsession.JustMeStartDecision(endedHeld, meetingsession.StartKindNew(), meetingsession.WakeStateLive()); !v.Reopens() {
		t.Error("ended held + new + live must Reopen")
	}
	// Ended + same turn never drops/reopens on this observation; it keeps.
	if v := meetingsession.JustMeStartDecision(endedReleased, meetingsession.StartKindSame(), meetingsession.WakeStateFromReport()); !v.Keeps() {
		t.Error("ended + same must Keep")
	}
}
