//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Transient model errors are continued by default, as a rule, also with the triage off (transient_retry, #3208).

// Unset switches: transient_retry on, everything else off; a PUT that leaves it out keeps it.
func TestTransientRetrySwitch(t *testing.T) {
	if sw := (TriageSwitches{}); !sw.transientOn() || !sw.active() || sw.Enabled {
		t.Fatalf("defaults %+v", sw)
	}
	if sw := (TriageSwitches{TransientRetry: new(false)}); sw.transientOn() || sw.active() {
		t.Fatalf("turned off %+v", sw)
	}
	off := false
	f := newFakeHub()
	f.hello.Agents.Triage.TransientRetry = &off
	if sw := newTestService(t, f).triageSwitches(context.Background()); sw.transientOn() {
		t.Fatalf("manager.json's initial value is not taken: %+v", sw)
	}
	transient := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient}
	limit := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, ResetsAt: turnEnd}
	wait := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, Wait: "CI"}
	for _, c := range []struct {
		sw                     TriageSwitches
		transient, limit, wait bool
	}{
		{TriageSwitches{}, true, false, false},
		{TriageSwitches{TransientRetry: new(false), Enabled: true, AutoContinue: true, Wake: true}, false, true, true},
		{TriageSwitches{Enabled: true}, true, false, false},
		{TriageSwitches{AutoContinue: true, Wake: true}, true, false, false}, // the main switch off
	} {
		if c.sw.wakes(transient) != c.transient || c.sw.wakes(limit) != c.limit || c.sw.wakes(wait) != c.wait {
			t.Errorf("%+v: wakes %v %v %v, want %v %v %v", c.sw, c.sw.wakes(transient), c.sw.wakes(limit), c.sw.wakes(wait),
				c.transient, c.limit, c.wait)
		}
	}

	s, _ := workService(t)
	if w := serve(s, "PUT", "/api/v1/agents/triage", `{"enabled":true,"transient_retry":false}`); w.Code != 200 {
		t.Fatalf("PUT %d %s", w.Code, w.Body)
	}
	if w := serve(s, "PUT", "/api/v1/agents/triage", `{"enabled":true,"wake":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"transient_retry":false`) {
		t.Fatalf("an older app's PUT dropped transient_retry: %d %s", w.Code, w.Body)
	}
}

// With the triage off, a transient error is still continued after its backoff, with no model call; the apps are told
// of the "Continue" on its way, and of nothing else.
func TestTransientContinuedWithTriageOff(t *testing.T) {
	s, f := transientService(t)
	ctx := context.Background()
	f.setSessions("box", apiErrorTurn("s1", "API Error: Connection lost mid-response"), stopped("s2", "A 还是 B？"),
		apiErrorTurn("s3", "API Error: 401 invalid x-api-key"))
	for _, sid := range []string{"s1", "s2", "s3"} {
		triage(t, s, sid)
	}
	for _, sid := range []string{"s2", "s3"} {
		if e, ok := s.workEntry([2]string{"box", sid}); ok {
			t.Fatalf("%s decided with the triage off: %+v", sid, e)
		}
	}
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil || e.Work.On != proto.WaitTransient || e.Work.By != "rule" || e.Work.Max != 4 {
		t.Fatalf("entry %+v", e)
	}
	if d := time.Until(*e.WakeAt); d < 7*time.Second || d > 16*time.Second {
		t.Fatalf("first continue in %v, want about 15 s", d)
	}
	r := s.workReport(ctx)
	if r == nil || r.On || len(r.Sessions) != 1 || r.Sessions[0].SessionID != "s1" || r.Sessions[0].Work.WakeAt.IsZero() {
		t.Fatalf("report %+v", r)
	}
	s.workTick(ctx, time.Now())
	if len(f.sentToAgents()) != 0 {
		t.Fatal("sent before the backoff")
	}
	s.workTick(ctx, time.Now().Add(16*time.Second))
	if got := f.sentToAgents(); len(got) != 1 || got[0] != "s1: "+autoContinueTextForTest(continueText) {
		t.Fatalf("sent %v", got)
	}
	if len(s.workCards()) != 0 {
		t.Fatal("a card with the triage off")
	}
}

