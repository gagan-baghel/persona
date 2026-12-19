package meetingsession_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/meetingsession"
)

func TestTurnSweepStartWindowBoundary(t *testing.T) {
	now := at(0)

	// A never-started mark exactly 10 minutes old survives (the old code used strict `>`).
	exact := agentTurnAt(t, at(-10*time.Minute))
	if got := meetingsession.TurnSweep(exact, now); !isKeep(got) {
		t.Errorf("exactly 10m awaiting = %v, want Keep", actionName(got))
	}

	// One nanosecond over is dropped.
	over := agentTurnAt(t, at(-10*time.Minute-time.Nanosecond))
	if got := meetingsession.TurnSweep(over, now); !got.IsDrop() {
		t.Errorf("10m+1ns awaiting = %v, want Drop", actionName(got))
	}
}

func TestTurnSweepRunMaxBoundary(t *testing.T) {
	now := at(0)
	started := func(sentOffset time.Duration) meetingsession.Turn {
		return agentTurnAt(t, at(sentOffset)).MarkStarted()
	}

	exact := started(-3 * time.Hour)
	if got := meetingsession.TurnSweep(exact, now); !isKeep(got) {
		t.Errorf("exactly 3h open = %v, want Keep", actionName(got))
	}

	over := started(-3*time.Hour - time.Nanosecond)
	if got := meetingsession.TurnSweep(over, now); !got.IsCloseRunMax() {
		t.Errorf("3h+1ns open = %v, want CloseRunMax", actionName(got))
	}

	// A mark that reached 3h but is still within the start window cannot happen once started; the run-max rule is
	// the one that closes a long-running open turn.
	if got := meetingsession.TurnSweep(started(-2*time.Hour), now); !isKeep(got) {
		t.Errorf("2h open = %v, want Keep", actionName(got))
	}
}

func TestTurnSweepKeepWindowBoundary(t *testing.T) {
	now := at(0)
	withEnd := func(endOffset time.Duration) meetingsession.Turn {
		// sent well before the end so the run-max branch cannot fire on an open mark (it is ended anyway).
		sent := at(-25 * time.Hour)
		return agentTurnAt(t, sent).MarkStarted().EndAt(at(endOffset))
	}

	exact := withEnd(-24 * time.Hour)
	if got := meetingsession.TurnSweep(exact, now); !isKeep(got) {
		t.Errorf("ended exactly 24h ago = %v, want Keep", actionName(got))
	}

	over := withEnd(-24*time.Hour - time.Nanosecond)
	if got := meetingsession.TurnSweep(over, now); !got.IsDrop() {
		t.Errorf("ended 24h+1ns ago = %v, want Drop", actionName(got))
	}
}

func TestTurnSweepUnknownTimestampIsAncient(t *testing.T) {
	// A row whose sent time is the zero instant must not survive the start window.
	turn := meetingsession.NewTurn(fixedRef(t), fixedDomain(t), instant.At(time.Time{}), meetingsession.AudienceAgent())
	if got := meetingsession.TurnSweep(turn, at(0)); !got.IsDrop() {
		t.Errorf("unknown sent awaiting = %v, want Drop", actionName(got))
	}
}

func TestJustMeSweepTotalWindowBoundary(t *testing.T) {
	now := at(0)
	mark := func(offset time.Duration) meetingsession.JustMe {
		return fixedJustMe(t, offset)
	}

	// 3h + 2m = 182 minutes is the outer drop line, inclusive.
	exact := mark(-(3*time.Hour + 2*time.Minute))
	if got := meetingsession.JustMeSweep(exact, now); !isKeep(got) {
		t.Errorf("exactly 182m = %v, want Keep", actionName(got))
	}
	over := mark(-(3*time.Hour + 2*time.Minute + time.Nanosecond))
	if got := meetingsession.JustMeSweep(over, now); !got.IsDrop() {
		t.Errorf("182m+1ns = %v, want Drop", actionName(got))
	}
}

func TestJustMeSweepEndGraceBoundaryAndHold(t *testing.T) {
	now := at(0)
	ended := func(endOffset time.Duration, held meetingsession.Hold) meetingsession.JustMe {
		return fixedJustMe(t, -10*time.Minute).MarkStarted().EndAt(at(endOffset), held)
	}

	// Released end exactly two minutes ago survives (inclusive).
	exact := ended(-2*time.Minute, meetingsession.HoldReleased())
	if got := meetingsession.JustMeSweep(exact, now); !isKeep(got) {
		t.Errorf("released end exactly 2m = %v, want Keep", actionName(got))
	}
	// Released end past the grace is dropped.
	over := ended(-2*time.Minute-time.Nanosecond, meetingsession.HoldReleased())
	if got := meetingsession.JustMeSweep(over, now); !got.IsDrop() {
		t.Errorf("released end 2m+1ns = %v, want Drop", actionName(got))
	}
	// A held end past the grace survives for the background report.
	held := ended(-3*time.Minute, meetingsession.HoldHeld())
	if got := meetingsession.JustMeSweep(held, now); !isKeep(got) {
		t.Errorf("held end 3m = %v, want Keep", actionName(got))
	}
	// The outer total window still drops a held mark that is ancient.
	ancientHeld := fixedJustMe(t, -(3*time.Hour+3*time.Minute)).
		MarkStarted().
		EndAt(at(-3*time.Hour), meetingsession.HoldHeld())
	if got := meetingsession.JustMeSweep(ancientHeld, now); !got.IsDrop() {
		t.Errorf("ancient held = %v, want Drop", actionName(got))
	}
}

func TestJustMeWithinMaxIsInclusive(t *testing.T) {
	// A mark sent exactly 3h before the reading is inside the inclusive visibility window.
	mark := fixedJustMe(t, -3*time.Hour)
	if !mark.WithinMax(at(0)) {
		t.Error("exactly 3h old must be within max (inclusive)")
	}
	if mark.WithinMax(at(time.Nanosecond)) {
		t.Error("3h+1ns old must be outside max")
	}
}

// isKeep reports whether a sweep action is the keep action.
func isKeep(a meetingsession.SweepAction) bool { return !a.IsDrop() && !a.IsCloseRunMax() }

// actionName renders a sweep action for failure messages.
func actionName(a meetingsession.SweepAction) string {
	switch {
	case a.IsDrop():
		return "Drop"
	case a.IsCloseRunMax():
		return "CloseRunMax"
	default:
		return "Keep"
	}
}
