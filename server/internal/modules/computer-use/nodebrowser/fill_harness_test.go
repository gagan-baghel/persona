package nodebrowser

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/node/nodekit"
	"github.com/nwverse/persona/server/internal/proto"
)

// The browser module never imports the node root, so its fill tests stand in for the core secret stage with an
// in-memory one-shot ticket store behind the same computerport.FillTaker seam production uses.

// fakeFillTickets is a one-shot fill ticket store: a ticket yields its staged values once, then is gone, exactly like
// the node core's secretStage.takeFill.
type fakeFillTickets struct {
	mu     sync.Mutex
	values map[string][][]byte
}

func newFakeFillTickets() *fakeFillTickets {
	return &fakeFillTickets{values: map[string][][]byte{}}
}

// stage records values under a fresh ticket and returns the stage result the call params carry.
func (f *fakeFillTickets) stage(values ...string) proto.SecretStageResult {
	raw := make([][]byte, 0, len(values))
	for _, v := range values {
		raw = append(raw, []byte(v))
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	ticket := hex.EncodeToString(b[:])
	f.mu.Lock()
	f.values[ticket] = raw
	f.mu.Unlock()
	return proto.SecretStageResult{Ticket: ticket}
}

// take is the computerport.FillTaker implementation: the values leave the store on the first take.
func (f *fakeFillTickets) take(ticket string) [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	values, ok := f.values[ticket]
	if !ok {
		return nil
	}
	delete(f.values, ticket)
	return values
}

// installFillTestSeam points the module's ticket seam at a fresh fake store and gives the module a fresh fill memory.
// It restores both globals on cleanup.
func installFillTestSeam(t *testing.T) *fakeFillTickets {
	t.Helper()
	tickets := newFakeFillTickets()
	oldTaker := takeFillValues
	takeFillValues = tickets.take
	oldMemory := browserFillMemory
	browserFillMemory = nodekit.NewFillMemory()
	t.Cleanup(func() {
		takeFillValues = oldTaker
		browserFillMemory = oldMemory
	})
	return tickets
}

// stageFillForTest stages values in the installed fake store; the returned ticket is what a call's secrets carry.
func stageFillForTest(t *testing.T, tickets *fakeFillTickets, values ...string) proto.SecretStageResult {
	t.Helper()
	return tickets.stage(values...)
}
