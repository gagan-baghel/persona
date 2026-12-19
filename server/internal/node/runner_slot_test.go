package node

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// newSlotTestProcess builds a runnerProcess whose lifecycle channels are controlled by the test. live=true keeps
// the CLI child unfinished (childDone open); the returned process's done channel is always open until the test closes
// it, modeling the runner event loop's final cleanup.
func newSlotTestProcess(live bool) *runnerProcess {
	r := &runnerProcess{
		done:      make(chan struct{}),
		childDone: make(chan struct{}),
	}
	if !live {
		close(r.childDone) // cache-only: the CLI child exited, the cache host may still be closing
	}
	return r
}

// finishSlotRunner models the runner event loop's deferred cleanup: the slot is released (pointer-checked) before
// done closes, exactly as runnerProcess.attach's defer does.
func finishSlotRunner(t *testing.T, table *runnerSlotTable, r *runnerProcess, after time.Duration) {
	t.Helper()
	go func() {
		timer := time.NewTimer(after)
		defer timer.Stop()
		<-timer.C
		table.release(r)
		close(r.done)
	}()
}

func slotBusyData(t *testing.T, err error) (code string, data map[string]any) {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("error %v is not *rpc.Error", err)
	}
	raw := map[string]any{}
	if len(re.Data) > 0 {
		if err := json.Unmarshal(re.Data, &raw); err != nil {
			t.Fatal(err)
		}
	}
	return re.Code, raw
}

// An asynchronous stop (sweepAssistants / stopSettled / assistantInterrupt all end in p.stop ->
// runner.signal -> beginRetire) leaves the old slot retiring; a concurrent replacement acquisition waits for the old
// runner's done and then takes the slot with no "runner conversation still running" failure.
func TestAcquireRunnerSlotWaitsForRetiringRunner(t *testing.T) {
	t.Parallel()
	table := newRunnerSlotTable()
	const id = "conv-retiring"
	old := newSlotTestProcess(true)
	if err := table.acquireRunnerSlot(context.Background(), id, old); err != nil {
		t.Fatalf("register old runner: %v", err)
	}
	// The stop path marks the runner retiring and tears it down asynchronously.
	old.beginRetire()
	finishSlotRunner(t, table, old, 80*time.Millisecond)

	candidate := newSlotTestProcess(true)
	start := time.Now()
	if err := table.acquireRunnerSlot(context.Background(), id, candidate); err != nil {
		t.Fatalf("replacement acquire while old retires: %v", err)
	}
	if waited := time.Since(start); waited < 60*time.Millisecond {
		t.Fatalf("acquire returned after %v without waiting for the retiring runner", waited)
	}
	if got := table.owner(id); got != candidate {
		t.Fatal("the candidate did not take the released slot")
	}
	if table.owner(id) == old {
		t.Fatal("the retiring old runner still owns the slot")
	}
}

