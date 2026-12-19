package meetingsession_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/meetingsession"
)

func TestTurnLifecycleTransitions(t *testing.T) {
	turn := agentTurn(t, 0)
	if !turn.AwaitingStart() || turn.HasStarted() || turn.HasEnded() || !turn.IsOpen() {
		t.Fatalf("fresh turn must be awaiting/open: %+v", readTurn(t, turn))
	}
	if turn.IsPersona() {
		t.Fatal("agent turn must not be persona")
	}

	started := turn.MarkStarted()
	if !started.HasStarted() || started.AwaitingStart() || started.HasEnded() || !started.IsOpen() {
		t.Fatal("MarkStarted must start the turn and leave it open")
	}

	end := at(2 * time.Minute)
	ended := started.EndAt(end)
	if !ended.HasEnded() || ended.IsOpen() {
		t.Fatal("EndAt must end the turn")
	}
	parts := readTurn(t, ended)
	if !parts.ended || !parts.endedAt.Equal(end) {
		t.Fatalf("ended at %v, want %v", parts.endedAt, end)
	}

	// A repeated end keeps the first time.
	later := at(9 * time.Minute)
	again := ended.EndAt(later)
	if got := readTurn(t, again).endedAt; !got.Equal(end) {
		t.Fatalf("repeat EndAt changed the end to %v, want first %v", got, end)
	}
}

func TestPersonaAudienceIsKeptThroughTransitions(t *testing.T) {
	turn := personaTurn(t, 0).MarkStarted().EndAt(at(time.Minute))
	if !turn.IsPersona() {
		t.Fatal("persona audience lost through transitions")
	}
	if got := readTurn(t, turn).persona; !got {
		t.Fatal("visitor did not report persona audience")
	}
}

func TestZeroTurnMethodsRaiseDefect(t *testing.T) {
	var zero meetingsession.Turn
	raises(t, "meetingsession.Turn.MarkStarted: the zero Turn", func() { zero.MarkStarted() })
	raises(t, "meetingsession.Turn.HasStarted: the zero Turn", func() { _ = zero.HasStarted() })
	raises(t, "meetingsession.Turn.StopEnds: the zero Turn", func() {
		_ = zero.StopEnds(meetingsession.StopStatusDone(), at(0), meetingsession.RestartStateLive())
	})
}

func TestStopEndsTable(t *testing.T) {
	sent := at(-10 * time.Minute)
	started := agentTurnAt(t, sent).MarkStarted()

	cases := []struct {
		name      string
		status    meetingsession.StopStatus
		updatedAt instant.Instant
		restart   meetingsession.RestartState
		want      bool
	}{
		{"done after send", meetingsession.StopStatusDone(), at(-9 * time.Minute), meetingsession.RestartStateLive(), true},
		{"idle after send", meetingsession.StopStatusIdle(), at(-9 * time.Minute), meetingsession.RestartStateLive(), true},
		{"interrupted after send", meetingsession.StopStatusInterrupted(), at(-9 * time.Minute), meetingsession.RestartStateLive(), true},
		{"offline after send", meetingsession.StopStatusOffline(), at(-9 * time.Minute), meetingsession.RestartStateLive(), true},
		{"other status never ends", meetingsession.StopStatusOther(), at(-9 * time.Minute), meetingsession.RestartStateLive(), false},
		{"row time exactly at send is not strictly after", meetingsession.StopStatusDone(), sent, meetingsession.RestartStateLive(), false},
		{"row time before send does not end live", meetingsession.StopStatusDone(), at(-11 * time.Minute), meetingsession.RestartStateLive(), false},
		{"restart ends regardless of row time", meetingsession.StopStatusDone(), at(-11 * time.Minute), meetingsession.RestartStateRestarted(), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := started.StopEnds(tc.status, tc.updatedAt, tc.restart); got != tc.want {
				t.Errorf("StopEnds = %v, want %v", got, tc.want)
			}
		})
	}

	// An unstarted mark is not ended by a stop row.
	awaiting := agentTurnAt(t, sent)
	if awaiting.StopEnds(meetingsession.StopStatusDone(), at(-9*time.Minute), meetingsession.RestartStateLive()) {
		t.Error("awaiting (never started) turn must not be ended by a stop")
	}
	// An already ended mark is not ended again.
	ended := started.EndAt(at(-8 * time.Minute))
	if ended.StopEnds(meetingsession.StopStatusDone(), at(-7*time.Minute), meetingsession.RestartStateLive()) {
		t.Error("ended turn must not be ended again by a stop")
	}
}

func TestPromptClearsTable(t *testing.T) {
	sent := at(-5 * time.Minute)

	agentOpen := agentTurnAt(t, sent)
	if !agentOpen.PromptClears(opt.None[instant.Instant]()) {
		t.Error("agent open turn with no spooled time must clear")
	}
	if !agentOpen.PromptClears(opt.Some(at(-4 * time.Minute))) {
		t.Error("prompt spooled strictly after send must clear")
	}
	if agentOpen.PromptClears(opt.Some(sent)) {
		t.Error("prompt spooled exactly at send must not clear (strict)")
	}
	if agentOpen.PromptClears(opt.Some(at(-6 * time.Minute))) {
		t.Error("prompt spooled before send must not clear")
	}

	personaOpen := personaTurnAt(t, sent)
	if personaOpen.PromptClears(opt.None[instant.Instant]()) {
		t.Error("persona conversation prompt must never clear the meeting mark")
	}

	ended := agentOpen.EndAt(at(-1 * time.Minute))
	if ended.PromptClears(opt.None[instant.Instant]()) {
		t.Error("ended turn must not be cleared by a prompt")
	}
}

func TestTurnStartDecisionTable(t *testing.T) {
	sent := at(-time.Minute)

	awaiting := agentTurnAt(t, sent)
	if v := meetingsession.TurnStartDecision(awaiting, meetingsession.StartKindNew()); !v.Begins() {
		t.Errorf("awaiting + new must Begin, got %+v", v)
	}

	startedOpen := awaiting.MarkStarted()
	if v := meetingsession.TurnStartDecision(startedOpen, meetingsession.StartKindSame()); !v.Continues() {
		t.Errorf("started open + same must Continue, got %+v", v)
	}
	if v := meetingsession.TurnStartDecision(startedOpen, meetingsession.StartKindNew()); !v.Superseded() {
		t.Errorf("started open + new must Supersede, got %+v", v)
	}

	ended := startedOpen.EndAt(at(0))
	if v := meetingsession.TurnStartDecision(ended, meetingsession.StartKindSame()); !v.Superseded() {
		t.Errorf("ended + same must Supersede, got %+v", v)
	}
	if v := meetingsession.TurnStartDecision(ended, meetingsession.StartKindNew()); !v.Superseded() {
		t.Errorf("ended + new must Supersede, got %+v", v)
	}
}

// agentTurnAt builds an agent turn sent at an arbitrary instant offset.
func agentTurnAt(t *testing.T, sent instant.Instant) meetingsession.Turn {
	t.Helper()
	return meetingsession.NewTurn(fixedRef(t), fixedDomain(t), sent, meetingsession.AudienceAgent())
}

// personaTurnAt builds a persona turn sent at an arbitrary instant offset.
func personaTurnAt(t *testing.T, sent instant.Instant) meetingsession.Turn {
	t.Helper()
	return meetingsession.NewTurn(fixedRef(t), fixedDomain(t), sent, meetingsession.AudiencePersona())
}
