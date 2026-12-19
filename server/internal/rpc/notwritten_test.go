package rpc

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCallSaysWhenItWasNeverWritten(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	p := New("h", w)
	stuck := async(func() error { return p.Call(context.Background(), "file.upload", nil, nil) }) // nobody reads: its write blocks
	deadline := time.Now().Add(5 * time.Second)
	for len(p.wsem) == 0 {
		require(t, !time.Now().After(deadline), "the first call never took the writer")
		<-time.After(time.Millisecond)
	}
	ctx := testTimeout(t, 50*time.Millisecond)
	err := p.Call(ctx, "ping", nil, nil)
	require(t, errors.Is(err, ErrNotWritten) && errors.Is(err, context.DeadlineExceeded) && err.Error() == context.DeadlineExceeded.Error(), "ping behind a stuck write: %v", err)

	go func() { _, _ = io.Copy(io.Discard, r) }() // the line goes out now, and no answer comes
	ctx2 := testTimeout(t, 50*time.Millisecond)
	err = p.Call(ctx2, "ping", nil, nil)
	require(t, errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrNotWritten), "written ping left unanswered: %v", err)
	p.Close(errors.New("done"))
	<-stuck
}

func TestCallSaysWhenItWaitedForWriter(t *testing.T) {
	w := newStuckWriter()
	p := New("h", w)
	uploadDone := async(func() error { return p.Call(context.Background(), "file.upload.chunk", nil, nil) })
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(w.release) }) }
	t.Cleanup(func() {
		release()
		p.Close(errors.New("done"))
		select {
		case <-uploadDone:
		case <-time.After(time.Second):
			t.Error("upload did not stop")
		}
	})
	receiveWithin(t, w.started, time.Second, "the upload never took the writer")

	ctx := testTimeout(t, 100*time.Millisecond)
	pingDone := async(func() error { return p.Call(ctx, "ping", nil, nil) })
	deadline := time.Now().Add(time.Second)
	for p.writeWaiters.Load() == 0 {
		require(t, !time.Now().After(deadline), "ping never queued behind the upload")
		<-time.After(time.Millisecond)
	}
	release() // the upload frees the writer; the ping is written and then runs out of time for a pong
	err := <-pingDone
	require(t, errors.Is(err, ErrWriteDelayed) && errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrNotWritten), "ping after the delayed write: %v", err)
	if remaining, ok := WriteDelayRemaining(err); !ok || remaining <= 0 || remaining > 100*time.Millisecond {
		t.Fatalf("remaining response budget = %v, %v; want (0, 100ms]", remaining, ok)
	}
	if !strings.Contains(w.String(), `"method":"ping"`) {
		t.Fatalf("ping never reached the wire: %q", w.String())
	}
}
