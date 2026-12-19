package node

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
)

// runnerRetireWait bounds how long a new launch waits for a previous runner for the same conversation to finish
// retiring. The stop paths' own SIGTERM/SIGKILL fallbacks bound the old child; this is the slot gate's outer bound.
// It is a var so tests can shorten the bounded wait.
var runnerRetireWait = 15 * time.Second

// runnerSlotTable tracks the runner that owns each launch slot in this process.
// An app-server's slot follows its session even when the hosted runner name changes.
type runnerSlotTable struct {
	mu    sync.Mutex
	slots map[string]*runnerProcess
	// retireWait overrides runnerRetireWait when positive (tests shorten the bounded wait).
	retireWait time.Duration
}

// runnerSlots is the process-wide table; runner-hosted conversations and hosted runtimes share it exactly as the
// former package-level ownedRunners map did.
var runnerSlots = newRunnerSlotTable()

func newRunnerSlotTable() *runnerSlotTable {
	return &runnerSlotTable{slots: map[string]*runnerProcess{}}
}

// waitBound is the bounded time to wait for a retiring previous owner, clamped to the caller context deadline.
func (t *runnerSlotTable) waitBound(ctx context.Context) time.Duration {
	wait := t.retireWait
	if wait <= 0 {
		wait = runnerRetireWait
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < wait {
			wait = max(remaining, 0)
		}
	}
	return wait
}

// acquireRunnerSlot registers candidate as the owner of id's launch slot.
//
//   - No previous owner (or the same candidate re-acquiring): candidate takes the slot and nil is returned.
//   - The previous runner is cache-only (its CLI child finished but its cache host is still closing) or already
//     marked retiring: the cache close is nudged and the call waits bounded for the previous runner's done signal,
//     then re-checks the slot. The previous owner's cleanup releases the slot (pointer-checked) before done closes.
//   - A genuinely live, non-retiring child collides: fail closed with a structured CodeConversationBusy refusal that
//     says delivered:"none" and retryable:true, so the manager defers and retries instead of marking the send
//     delivery-unknown.
//   - The bounded wait expires: the same structured refusal with reason runner_retire_timeout.
func (t *runnerSlotTable) acquireRunnerSlot(ctx context.Context, id string, candidate *runnerProcess) error {
	deadline := time.Now().Add(t.waitBound(ctx))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		t.mu.Lock()
		prev := t.slots[id]
		if prev == nil || prev == candidate {
			// A competing launch can check these channels as soon as the slot is visible.
			if candidate.done == nil {
				candidate.done = make(chan struct{})
				candidate.childDone = make(chan struct{})
			}
			candidate.slot = id
			t.slots[id] = candidate
			t.mu.Unlock()
			return nil
		}
		retiring := prev.retiring.Load()
		finished := prev.childFinished()
		t.mu.Unlock()

		if !finished && !retiring {
			return runnerSlotBusy(id, "runner_still_running")
		}
		prev.beginRetire()
		if finished {
			// The CLI child has exited; only the runner's cache proxy keeps the event loop alive. Ask the cache
			// host to close so the loop reaps and releases the slot.
			prev.closeCacheControl()
		}
		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-prev.done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			return runnerSlotBusy(id, "runner_retire_timeout")
		}
	}
}

// bindSession moves a starting app-server's slot to its assigned session.
// Startup can race an exit, so it may move an existing claim only.
func (t *runnerSlotTable) bindSession(r *runnerProcess, id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.slots[r.slot] != r || r.retiring.Load() {
		return errors.New("runner exited during startup")
	}
	if prev := t.slots[id]; prev != nil && prev != r {
		return runnerSlotBusy(id, "runner_still_running")
	}
	delete(t.slots, r.slot)
	r.slot = id
	t.slots[id] = r
	return nil
}

// release frees the slot only while it names r.
func (t *runnerSlotTable) release(r *runnerProcess) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.slots[r.slot] == r {
		delete(t.slots, r.slot)
	}
}

// owner returns the process currently holding id's slot (nil when free).
func (t *runnerSlotTable) owner(id string) *runnerProcess {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.slots[id]
}

// runnerSlotBusy is the structured refusal for a slot collision or a retirement wait that did not finish in time.
// The node refusal helper injects delivered:"none"; the message keeps the historical sentinel text so legacy
// manager classifiers and the new scheduledrun.IsBusyRefusal compatibility whitelist both recognize it.
func runnerSlotBusy(id, reason string) error {
	return refusal(assistantwire.CodeConversationBusy, "runner conversation still running", map[string]any{
		"retryable": true,
		"reason":    reason,
	})
}

// closeCacheControl sends the cache "close" control request without waiting; the caller waits on process.done.
func (r *runnerProcess) closeCacheControl() {
	r.mu.Lock()
	client := r.client
	handedOff := r.handedOff.Load()
	r.mu.Unlock()
	if client == nil || handedOff {
		return
	}
	data, _ := json.Marshal(runnerproto.CacheControl{Action: "close"})
	_ = client.Send(runnerproto.Request{Type: runnerproto.RequestCache, Data: data})
}
