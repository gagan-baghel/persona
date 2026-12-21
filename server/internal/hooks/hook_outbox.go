package hooks

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A resident node's hook events go out in order without holding their hooks (#10663, #10829's review). While the
// transport under its connection is lost nothing is written until the manager resumes it, and an agent waits on every
// hook: none may wait that window out. An event the connection never wrote, because it ended without being resumed,
// goes to the spool as standby would have kept it, and the next connection's Node replays it (spool_replay.go).

// EventWait bounds how long a hook waits for its event to be written: a working connection writes it at once, so
// what the hook does next (a card it asks the phone for) reaches the manager after it, as when the hook wrote it itself.
var EventWait = time.Second

// Observer is a Node's queue of hook events and its one sender, running while there is something to send.
type Observer struct {
	mu      sync.Mutex
	queue   []*hookOut
	sending chan struct{} // closed when the sender returns; nil while none runs
}

// hookOut is one hook event: what the node tells the manager, and what the spool keeps if the connection never sends it.
type hookOut struct {
	req    nodeclient.Request // as the hook sent it (hookCall.sent), what standby keeps
	in     hookwire.Input
	at     time.Time
	params event
	sent   chan struct{} // closed once it was written, kept or dropped
}

// add queues e behind the events before it, starting the sender if none runs.
func (o *Observer) add(peer *rpc.Peer, sp *Spool, e *hookOut) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queue = append(o.queue, e)
	if o.sending == nil {
		o.sending = make(chan struct{})
		go o.send(sp, peer, o.sending)
	}
}

// send writes the queued events one after the other, waiting through a lost transport for the manager to resume it.
func (o *Observer) send(sp *Spool, peer *rpc.Peer, done chan struct{}) {
	defer close(done)
	for {
		o.mu.Lock()
		if len(o.queue) == 0 {
			o.sending = nil
			o.mu.Unlock()
			return
		}
		e := o.queue[0]
		o.queue = o.queue[1:]
		o.mu.Unlock()
		if err := peer.Notify("hook.event", e.params); errors.Is(err, rpc.ErrNotSent) {
			sp.keepHookEvent(e) // the connection ended with it unwritten (the window ran out, or it was replaced)
		}
		close(e.sent)
	}
}

// wait waits, at most d, for the sender to be done: once the connection ended, so that what it could not send is in
// the spool before the next connection's Node replays it.
func (o *Observer) Wait(d time.Duration) {
	o.mu.Lock()
	done := o.sending
	o.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(d):
	}
}

// keepHookEvent puts an event the connection did not send in the spool, as standby keeps one (spool_standby.go).
func (sp *Spool) keepHookEvent(e *hookOut) {
	if sp == nil || !Spooled(e.in, e.req) {
		return
	}
	if dropped, err := sp.Add(spoolEntry{ID: uuid.NewString(), At: e.at.UTC(), Kind: "hook", Request: e.req}); err != nil {
		sp.log("spool: keep a hook event: %v", err)
	} else if dropped > 0 {
		sp.log("spool: full, dropped the %d oldest", dropped)
	}
}

// hookCall is one hook's request on its way through handleHook: as it came on node.sock, before serveSock resolved its
// session and pane (what the spool keeps of its event; the replay resolves it again), and its event once queued, which a
// card the same hook asks for waits behind (AfterEvent).
type hookCall struct {
	sent  nodeclient.Request
	event atomic.Pointer[hookOut]
}

type hookCallKey struct{}

// WithCall carries sent, a hook's request as it came, through its handling.
func WithCall(ctx context.Context, sent nodeclient.Request) context.Context {
	if hookCallOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, hookCallKey{}, &hookCall{sent: sent})
}

func hookCallOf(ctx context.Context) *hookCall {
	hc, _ := ctx.Value(hookCallKey{}).(*hookCall)
	return hc
}

// AfterEvent waits until the event of the hook ctx belongs to was written, kept or dropped: a card the hook asks
// for then reaches the manager after it, whichever lane each goes on and however long the connection waited to be
// resumed, as when the hook wrote its event itself (#10829's review). A call that is not a hook's, or a hook that
// queued no event, does not wait.
func AfterEvent(ctx context.Context) {
	hc := hookCallOf(ctx)
	if hc == nil {
		return
	}
	if e := hc.event.Load(); e != nil {
		select {
		case <-e.sent:
		case <-ctx.Done():
		}
	}
}

// notifyHookEvent tells the hub what a hook saw. A report-only request marks an event from a global hook
// (globalhooks.go), so that the hub does not take the session for one with Persona's hooks, which would hold its screen
// cards back for a hook card that never comes (hub/machine.go, hasHooks). stopSig lets the hub tell a second completion
// of the same reply from a new one.
//
// A resident node's connection may be waiting for the manager to resume it: its events go through the outbox
// (hook_outbox.go), in order, and the hook waits for its own at most EventWait, not at all while the transport is
// lost. A card it asks for afterwards waits for it all the same (AfterEvent).
func (o *Observer) Observe(ctx context.Context, peer *rpc.Peer, sp *Spool, resident bool, req nodeclient.Request, in hookwire.Input, stopSig string) {
	params := hookEventParams(in, stopSig, req.ReportOnly)
	if !resident { // its connection ends with its transport: written here, as it always was
		_ = peer.Notify("hook.event", params)
		return
	}
	hc := hookCallOf(ctx) // handleHook made one if serveSock did not
	if hc == nil {
		hc = &hookCall{sent: req}
	}
	e := &hookOut{req: hc.sent, in: in, at: time.Now(), params: params, sent: make(chan struct{})}
	hc.event.Store(e)
	o.add(peer, sp, e)
	if peer.Lost() {
		return // written once the manager resumes the connection, or kept for the next one
	}
	select {
	case <-e.sent:
	case <-time.After(EventWait):
	}
}

func Protected(ctx context.Context) bool {
	hc := hookCallOf(ctx)
	return hc != nil && hc.sent.WriteBoundary
}