// Cache sweeping: sweepCacheWarm discards a cache entry and closes its proxy while a replacement prepare is in flight. The old
// runner is cache-only (child finished) and its cache Close nudges the event loop to exit; acquisition waits it out
// and succeeds without a race failure.
func TestAcquireRunnerSlotWaitsForSweepCacheWarmClose(t *testing.T) {
	t.Parallel()
	table := newRunnerSlotTable()
	const id = "conv-cache-sweep"
	old := newSlotTestProcess(false) // childFinished == true: cache-only
	if err := table.acquireRunnerSlot(context.Background(), id, old); err != nil {
		t.Fatalf("register cache runner: %v", err)
	}
	// sweepCacheWarm's deferred Close marks retiring and closes the cache control; the runner then reaps.
	old.beginRetire()
	finishSlotRunner(t, table, old, 80*time.Millisecond)

	candidate := newSlotTestProcess(true)
	done := make(chan error, 1)
	go func() { done <- table.acquireRunnerSlot(context.Background(), id, candidate) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("acquire during cache sweep close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("acquire did not return after the cache runner finished")
	}
	if got := table.owner(id); got != candidate {
		t.Fatal("candidate did not take the slot after the cache close")
	}
}

// A genuinely live, non-retiring previous runner is a real concurrent launch collision: acquisition fails
// closed with the structured CodeConversationBusy contract (delivered:none, retryable:true, reason
// runner_still_running) and does not register the candidate. A retirement wait that exceeds the bounded wait returns
// the same contract with reason runner_retire_timeout.
func TestAcquireRunnerSlotLiveCollisionReturnsCodedBusy(t *testing.T) {
	t.Parallel()
	t.Run("live collision", func(t *testing.T) {
		t.Parallel()
		table := newRunnerSlotTable()
		const id = "conv-live-collision"
		old := newSlotTestProcess(true)
		if err := table.acquireRunnerSlot(context.Background(), id, old); err != nil {
			t.Fatalf("register old runner: %v", err)
		}
		candidate := newSlotTestProcess(true)
		err := table.acquireRunnerSlot(context.Background(), id, candidate)
		if err == nil {
			t.Fatal("live collision acquire succeeded, want coded busy refusal")
		}
		code, data := slotBusyData(t, err)
		if code != assistantwire.CodeConversationBusy {
			t.Fatalf("code = %q, want %q", code, assistantwire.CodeConversationBusy)
		}
		if data["delivered"] != "none" {
			t.Fatalf("delivered = %v, want none", data["delivered"])
		}
		if data["retryable"] != true {
			t.Fatalf("retryable = %v, want true", data["retryable"])
		}
		if data["reason"] != "runner_still_running" {
			t.Fatalf("reason = %v, want runner_still_running", data["reason"])
		}
		if table.owner(id) != old {
			t.Fatal("a refused candidate must not take the slot")
		}
	})

	t.Run("retire timeout coded busy", func(t *testing.T) {
		t.Parallel()
		table := newRunnerSlotTable()
		table.retireWait = 30 * time.Millisecond
		const id = "conv-retire-timeout"
		old := newSlotTestProcess(true)
		if err := table.acquireRunnerSlot(context.Background(), id, old); err != nil {
			t.Fatalf("register old runner: %v", err)
		}
		old.beginRetire() // retiring, but its done never closes in this test
		candidate := newSlotTestProcess(true)
		err := table.acquireRunnerSlot(context.Background(), id, candidate)
		if err == nil {
			t.Fatal("retirement timeout acquire succeeded, want coded busy")
		}
		code, data := slotBusyData(t, err)
		if code != assistantwire.CodeConversationBusy {
			t.Fatalf("code = %q, want %q", code, assistantwire.CodeConversationBusy)
		}
		if data["delivered"] != "none" || data["retryable"] != true {
			t.Fatalf("busy contract data = %+v", data)
		}
		if data["reason"] != "runner_retire_timeout" {
			t.Fatalf("reason = %v, want runner_retire_timeout", data["reason"])
		}
	})
}

// TestRunnerSlotReleaseIsPointerChecked ensures an old runner's late cleanup cannot delete a newer owner's slot.
func TestRunnerSlotReleaseIsPointerChecked(t *testing.T) {
	t.Parallel()
	table := newRunnerSlotTable()
	const id = "conv-pointer"
	old := newSlotTestProcess(true)
	next := newSlotTestProcess(true)
	if err := table.acquireRunnerSlot(context.Background(), id, old); err != nil {
		t.Fatal(err)
	}
	// Old cleanup runs after a replacement already took over (should not happen via the wait state machine, but the
	// pointer check makes release safe regardless).
	table.release(next) // next is not the owner yet: no-op
	if table.owner(id) != old {
		t.Fatal("release of a non-owner changed the slot")
	}
	table.release(old)
	if table.owner(id) != nil {
		t.Fatal("old owner release did not free the slot")
	}
	if err := table.acquireRunnerSlot(context.Background(), id, next); err != nil {
		t.Fatal(err)
	}
	table.release(old) // stale late cleanup: must not free next's slot
	if table.owner(id) != next {
		t.Fatal("stale cleanup freed the newer owner's slot")
	}
}
