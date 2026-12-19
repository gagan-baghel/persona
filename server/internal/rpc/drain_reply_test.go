package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"
)

type holdRequestWriteReturn struct {
	io.Writer
	release <-chan struct{}
}

func (w holdRequestWriteReturn) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	<-w.release
	return n, err
}

func TestReplyPublishedBeforeCloseWinsEvenBeforeCallResumes(t *testing.T) {
	for i := 0; i < 50; i++ {
		a, b := net.Pipe()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseWrite := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(func() { releaseWrite(); cancel(); _ = a.Close(); _ = b.Close() })
		manager, node := New("m", holdRequestWriteReturn{Writer: a, release: release}), New("n", b)
		handled := make(chan struct{})
		node.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
			close(handled)
			return map[string]bool{"completed": true}, nil
		}
		go manager.Serve(ctx, a)
		go node.Serve(ctx, b)
		var reply struct {
			Completed bool `json:"completed"`
		}
		done := async(func() error { return manager.Call(ctx, "write", nil, &reply) })
		// Hold Call before its receive select, then let the actual reply drain. Closure and the successful result
		// will both be ready when Call is released.
		_, waitErr := await(ctx, nil, handled)
		requireOK(t, waitErr)
		requireOK(t, manager.WaitPending(ctx))
		manager.Close(io.EOF)
		releaseWrite()
		select {
		case err := <-done:
			require(t, err == nil && reply.Completed, "known reply lost after drain: error=%v reply=%+v", err, reply)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		cancel()
		_ = a.Close()
		_ = b.Close()
	}
}

func TestCloseReportsCallsCutOff(t *testing.T) {
	hub, node := pair(t)
	release := make(chan struct{})
	arrived := make(chan struct{}, 3)
	node.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "quick" {
			return "ok", nil
		}
		arrived <- struct{}{} // registered on the hub's side before it was written
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	}
	defer close(release)
	type closed struct {
		err      error
		inflight []string
	}
	got := make(chan closed, 1)
	hub.OnClose = func(err error, inflight []string) { got <- closed{err, inflight} }
	requireOK(t, hub.Call(context.Background(), "quick", nil, nil))
	errs := make(chan error, 3)
	for _, method := range []string{"session.start", "ping", "ping"} {
		go func() { errs <- hub.Call(context.Background(), method, nil, nil) }()
	}
	for range 3 {
		receiveWithin(t, arrived, 5*time.Second, "the calls did not reach the node")
	}
	why := errors.New("half-open link")
	hub.Close(why)
	select {
	case c := <-got:
		require(t, !(c.err != why || !reflect.DeepEqual(c.inflight, []string{"ping", "ping", "session.start"})), "OnClose(%v, %v)", c.err, c.inflight)
	case <-time.After(5 * time.Second):
		t.Fatal("OnClose not called")
	}
	for range 3 {
		requireErrorIs(t, <-errs, ErrDropped)
	}
	hub.Close(errors.New("again")) // once only
	select {
	case c := <-got:
		t.Fatalf("OnClose called again: %v", c)
	default:
	}
}

type heldReply struct {
	entered chan struct{}
	allow   chan struct{}
	once    sync.Once
}

func (w *heldReply) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.allow
	return len(p), nil
}

func TestAfterReplyWaitsForWriteEvenWhenCallerCancels(t *testing.T) {
	writer := &heldReply{entered: make(chan struct{}), allow: make(chan struct{})}
	peer := New("n", writer)
	peer.TrackReplies = true
	released := make(chan struct{})
	peer.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
		check(t, AfterReply(ctx, func() { close(released) }), "reply hook was not registered")
		return map[string]bool{"ok": true}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() { defer close(finished); peer.handle(ctx, message{ID: "h1", Method: "write"}) }()
	receiveWithin(t, writer.entered, time.Second, "reply did not start")
	cancel()
	require(t, !ready(released), "an admitted operation was released before its reply write")
	close(writer.allow)
	receiveWithin(t, released, time.Second, "reply completion did not release the operation")
	<-finished
}

func TestAfterReplyRequiresTrackedHandlerContext(t *testing.T) {
	require(t, !AfterReply(context.Background(), func() { t.Error("unexpected hook") }), "a direct handler call pretended to have a reply boundary")
}
