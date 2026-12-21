package inturn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// One claim can be in flight for a session. No payload is stored here.
// Finish runs outside the book lock, with the claim still excluding a drain.
type flight struct {
	machine, receipt string
	finish           func(bool)
	timer            *time.Timer
}

func (b *Book[T]) Busy(session string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.flights[session] != nil
}

func (b *Book[T]) Begin(session string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if session == "" || b.flights[session] != nil {
		return false
	}
	if b.flights == nil {
		b.flights = map[string]*flight{}
	}
	b.flights[session] = &flight{}
	return true
}

func (b *Book[T]) End(session string) {
	b.mu.Lock()
	delete(b.flights, session)
	b.mu.Unlock()
}

// Resolve accepts exactly one completion, from the original machine and
// session. Delayed or repeated acknowledgements cannot settle a later pull.
func (b *Book[T]) resolve(machine, session, receipt string, delivered bool) bool {
	b.mu.Lock()
	f := b.flights[session]
	if f == nil || f.machine != machine || f.receipt != receipt || f.finish == nil {
		b.mu.Unlock()
		return false
	}
	finish := f.finish
	f.finish = nil
	f.timer.Stop()
	b.mu.Unlock()
	defer b.End(session)
	finish(delivered)
	return true
}

const claimTimeout = 5 * time.Second

// Pull shares the result budget and claim lock with MCP. A reply that
// never reached the hook releases its claims on cancellation or expiry.
func (b *Book[T]) Pull(ctx context.Context, machine string, q assistantwire.InTurnQuery, take func(int) (string, bool, func(bool))) (assistantwire.InTurnReply, error) {
	var reply assistantwire.InTurnReply
	session := q.SessionID.String()
	if session == "" || machine == "" || q.Used < 0 {
		return reply, errors.New("invalid in-turn request")
	}
	if q.Receipt != "" {
		b.resolve(machine, session, q.Receipt, true)
		return reply, nil
	}
	if err := ctx.Err(); err != nil {
		return reply, err
	}
	budget := MaxInlineToolResultBytes - q.Used
	if budget <= 0 || !b.Begin(session) {
		reply.More = true
		return reply, nil
	}
	block, more, finish := take(budget)
	if block == "" || ctx.Err() != nil {
		defer b.End(session)
		if finish != nil {
			finish(false)
		}
		// A full budget cannot fit this head. Leave it to the turn-end
		// drain. A receipt may leave more room on the next tool call.
		reply.More = more && (q.Used > 0 || ctx.Err() != nil)
		return reply, ctx.Err()
	}
	var key [16]byte
	rand.Read(key[:])
	receipt := hex.EncodeToString(key[:])
	b.mu.Lock()
	f := b.flights[session]
	f.machine, f.receipt, f.finish = machine, receipt, finish
	f.timer = time.AfterFunc(claimTimeout, func() { b.resolve(machine, session, receipt, false) })
	b.mu.Unlock()
	return assistantwire.InTurnReply{Block: block, More: more, Receipt: receipt}, nil
}

type notifier interface {
	NodeAnnounced(string, string) bool
	Notify(devicewire.NodeEvent)
}

// Signal goes through the same authenticated one-way path as MCP wait
// updates. Older nodes never receive an event or need to acknowledge one.
func (b *Book[T]) Signal(devices any, machine, session string, pending func() bool) {
	d, ok := devices.(notifier)
	if !ok || session == "" || machine == "" || !d.NodeAnnounced(machine, nodeproto.InTurnHook) {
		return
	}
	// Read and enqueue in the same order. A delayed clear must not erase
	// a newer hold. No book or relay lock is held across Notify.
	b.signals.Lock()
	defer b.signals.Unlock()
	raw, _ := json.Marshal(assistantwire.InTurnSignal{SessionID: wireids.SessionID(session), Pending: pending()})
	d.Notify(devicewire.NodeEvent{MachineID: machine, Event: assistantwire.EventInTurn, Params: raw})
}