func TestTransientContinueAllowsHerdrIdleOnlyForOpenTaskAgents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		openTask bool
	}{
		{name: "open task Agent", openTask: true},
		{name: "ordinary session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := transientService(t)
			if tc.openTask {
				putTodo(s, Todo{ID: "todo-worker", Agents: []TodoAgent{{MachineID: "box", SessionID: "s1"}}})
			}
			c := apiErrorTurn("s1", "API Error: 503 Service Unavailable")
			f.setSessions("box", c)
			triage(t, s, "s1")
			if e := entryOf(t, s, "s1"); e.WakeAt == nil || e.Work.On != proto.WaitTransient {
				t.Fatalf("transient retry was not scheduled: %+v", e)
			}

			c.Status = proto.StatusIdle // herdr observed the same failed turn; its timestamp and error are unchanged.
			f.setSessions("box", c)
			s.workTick(context.Background(), time.Now().Add(16*time.Second))

			got := f.sentToAgents()
			if tc.openTask {
				if len(got) != 1 || got[0] != "s1: "+autoContinueTextForTest(continueText) {
					t.Fatalf("open task Agent lost its transient retry: sent %v", got)
				}
			} else if len(got) != 0 {
				t.Fatalf("ordinary session did not yield after being seen: sent %v", got)
			}
		})
	}
}

func TestHerdrIdleStillCancelsAnOpenTaskWake(t *testing.T) {
	s, f := workService(t)
	putTodo(s, Todo{ID: "todo-worker", Agents: []TodoAgent{{MachineID: "box", SessionID: "s1"}}})
	f.triage = `{"phase":"blocked","on":"external","line":"等 CI","wait":{"what":"CI","then":"跑测试","check_minutes":5}}`
	c := stopped("s1", "等 CI 结束后跑测试")
	f.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: c.LastText})
	f.setSessions("box", c)
	triage(t, s, "s1")
	if e := entryOf(t, s, "s1"); e.WakeAt == nil || e.Work.On != proto.WaitExternal {
		t.Fatalf("external wake was not scheduled: %+v", e)
	}

	c.Status = proto.StatusIdle
	f.setSessions("box", c)
	s.workTick(context.Background(), time.Now().Add(6*time.Minute))
	if got := f.sentToAgents(); len(got) != 0 {
		t.Fatalf("an open task's non-transient wake bypassed the herdr guard: sent %v", got)
	}
}

// Each "Continue" that errs again waits twice as long; after the cap the session is left as it was (its error and
// the apps' Retry), with no card. A turn that ends normally starts the count again.
func TestTransientCapAndReset(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := context.Background()
	const errText = "Request timed out"
	f.setSessions("box", apiErrorTurn("s1", errText))
	triage(t, s, "s1")
	for i := 1; i <= 4; i++ {
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil || e.Work.On != proto.WaitTransient || e.Work.Attempts != i-1 || e.Work.Max != 4 {
			t.Fatalf("attempt %d stopped: %+v", i, e)
		}
		d := e.WakeAt.Sub(e.Work.At)
		if d <= 0 || d > 30*time.Minute {
			t.Fatalf("backoff out of bounds: %v", d)
		}
		s.workTick(ctx, *e.WakeAt)
		failAgain(t, s, f, i, errText)
	}
	if e := entryOf(t, s, "s1"); e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != 4 || e.Work.Max != 4 {
		t.Fatalf("exhausted retry still pending or missing its count: %+v", e)
	}
	if w, ok := reportOf(t, s, "s1"); !ok || w.Phase != proto.WorkBlocked || !w.WakeAt.IsZero() || !strings.Contains(w.Line, errText) {
		t.Fatalf("exhausted retry not reported as stopped: %+v", w)
	}
	s.workTick(ctx, time.Now().Add(time.Hour))
	if len(f.sentToAgents()) != 4 || len(s.workCards()) != 0 {
		t.Fatalf("sent %v, cards %+v", f.sentToAgents(), s.workCards())
	}

	// The user tapped Retry and the turn ended normally: the next transient error counts from the start again.
	s.workStarted(ctx, "box", "s1", time.Now())
	done := stopped("s1", "测试都过了")
	done.UpdatedAt = turnEnd.Add(time.Hour)
	f.setSessions("box", done)
	triage(t, s, "s1")
	if e := entryOf(t, s, "s1"); e.Retries != 0 {
		t.Fatalf("count after a normal turn: %d", e.Retries)
	}
	failAgain(t, s, f, 61, errText)
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil || e.Retries != 0 || e.Work.Attempts != 0 {
		t.Fatalf("after a normal turn: %+v", e)
	}
	if d := e.WakeAt.Sub(e.Work.At); d > 20*time.Second {
		t.Fatalf("first continue again in %v", d)
	}
}

