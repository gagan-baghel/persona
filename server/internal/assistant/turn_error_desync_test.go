//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	desyncText  = "agent executor error: expected pending tool step at index 7, got status CORTEX_STEP_STATUS_CANCELED"
	doneText    = "agent executor error: expected pending tool step at index 5, got status CORTEX_STEP_STATUS_DONE"
	plannerText = "agent executor error: expected tool step at index 6, got CORTEX_STEP_TYPE_PLANNER_RESPONSE"
)

// desyncTurn is s1's turn ended by a runtime step desync its runtime vouches for (#18239).
func desyncTurn(id, text string) proto.Session {
	c := apiErrorTurn(id, text)
	c.TurnErrorKind, c.TurnErrorCode = proto.TurnErrorTransient, proto.TurnErrorRuntimeStepDesync
	return c
}

// The service's bare 400 the runtime vouches for keeps its own code over the words of a 400 and stops on its own card in
// the default tier (guided / empty / legacy model_led): no continue, no wake, no backup launcher, no wake after an
// outage. The words without the code stay as before. Autonomous bounded 1+1 recovery is covered in turnrecovery/integration.
func TestUpstreamInvalidArgumentStopsInDefaultTier(t *testing.T) {
	bare := apiErrorTurn("s1", "INVALID_ARGUMENT (code 400): Request contains an invalid argument. (not run: run_command)")
	bare.TurnErrorKind, bare.TurnErrorCode = proto.TurnErrorTransient, proto.TurnErrorUpstreamInvalidArgument
	if c := bare; !upstreamInvalidArgument(c) || sessionTurnErrorCode(c) != proto.TurnErrorUpstreamInvalidArgument || turnErrorTransient(c) ||
		transientRateLimited(c) || limitFallbackModelRoute(c) || sessionResumableAfterOutage(c) || upstreamInvalidArgument(apiErrorTurn("s1", c.TurnError)) {
		t.Fatal("the bare 400 is not read as its own code that nothing continues, or its words alone are")
	}
	for _, tier := range []string{"", orchestrationGuided, " model_led "} {
		s, f := workService(t) // the triage on, with automatic continuation and wakes
		setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = tier })
		f.setSessions("box", bare)
		triage(t, s, "s1")
		s.workTick(context.Background(), time.Now().Add(time.Hour))
		e, want := entryOf(t, s, "s1"), workT(s.lang(context.Background()), "upstream_invalid_argument_ask", i18n.Args{"error": bare.TurnError})
		if e.WakeAt != nil || e.Work.On != proto.WaitUser || len(e.Work.Questions) != 1 || e.Work.Questions[0].Question != want || len(f.sentToAgents()) != 0 {
			t.Fatalf("%q: %+v, sent %v; want a stop on the bare-400 card", tier, e, f.sentToAgents())
		}
	}
}

