package rpc

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestSuspendCallsDrainsOldRepliesAndRefusesUnsentWork(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx := testTimeout(t, 2*time.Second)
	manager, node := New("h", a), New("n", b)
	started, release := make(chan struct{}), make(chan struct{})
	node.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
		close(started)
		<-release
		return map[string]bool{"ok": true}, nil
	}
	go manager.Serve(ctx, a)
	go node.Serve(ctx, b)
	result := async(func() error { return manager.Call(ctx, "operation", nil, nil) })
	_, waitErr := await(ctx, nil, started)
	requireOK(t, waitErr)
	manager.SuspendCalls()
	requireErrorIs(t, manager.Call(ctx, "must-not-be-sent", nil, nil), ErrSuspended)
	manager.mu.Lock()
	pending := len(manager.pending)
	manager.mu.Unlock()
	require(t, pending == 1, "pending calls=%d; refused work was registered", pending)
	close(release)
	requireOK(t, manager.WaitPending(ctx))
	requireOK(t, <-result)
	manager.ResumeCalls()
}