func TestTransientWakeRechecksTheRetryBudget(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := context.Background()
	const errText = "Request timed out"
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 2 })
	f.setSessions("box", apiErrorTurn("s1", errText))
	triage(t, s, "s1")
	first := entryOf(t, s, "s1")
	if first.WakeAt == nil {
		t.Fatal("first retry not scheduled")
	}
	s.workTick(ctx, *first.WakeAt)
	failAgain(t, s, f, 1, errText)
	pending := entryOf(t, s, "s1")
	if pending.WakeAt == nil {
		t.Fatal("second retry not scheduled")
	}
	pending.Work.Wait = "" // A restored wake can lack its original error text.
	s.putWork(ctx, pending)
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 1 })
	s.workTick(ctx, *pending.WakeAt)
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("retry sent after budget was lowered: %v", got)
	}
	e := entryOf(t, s, "s1")
	if e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != 1 || e.Work.Max != 1 || !strings.Contains(e.Work.Line, errText) {
		t.Fatalf("due wake did not report exhausted retries: %+v", e)
	}
}

func TestCancelledTransientWakeLeavesNoRetryReport(t *testing.T) {
	s, f := modelRetryService(t)
	c := apiErrorTurn("s1", "Request timed out")
	f.setSessions("box", c)
	triage(t, s, "s1")
	pending := entryOf(t, s, "s1")
	if pending.WakeAt == nil {
		t.Fatal("retry not scheduled")
	}

	c.Status = proto.StatusIdle
	f.setSessions("box", c)
	s.workTick(context.Background(), *pending.WakeAt)
	if w, ok := reportOf(t, s, "s1"); ok || len(f.sentToAgents()) != 0 {
		t.Fatalf("cancelled wake still reported or sent: %+v, %v", w, f.sentToAgents())
	}
}

func TestTransientRetryStopsWithUnusableLauncher(t *testing.T) {
	for _, when := range []string{"at triage", "before the wake"} {
		t.Run(when, func(t *testing.T) {
			s, f := modelRetryService(t)
			ctx := context.Background()
			const errText = "Request timed out"
			c := apiErrorTurn("s1", errText)
			c.Launcher = "primary"
			f.setSessions("box", c)
			markUnusable := func() { setGatewayHealth(s, "box", c.Launcher) }
			if when == "at triage" {
				markUnusable()
			}
			triage(t, s, "s1")
			if when == "before the wake" {
				pending := entryOf(t, s, "s1")
				if pending.WakeAt == nil {
					t.Fatal("retry not scheduled with unknown launcher health")
				}
				markUnusable()
				s.workTick(ctx, *pending.WakeAt)
			}
			e := entryOf(t, s, "s1")
			if e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Max != 4 || e.Work.Attempts != 0 || !strings.Contains(e.Work.Line, errText) {
				t.Fatalf("unusable launcher did not stop the retry: %+v", e)
			}
			if w, ok := reportOf(t, s, "s1"); !ok || !w.WakeAt.IsZero() || !strings.Contains(w.Line, errText) {
				t.Fatalf("unusable launcher was not reported as stopped: %+v", w)
			}
			s.workTick(ctx, time.Now().Add(time.Hour))
			if sent := f.sentToAgents(); len(sent) != 0 {
				t.Fatalf("unusable launcher received a continuation: %v", sent)
			}
		})
	}
}

