//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func assertNotAutoContinued(t *testing.T, s *Service, f *fakeHub, c proto.Session) {
	t.Helper()
	f.setSessions("box", c)
	triage(t, s, "s1")
	if e, ok := s.workEntry([2]string{"box", "s1"}); ok && (e.WakeAt != nil || !e.Work.WakeAt.IsZero()) {
		t.Fatalf("scheduled an automatic continuation: %+v", e)
	}
	s.workTick(context.Background(), time.Now().Add(time.Hour))
	if got := f.sentToAgents(); len(got) != 0 {
		t.Fatalf("automatically continued: %v", got)
	}
}

// An exhausted account is not continued automatically for coding Agents or Assistant conversations.
func TestAccountExhaustionDoesNotAutoContinueByDefault(t *testing.T) {
	for _, tc := range []struct {
		assistant bool
		errText   string
	}{
		{false, "API Error: 503 no other eligible account"},
		{false, "API Error: 503 no eligible upstream account"},
		{false, "API Error: 503 the upstream request failed and no other eligible upstream account"},
		{false, "API Error: 503 upstream attempt budget is exhausted"}, {false, "API Error: 503 no eligible upstream"},
		{true, "API Error: 503 no eligible upstream account"},
		{true, "API Error: 503 the upstream request failed and no other eligible upstream account"},
	} {
		t.Run(map[bool]string{false: "agent ", true: "assistant "}[tc.assistant]+tc.errText, func(t *testing.T) {
			s, f := transientService(t)
			c := apiErrorTurn("s1", tc.errText)
			c.Assistant = tc.assistant
			assertNotAutoContinued(t, s, f, c)
		})
	}
}

func TestLocalNetworkFailureDoesNotAutoContinue(t *testing.T) {
	const longNoHost = `API Error: Post "https://gateway.example.com/v1/projects/example-project/locations/global/publishers/example/models/example-model-long-endpoint-path-beyond-two-hundred-chars:streamGenerateContent?alt=sse": dial tcp: lookup gateway.example.com: no such host`
	for _, tc := range []struct {
		assistant     bool
		kind, errText string
	}{
		{false, "", "API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)"},
		{false, "", "dial tcp 203.0.113.1:443: connect: no route to host"},
		{false, "", longNoHost},
		{false, proto.TurnErrorTransient, "stream disconnected before completion: custom provider connection failed: DNS 解析失败"},
		{true, "", "API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)"},
		{true, "", `Post "https://api.example.com": proxyconnect tcp: dial tcp 127.0.0.1:7890: i/o timeout`},
	} {
		t.Run(tc.errText, func(t *testing.T) {
			s, f := workService(t) // decide on: must stay blocked/transient with no Needs-you card
			c := apiErrorTurn("s1", tc.errText)
			c.Assistant, c.TurnErrorKind = tc.assistant, tc.kind
			assertNotAutoContinued(t, s, f, c)
			e, ctx := entryOf(t, s, "s1"), context.Background()
			if e.Work.On != proto.WaitTransient || len(e.Work.Questions) != 0 || s.transientRetryTurn(ctx, c) {
				t.Fatalf("local network failure opened card or mirrored retry: %+v", e)
			}
			if stopped, backup := s.stopTransientRetry(ctx, "box", c, &e, s.triageCfg(ctx)); !stopped || backup {
				t.Fatalf("stopTransientRetry = (%v, %v), want (true, false)", stopped, backup)
			}
		})
	}
}

func TestAccountExhaustionRetryBudgetIsOptInAndBounded(t *testing.T) {
	s, f := transientService(t)
	f.hello.Agents.Triage.AccountExhaustionMaxRetries = 2
	const errText = "API Error: 503 no eligible upstream account"
	f.setSessions("box", apiErrorTurn("s1", errText))
	triage(t, s, "s1")
	for n := 1; n <= 2; n++ {
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
			t.Fatalf("opt-in continuation %d was not scheduled: %+v", n, e)
		}
		s.workTick(context.Background(), *e.WakeAt)
		if got := f.sentToAgents(); len(got) != n {
			t.Fatalf("after opt-in continuation %d: sent %v", n, got)
		}
		failAgain(t, s, f, n, errText)
	}
	s.workTick(context.Background(), time.Now().Add(time.Hour))
	if e := entryOf(t, s, "s1"); e.WakeAt != nil || !e.Work.WakeAt.IsZero() || len(f.sentToAgents()) != 2 {
		t.Fatalf("account exhaustion exceeded budget: entry=%+v sent=%v", e, f.sentToAgents())
	}
}