func TestRuntimeStepDesyncContinuesOncePerInput(t *testing.T) {
	s, f := transientService(t)
	text := desyncText + " (not run: mcp_github_search)"
	f.setSessions("box", desyncTurn("s1", text))
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
		t.Fatalf("desync was not scheduled to continue: %+v", e)
	}
	if want := workT(s.lang(context.Background()), "runtime_step_desync_retrying"); e.Work.Line != want {
		t.Fatalf("line = %q, want %q", e.Work.Line, want)
	}
	s.workTick(context.Background(), *e.WakeAt)
	got := f.sentToAgents()
	if len(got) != 1 || !strings.Contains(got[0], "mcp_github_search") || strings.Contains(got[0], "index 7") ||
		got[0] == "s1: "+autoContinueTextForTest(continueText) {
		t.Fatalf("desync continuation = %v, want the runtime-cancel message naming the tool", got)
	}
	f.mu.Lock()
	requireAutoContinueSource(t, f.agentSent[0])
	f.mu.Unlock()

	// The continued turn desyncs again, with no input in between: stopped, the error shown.
	s.workStarted(context.Background(), "box", "s1", time.Now())
	again := desyncTurn("s1", text)
	again.UpdatedAt = turnEnd.Add(time.Minute)
	f.setSessions("box", again)
	triage(t, s, "s1")
	stopped := workT(s.lang(context.Background()), "runtime_step_desync_stopped", i18n.Args{"error": ""})
	stopped = strings.TrimRight(stopped[:strings.LastIndexAny(stopped, ":：")], " ")
	if e := entryOf(t, s, "s1"); e.WakeAt != nil || !e.Work.WakeAt.IsZero() || !strings.HasPrefix(e.Work.Line, stopped) ||
		!strings.Contains(e.Work.Wait, "mcp_github_search") {
		t.Fatalf("a second desync in a row was scheduled again: %+v", e)
	}
	s.workTick(context.Background(), time.Now().Add(time.Hour))
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("second desync was continued: %v", got)
	}

	// The owner's next input desyncs too: that input gets its own one continue.
	s.workStarted(context.Background(), "box", "s1", time.Now())
	next := desyncTurn("s1", text)
	next.UpdatedAt = turnEnd.Add(2 * time.Minute)
	f.setSessions("box", next)
	triage(t, s, "s1")
	e = entryOf(t, s, "s1")
	if e.WakeAt == nil {
		t.Fatalf("a desync after a new input was not continued: %+v", e)
	}
	s.workTick(context.Background(), *e.WakeAt)
	if got := f.sentToAgents(); len(got) != 2 {
		t.Fatalf("after a new input: sent %v", got)
	}
}

func TestRuntimeStepDesyncAfterAnotherTransientErrorStillContinuesOnce(t *testing.T) {
	s, f := transientService(t)
	f.setSessions("box", apiErrorTurn("s1", "API Error: 503 Service Unavailable"))
	triage(t, s, "s1")
	s.workTick(context.Background(), *entryOf(t, s, "s1").WakeAt)
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("503 was not continued: %v", got)
	}
	s.workStarted(context.Background(), "box", "s1", time.Now())
	c := desyncTurn("s1", desyncText)
	c.UpdatedAt = turnEnd.Add(time.Minute)
	f.setSessions("box", c)
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil {
		t.Fatalf("an earlier 503 used up the desync's continue: %+v", e)
	}
	s.workTick(context.Background(), *e.WakeAt)
	if got := f.sentToAgents(); len(got) != 2 || strings.HasSuffix(got[1], continueText) {
		t.Fatalf("desync after 503: sent %v", got)
	}
}

func TestAssistantRuntimeStepDesyncContinues(t *testing.T) {
	s, f := transientService(t)
	c := desyncTurn("s1", desyncText)
	c.Assistant = true
	f.setSessions("box", c)
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
		t.Fatalf("assistant desync was not scheduled: %+v", e)
	}
	// Without the runtime's code the same words stay where they were: permanent, never continued.
	s2, f2 := transientService(t)
	plain := apiErrorTurn("s1", desyncText)
	plain.Assistant = true
	f2.setSessions("box", plain)
	triage(t, s2, "s1")
	if e, ok := s2.workEntry([2]string{"box", "s1"}); ok && e.WakeAt != nil {
		t.Fatalf("an uncoded cancel was continued: %+v", e)
	}
}

// A collision desync (the expected step already ran, or a planner response took its place) continues once too, with
// the check-first message and no tool named as not run, even when the text lists some.
func TestRuntimeStepDesyncCollisionContinuesWithTheCheckFirstMessage(t *testing.T) {
	for _, text := range []string{doneText, plannerText + " (not run: run_command)"} {
		s, f := transientService(t)
		f.setSessions("box", desyncTurn("s1", text))
		triage(t, s, "s1")
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
			t.Fatalf("%q: collision was not scheduled to continue: %+v", text, e)
		}
		s.workTick(context.Background(), *e.WakeAt)
		got := f.sentToAgents()
		want := prompts.RenderRuntimeStepDesyncContinue(answerLanguage(s.hello(context.Background()).Locale), nil, true)
		if len(got) != 1 || !strings.HasSuffix(got[0], want) || strings.Contains(got[0], "run_command") {
			t.Fatalf("%q: collision continuation = %v, want the check-first message", text, got)
		}
	}
}