func TestAssistantTransientBudgetResetsAfterSuccess(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := context.Background()
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 1 })
	failed := apiErrorTurn("s1", "Request timed out")
	failed.Assistant = true
	f.setSessions("box", failed)
	triage(t, s, "s1")
	pending := entryOf(t, s, "s1")
	if pending.WakeAt == nil {
		t.Fatal("first retry not scheduled")
	}
	s.workTick(ctx, *pending.WakeAt)
	if len(f.sentToAgents()) != 1 {
		t.Fatal("first retry was not sent")
	}

	recovered := stopped("s1", "Finished")
	recovered.Assistant, recovered.UpdatedAt = true, turnEnd.Add(time.Minute)
	f.setSessions("box", recovered)
	triage(t, s, "s1")

	failed.UpdatedAt = turnEnd.Add(2 * time.Minute)
	f.setSessions("box", failed)
	triage(t, s, "s1")
	if e := entryOf(t, s, "s1"); e.WakeAt == nil || e.Work.Attempts != 0 || e.Work.Max != 1 {
		t.Fatalf("successful Assistant turn did not reset its retry budget: %+v", e)
	}
}

// The user going on first wins: the pending "Continue" is dropped.
func TestTransientContinueYieldsToTheUser(t *testing.T) {
	s, f := transientService(t)
	ctx := context.Background()
	f.setSessions("box", apiErrorTurn("s1", "API Error: 503 Service Unavailable"))
	triage(t, s, "s1")
	if entryOf(t, s, "s1").WakeAt == nil {
		t.Fatal("not scheduled")
	}
	s.workStarted(ctx, "box", "s1", time.Now()) // the user's message, or Retry in the app
	if e := entryOf(t, s, "s1"); e.WakeAt != nil {
		t.Fatalf("still scheduled: %+v", e)
	}
	s.workTick(ctx, time.Now().Add(time.Hour))
	if got := f.sentToAgents(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
}

// A rate limit waits four times as long.
func TestRateLimitWaitsLonger(t *testing.T) {
	s, f := transientService(t)
	f.setSessions("box", apiErrorTurn("s1", "API Error: 429 Too Many Requests"))
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt == nil {
		t.Fatalf("not scheduled: %+v", e)
	}
	if d := e.WakeAt.Sub(e.Work.At); d < 30*time.Second || d > 61*time.Second {
		t.Fatalf("first continue after a rate limit in %v, want equal jitter between 30 and 60 s", d)
	}
}

func TestRateLimitRetryStopsAndNotifiesSupervisor(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	ctx := t.Context()
	putSupervisionMode(t, s, "outcomes")
	const currentLauncher = "coding-current"
	const errText = "API Error: Request rejected (429)"
	stop := func(turn int) {
		c := apiErrorTurn("s1", errText)
		c.MachineID, c.Launcher = "box", currentLauncher
		c.UpdatedAt = turnEnd.Add(time.Duration(turn) * time.Minute)
		f.setSessions("box", c)
	}

	stop(0)
	if got := s.settleTurn(ctx, "box", "s1", ""); got != settleLater {
		t.Fatalf("task settled before the rate limit was triaged: %v", got)
	}
	const retries = 2
	for attempt := range retries {
		triage(t, s, "s1")
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil || e.Work.On != proto.WaitTransient || e.Work.Attempts != attempt || e.Work.Max != retries ||
			e.Work.Line != workT(s.lang(ctx), "rate_limit_retrying") {
			t.Fatalf("rate-limit attempt %d: %+v", attempt, e)
		}
		ceiling := time.Minute << attempt
		if delay := e.WakeAt.Sub(e.Work.At); delay < ceiling/2 || delay > ceiling+time.Second {
			t.Fatalf("attempt %d backoff %v outside [%v, %v]", attempt, delay, ceiling/2, ceiling)
		}
		s.workTick(ctx, e.WakeAt.Add(-time.Nanosecond))
		if got := len(f.sentToAgents()); got != attempt {
			t.Fatalf("sent %d times before the wake, want %d", got, attempt)
		}
		s.taskTurnSettled(ctx, "box", "s1")
		if strings.Contains(feedKinds(s, todo.Origin), "receipt") {
			t.Fatal("interrupted receipt while an automatic retry was pending")
		}
		s.workTick(ctx, *e.WakeAt)
		s.workStarted(ctx, "box", "s1", time.Now())
		stop(attempt + 1)
	}

	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	if e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != retries ||
		e.Work.Line != workT(s.lang(ctx), "rate_limit_switch_launcher") || e.Work.Wait != errText {
		t.Fatalf("rate limit was not reported as stopped: %+v", e)
	}
	s.workTick(ctx, time.Now().Add(time.Hour))
	wantContinue := "s1: " + autoContinueTextForTest(continueText)
	if got := f.sentToAgents(); len(got) != retries || got[0] != wantContinue || got[1] != wantContinue {
		t.Fatalf("same-launcher continuations: %q", got)
	}

	guidance := workT(s.lang(ctx), "rate_limit_recovery")
	waitFor(t, "rate-limit recovery notice to the supervisor", func() bool {
		for _, notice := range f.noticesTo(todo.Supervision.Supervisor) {
			if strings.Contains(notice, "signal="+sigInterrupted) && strings.Contains(notice, guidance) {
				return true
			}
		}
		return false
	})
	feed, _, err := s.feed(ctx, todo.Origin, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	receipts := 0
	for _, item := range feed {
		if item.Kind == feedReceipt {
			receipts++
			body := string(item.Body)
			if !strings.Contains(body, guidance) || !strings.Contains(body, errText) ||
				!strings.Contains(body, `"cause":"rate_limited"`) {
				t.Fatalf("interrupted receipt missing rate-limit recovery: %s", body)
			}
		}
	}
	if receipts != 1 {
		t.Fatalf("got %d interruption receipts, want one", receipts)
	}
	c, ok := s.session(ctx, "box", "s1")
	if !ok || c.Launcher != currentLauncher {
		t.Fatalf("an unauthorized launcher change occurred: %+v", c)
	}
}

func TestRateLimitRetryBudgetRespectsCurrentOverride(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := t.Context()
	// The node's typed code is sufficient even if its error has no prose.
	c := apiErrorTurn("s1", "")
	c.TurnErrorCode = proto.TurnErrorRateLimited
	f.setSessions("box", c)
	triage(t, s, "s1")
	first := entryOf(t, s, "s1")
	if first.WakeAt == nil {
		t.Fatal("typed rate limit did not schedule a retry")
	}
	s.workTick(ctx, *first.WakeAt)
	c.UpdatedAt = c.UpdatedAt.Add(time.Minute)
	f.setSessions("box", c)
	triage(t, s, "s1")
	pending := entryOf(t, s, "s1")
	if pending.WakeAt == nil || pending.Work.Attempts != 1 {
		t.Fatalf("second retry was not scheduled: %+v", pending)
	}
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 1 })
	s.workTick(ctx, *pending.WakeAt)
	if current := entryOf(t, s, "s1"); current.WakeAt != nil || !current.Work.WakeAt.IsZero() ||
		current.Work.Attempts != 1 || current.Work.Max != 1 || current.Work.Line != workT(s.lang(ctx), "rate_limit_switch_launcher") {
		t.Fatalf("due retry did not recheck the smaller budget: %+v", current)
	}
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("changed budget allowed another continuation: %q", got)
	}
}

