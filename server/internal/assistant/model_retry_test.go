//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestTemporaryModelContinuation(t *testing.T) {
	for _, main := range []bool{false, true} {
		name := "agent"
		if main {
			name = "assistant"
		}
		t.Run(name, func(t *testing.T) {
			s, f := modelRetryService(t)
			for i := 0; i <= 4; i++ {
				c := apiErrorTurn("s1", "API Error: 503 Service Unavailable")
				c.Assistant = main
				c.UpdatedAt = turnEnd.Add(time.Duration(i) * time.Minute)
				f.setSessions("box", c)
				triage(t, s, "s1")
				e := entryOf(t, s, "s1")
				if i == 4 {
					if e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != 4 || e.Work.Max != 4 {
						t.Fatalf("retry budget did not stop the session: %+v", e)
					}
					break
				}
				if e.Work.On != proto.WaitTransient || e.WakeAt == nil || e.Work.Max != 4 {
					t.Fatalf("attempt %d was not scheduled within the budget: %+v", i, e)
				}
				s.workTick(context.Background(), *e.WakeAt)
				s.workTick(context.Background(), *e.WakeAt)
				if len(f.sentToAgents()) != i+1 {
					t.Fatalf("duplicate or missing continuation: %v", f.sentToAgents())
				}
				s.workStarted(context.Background(), "box", "s1", time.Now())
			}
		})
	}
}

func TestModelRetryPendingDeliveryAfterRestart(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	st := &workMemStore{}
	s := newServiceOn(t, f, st)
	s.work.switches = &TriageSwitches{}
	c := apiErrorTurn("s1", "503 Service Unavailable")
	f.setSessions("box", c)
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	s.workTick(ctx, *e.WakeAt)
	if len(f.sentToAgents()) != 1 {
		t.Fatal("first continuation was not delivered")
	}
	// Model the manager crashing after the hub accepted delivery, before the
	// manager cleared its due row. The old persisted row uses the same send id.
	st.wmu.Lock()
	st.rows[[2]string{"box", "s1"}] = e
	st.wmu.Unlock()
	restarted := newServiceOn(t, f, st)
	restarted.work.switches = &TriageSwitches{}
	restarted.workTick(ctx, *e.WakeAt)
	if len(f.sentToAgents()) != 1 || entryOf(t, restarted, "s1").WakeAt != nil {
		t.Fatal("restart repeated an acknowledged continuation")
	}
}

func TestModelRetryRestartAndConcurrentWake(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	st := &workMemStore{}
	s := newServiceOn(t, f, st)
	s.work.switches = &TriageSwitches{}
	c := apiErrorTurn("s1", "503 Service Unavailable")
	c.UpdatedAt = time.Now().Add(-72 * time.Hour)
	f.setSessions("box", c)
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	restarted := newServiceOn(t, f, st)
	restarted.work.switches = &TriageSwitches{}
	if !restarted.loadWork(ctx) || entryOf(t, restarted, "s1").WakeAt == nil {
		t.Fatal("pending retry lost after restart")
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			restarted.workWake(ctx, restarted.newWorkView(ctx), [2]string{"box", "s1"}, *e.WakeAt)
		}()
	}
	wg.Wait()
	if len(f.sentToAgents()) != 1 {
		t.Fatalf("duplicate wake: %v", f.sentToAgents())
	}
	restarted.UserStopped(ctx, SessionRef{MachineID: "box", SessionID: "s1"})
	again := newServiceOn(t, f, st)
	again.work.switches = &TriageSwitches{}
	again.workTick(ctx, e.WakeAt.Add(time.Hour))
	triage(t, again, "s1")
	if len(f.sentToAgents()) != 1 {
		t.Fatal("restart resurrected a cancelled retry")
	}
}

func TestUserStoppedCancelsModelRetry(t *testing.T) {
	s, f := transientService(t)
	f.setSessions("box", apiErrorTurn("s1", "API Error: 503 Service Unavailable"))
	triage(t, s, "s1")
	e := entryOf(t, s, "s1")
	s.UserStopped(context.Background(), SessionRef{MachineID: "box", SessionID: "s1"})
	s.workTick(context.Background(), *e.WakeAt)
	triage(t, s, "s1")
	if len(f.sentToAgents()) != 0 || entryOf(t, s, "s1").WakeAt != nil {
		t.Fatal("Stop was bypassed by a retry or a repeated turn-end")
	}
}

func TestTemporaryFailuresRespectConfiguredBudget(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := context.Background()
	const errText = "API Error: 529 {\"type\":\"overloaded_error\"}"
	const budget = 6
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = budget })

	f.setSessions("box", apiErrorTurn("s1", errText))
	triage(t, s, "s1")

	for continuation := 1; continuation <= budget; continuation++ {
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil {
			t.Fatalf("continuation %d was not scheduled after %d failed continuations: entry %+v; sent %v",
				continuation, continuation-1, e, f.sentToAgents())
		}

		s.workTick(ctx, e.WakeAt.Add(time.Nanosecond))
		got := f.sentToAgents()
		if len(got) != continuation {
			t.Fatalf("after continuation %d: sent %d continuations %v, want %d", continuation, len(got), got, continuation)
		}
		want := "s1: " + autoContinueTextForTest(continueText)
		if got[continuation-1] != want {
			t.Fatalf("continuation %d sent %q, want %q", continuation, got[continuation-1], want)
		}

		failAgain(t, s, f, continuation, errText)
	}

	if e := entryOf(t, s, "s1"); e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != budget || e.Work.Max != budget {
		t.Fatalf("the configured retry budget did not stop the session: %+v", e)
	}
}