func TestAccountExhaustionRetryBudgetCanBeDisabledWhilePending(t *testing.T) {
	s, f := transientService(t)
	f.hello.Agents.Triage.AccountExhaustionMaxRetries = 1
	f.setSessions("box", apiErrorTurn("s1", "API Error: 503 no other eligible account"))
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil {
		t.Fatalf("opt-in continuation was not scheduled: %+v", e)
	}
	f.hello.Agents.Triage.AccountExhaustionMaxRetries = 0
	s.workTick(context.Background(), *e.WakeAt)
	if current := entryOf(t, s, "s1"); len(f.sentToAgents()) != 0 || current.WakeAt != nil || !current.Work.WakeAt.IsZero() {
		t.Fatalf("disabled account-exhaustion policy sent %v or kept wake %+v", f.sentToAgents(), current)
	}
}

func TestAccountExhaustionCancelsAlreadyQueuedContinuation(t *testing.T) {
	for _, cause := range []string{
		"API Error: 503 no eligible upstream account",
		"API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)",
		"stream disconnected before completion: custom provider connection failed: DNS 解析失败",
	} {
		t.Run(cause, func(t *testing.T) {
			s, f := transientService(t)
			c := apiErrorTurn("s1", "API Error: 503 Service Unavailable")
			f.setSessions("box", c)
			triage(t, s, "s1")
			e := entryOf(t, s, "s1")
			if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
				t.Fatalf("ordinary transient control was not scheduled: %+v", e)
			}
			c.TurnError, c.LastText = cause, cause
			f.setSessions("box", c)
			s.workTick(context.Background(), *e.WakeAt)
			if current := entryOf(t, s, "s1"); len(f.sentToAgents()) != 0 || current.WakeAt != nil || !current.Work.WakeAt.IsZero() {
				t.Fatalf("queued continuation sent %v or kept wake %+v", f.sentToAgents(), current)
			}
		})
	}
}

func TestAutomaticContinuationHasSourceMarker(t *testing.T) {
	s, f := transientService(t)
	f.setSessions("box", apiErrorTurn("s1", "API Error: 503 Service Unavailable"))
	triage(t, s, "s1")
	s.workTick(context.Background(), *entryOf(t, s, "s1").WakeAt)
	if got, want := f.sentToAgents(), "s1: "+autoContinueTextForTest(continueText); len(got) != 1 || got[0] != want {
		t.Fatalf("automatic continuation lacks structured provenance: sent %v, want %q", got, want)
	}
	f.mu.Lock()
	requireAutoContinueSource(t, f.agentSent[0])
	f.mu.Unlock()
}

func TestOrdinaryTransientErrorsStillAutoContinue(t *testing.T) {
	for _, errText := range []string{
		"API Error: 503 Service Unavailable", "API Error: 502 Bad Gateway: upstream connect error: connection refused",
		"API Error: 529 overloaded", "API Error: Connection lost mid-response",
		"API Error: 429 Too Many Requests", "API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)",
	} {
		t.Run(errText, func(t *testing.T) {
			s, f := transientService(t)
			f.setSessions("box", apiErrorTurn("s1", errText))
			triage(t, s, "s1")
			e := entryOf(t, s, "s1")
			if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
				t.Fatalf("ordinary transient error was not scheduled: %+v", e)
			}
			s.workTick(context.Background(), *e.WakeAt)
			if got := f.sentToAgents(); len(got) != 1 || got[0] != "s1: "+autoContinueTextForTest(continueText) {
				t.Fatalf("ordinary transient error did not continue exactly once: %v", got)
			}
		})
	}
}
