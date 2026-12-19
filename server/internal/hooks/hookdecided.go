package hooks

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookreceipt"
	"github.com/nwverse/persona/server/internal/hooks/hookwire"
)

// Another PermissionRequest hook's answer (#2648). Claude Code runs every PermissionRequest hook at once and goes
// with the first allow; the others are not stopped, they run until their own timeout. Persona's hook would then keep
// a card on the phone (the agent shown as waiting for you) for a call that already ran. A hook that answers tells the
// node over the socket (kind hook.decided, with the PermissionRequest input Claude Code gave it, the same one Persona's
// hook got): a card not shown yet is not shown, one shown is withdrawn.
//
// A card waits PermissionGrace before it is shown, so that the other hook's word, a few milliseconds behind, keeps it
// off the phone altogether; only on a machine where some hook has said hook.decided since the node started.

// PermissionGrace is how long a tool card waits for another hook's answer, once any hook here has given one.
var PermissionGrace = time.Second

// decidedKeep is how long an answer no card was waiting for is kept for the next card that asks after it.
const decidedKeep = 2 * time.Minute

// One hook.decided stands for one call (#4646): it goes to the earliest card waiting for that call, or, when none
// waits, to the first that asks after it, and is used up. A later call with the same input is a new call and asks.
type Authorizer struct {
	mu      sync.Mutex
	seen    bool                         // some hook said hook.decided since the node started
	unused  map[string][]decisionReceipt // answers no card took yet, by PermissionKey, oldest first
	waiting map[string][]*decisionWaiter // cards waiting, by PermissionKey, in the order they asked
}

type decisionReceipt struct {
	call hookwire.ToolUseID
	at   time.Time
}

type decisionWaiter struct {
	ctx      context.Context
	cancel   context.CancelFunc
	answered bool
	call     hookwire.ToolUseID
}

func PermissionScope(in hookwire.Input) string {
	return string(in.SessionID) + "\x00" + string(in.AgentID) + "\x00" + in.ToolName + "\x00"
}

// PermissionKey groups tool calls by scope and canonical input. For AskUserQuestion, only the questions identify
// the original input. Claude can add answers, annotations and other fields when it reports the result.
func PermissionKey(in hookwire.Input) string {
	return PermissionScope(in) + hookreceipt.Input(json.RawMessage(in.ToolInput), in.ToolName == "AskUserQuestion")
}

// Decide records that another hook answered one call in: the earliest card waiting for it is withdrawn, or, with
// none waiting, the answer is kept for the next card that asks.
func (d *Authorizer) Decide(in hookwire.Input, now time.Time) {
	key := PermissionKey(in)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = true
	for _, w := range d.waiting[key] {
		if !w.answered && w.ctx.Err() == nil && (in.ToolUseID == "" || w.call == "" || in.ToolUseID == w.call) {
			w.answered = true
			w.cancel()
			return
		}
	}
	d.forget(now)
	if d.unused == nil {
		d.unused = map[string][]decisionReceipt{}
	}
	d.unused[key] = append(d.unused[key], decisionReceipt{in.ToolUseID, now})
}

// forget drops answers kept longer than decidedKeep. d.mu is held.
func (d *Authorizer) forget(now time.Time) {
	for k, ats := range d.unused {
		i := 0
		for i < len(ats) && now.Sub(ats[i].at) > decidedKeep {
			i++
		}
		if i == len(ats) {
			delete(d.unused, k)
		} else {
			d.unused[k] = ats[i:]
		}
	}
}

// Watch returns a context that ends when another hook answers this call (or ctx ends), a function saying whether it
// did, and the function that stops watching. An answer kept for key is taken now.
func (d *Authorizer) Watch(ctx context.Context, in hookwire.Input) (context.Context, func() bool, func()) {
	ctx, cancel := context.WithCancel(ctx)
	key := PermissionKey(in)
	w := &decisionWaiter{ctx: ctx, cancel: cancel, call: in.ToolUseID}
	d.mu.Lock()
	// Socket and plugin can overlap during handover. Only a tool-use
	// identity proves these are the same call. Identical inputs alone
	// continue to take separate FIFO slots.
	for _, live := range d.waiting[key] {
		if w.call != "" && live.call == w.call && (live.answered || live.ctx.Err() == nil) {
			d.mu.Unlock()
			cancel()
			return ctx, func() bool { return true }, func() {}
		}
	}
	d.forget(time.Now())
	for i, r := range d.unused[key] {
		if r.call != "" && w.call != "" && w.call != r.call {
			continue
		}
		w.answered = true
		d.unused[key] = slices.Delete(d.unused[key], i, i+1)
		if len(d.unused[key]) == 0 {
			delete(d.unused, key)
		}
		break
	}
	d.waiting = addHookWaiter(d.waiting, key, w)
	answered := w.answered
	d.mu.Unlock()
	if answered {
		cancel()
	}
	return ctx, func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			return w.answered
		}, func() {
			d.mu.Lock()
			d.waiting = removeHookWaiter(d.waiting, key, w)
			d.mu.Unlock()
			cancel()
		}
}

// Grace waits PermissionGrace on a machine where hooks say hook.decided, and says whether the call was answered by
// then (ctx and answered are a watch's).
func (d *Authorizer) Grace(ctx context.Context, answered func() bool) bool {
	d.mu.Lock()
	seen := d.seen
	d.mu.Unlock()
	if seen {
		t := time.NewTimer(PermissionGrace)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	return answered()
}