func TestRateLimitRetryStreakBreaksOnOtherErrorsAndLaunchers(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := t.Context()
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 8 })
	for _, tc := range []struct {
		errorText, launcher string
		attempts            int
	}{
		{"API Error: Request rejected (429)", "first", 0},
		{"API Error: timed out", "first", 1},
		{"API Error: Request rejected (429)", "first", 0},
		{"API Error: Request rejected (429)", "first", 1},
		{"API Error: Request rejected (429)", "second", 0},
	} {
		c := apiErrorTurn("s1", tc.errorText)
		c.Launcher = tc.launcher
		turn := len(f.sentToAgents())
		c.UpdatedAt = turnEnd.Add(time.Duration(turn) * time.Minute)
		f.setSessions("box", c)
		triage(t, s, "s1")
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil || e.Work.Attempts != tc.attempts || e.Retries != turn {
			t.Fatalf("turn %d: %+v, want %d consecutive attempts", turn, e, tc.attempts)
		}
		s.workTick(ctx, *e.WakeAt)
	}
}

func TestRateLimitRetryLeavesQuotaAndAccountBudgetsAlone(t *testing.T) {
	t.Run("quota reset", func(t *testing.T) {
		s, f := workService(t)
		reset := time.Now().Add(time.Hour).UTC()
		c := limitTurn("s1", reset, false)
		c.TurnErrorCode = proto.TurnErrorRateLimited
		f.setSessions("box", c)
		triage(t, s, "s1")
		e := entryOf(t, s, "s1")
		if e.Work.On != proto.WaitExternal || e.Work.ResetsAt.IsZero() || !e.Work.ResetsAt.Equal(reset) ||
			e.WakeAt == nil || !e.WakeAt.After(reset) || e.Work.Max != maxLimitContinues || e.RateLimitRetries != 0 {
			t.Fatalf("known reset took the rate-limit retry path: %+v", e)
		}
	})

	t.Run("account pool exhaustion with 429 text", func(t *testing.T) {
		s, f := modelRetryService(t)
		ctx := t.Context()
		f.setHello(func(h *Hello) { h.Agents.Triage.AccountExhaustionMaxRetries = 3 })
		const errText = "API Error: Request rejected (429): no eligible upstream account"
		f.setSessions("box", apiErrorTurn("s1", errText))
		triage(t, s, "s1")
		for attempt := range 3 {
			e := entryOf(t, s, "s1")
			if e.WakeAt == nil || e.Retries != attempt || e.RateLimitRetries != 0 {
				t.Fatalf("account budget retry %d: %+v", attempt, e)
			}
			s.workTick(ctx, *e.WakeAt)
			failAgain(t, s, f, attempt+1, errText)
		}
		e := entryOf(t, s, "s1")
		if e.WakeAt != nil || e.Retries != 3 || e.RateLimitRetries != 0 ||
			e.Work.Line == workT(s.lang(ctx), "rate_limit_switch_launcher") {
			t.Fatalf("account pool stop changed: %+v", e)
		}
	})
}

func TestRateLimitRetryCodeOnlyBackfill(t *testing.T) {
	s, f := transientService(t)
	ctx := t.Context()
	c := apiErrorTurn("s1", "")
	c.TurnErrorCode = proto.TurnErrorRateLimited
	c.UpdatedAt = time.Now().Add(-time.Minute)
	f.setSessions("box", c)

	s.workTick(ctx, time.Now())
	waitFor(t, "a retry for the missed code-only rate limit", func() bool {
		e, ok := s.workEntry([2]string{"box", "s1"})
		return ok && e.WakeAt != nil
	})
}

func TestRateLimitRetryNotifiesWhileAnotherWorkerRuns(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	ctx := t.Context()
	putSupervisionMode(t, s, "outcomes")
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = 1 })
	todo.Agents = append(todo.Agents, TodoAgent{MachineID: "box", SessionID: "s2"})
	putTodo(s, todo)

	c := apiErrorTurn("s1", "API Error: Request rejected (429)")
	c.MachineID, c.Launcher = "box", "coding-current"
	running := proto.Session{MachineID: "box", SessionID: "s2", Status: proto.StatusWorking, State: proto.StateWorking}
	f.setSessions("box", c, running)
	triage(t, s, "s1")
	first := entryOf(t, s, "s1")
	if first.WakeAt == nil {
		t.Fatal("first retry was not scheduled")
	}
	s.workTick(ctx, *first.WakeAt)
	c.UpdatedAt = c.UpdatedAt.Add(time.Minute)
	f.setSessions("box", c, running)
	triage(t, s, "s1")

	guidance := workT(s.lang(ctx), "rate_limit_recovery")
	waitFor(t, "rate-limit handoff while another Agent runs", func() bool {
		for _, notice := range f.noticesTo(todo.Supervision.Supervisor) {
			if strings.Contains(notice, guidance) {
				return true
			}
		}
		return false
	})
	if strings.Contains(feedKinds(s, todo.Origin), "receipt") {
		t.Fatal("the running Agent's task got a terminal receipt")
	}
}
