package runtimesdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerDuplicateRequestIDRetainsReplacementCancel(t *testing.T) {
	c1, c2 := net.Pipe()
	t.Cleanup(func() {
		_ = c1.Close()
		_ = c2.Close()
	})

	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	secondCancelled := make(chan struct{})
	releaseSecond := make(chan struct{})

	var calls atomic.Int32
	p := newPeer(c1, "g", 0, func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
		n := calls.Add(1)
		if n == 1 {
			close(firstStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		close(secondStarted)
		select {
		case <-ctx.Done():
			close(secondCancelled)
			return nil, ctx.Err()
		case <-releaseSecond:
			return map[string]bool{"leaked": true}, nil
		}
	}, nil)
	p.start()
	t.Cleanup(func() {
		p.close(ErrClosed)
		p.waitHandlers()
	})
	t.Cleanup(func() { close(releaseSecond) })

	replies := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(c2)
		for scanner.Scan() {
			replies <- scanner.Text()
		}
	}()

	writeLine := func(line string) {
		t.Helper()
		if _, err := c2.Write([]byte(line + "\n")); err != nil {
			t.Fatalf("write to peer: %v", err)
		}
	}

	writeLine(`{"id":"dup-1","method":"work","params":{}}`)
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first handler did not start")
	}

	// Send a second request reusing the same ID while the first is still active.
	writeLine(`{"id":"dup-1","method":"work","params":{}}`)
	select {
	case <-secondStarted:
	case <-time.After(time.Second):
		t.Fatal("replacement handler did not start")
	}

	// Wait for the superseded first handler to write its cancellation reply and finish its defers.
	select {
	case <-replies:
	case <-time.After(time.Second):
		t.Fatal("superseded first handler did not reply")
	}
	deadline := time.Now().Add(50 * time.Millisecond)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		n := len(p.running)
		p.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	// rpc.cancel must still cancel the replacement handler.
	writeLine(`{"event":"rpc.cancel","params":{"id":"dup-1"}}`)
	select {
	case <-secondCancelled:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("replacement request was not cancelled after superseded handler exited")
	}
}

func TestPeerCallOversizedFrameKeepsConnectionAlive(t *testing.T) {
	c1, c2 := net.Pipe()
	t.Cleanup(func() {
		_ = c1.Close()
		_ = c2.Close()
	})

	server := newPeer(c2, "s", 256, func(_ context.Context, _ string, params json.RawMessage) (any, error) {
		var req pingRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return pingResult{Echo: req.Value}, nil
	}, nil)
	server.start()
	t.Cleanup(func() {
		server.close(ErrClosed)
		server.waitHandlers()
	})

	client := newPeer(c1, "c", 256, nil, nil)
	client.start()
	t.Cleanup(func() {
		client.close(ErrClosed)
		client.waitHandlers()
	})

	ctx := testCtx(t)
	var before pingResult
	if err := client.call(ctx, "echo", pingRequest{Value: "ok"}, &before); err != nil || before.Echo != "ok" {
		t.Fatalf("baseline call failed: res=%+v err=%v", before, err)
	}

	var oversized pingResult
	err := client.call(ctx, "echo", pingRequest{Value: strings.Repeat("a", 512)}, &oversized)
	if err == nil {
		t.Fatal("expected oversized frame error, got nil")
	}
	if errors.Is(err, ErrClosed) {
		t.Fatalf("oversized call returned ErrClosed instead of frame-limit error: %v", err)
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected frame-limit error, got %v", err)
	}
	if client.isClosed() {
		t.Fatal("oversized outbound call closed a healthy peer connection")
	}

	var after pingResult
	if err := client.call(ctx, "echo", pingRequest{Value: "still-alive"}, &after); err != nil || after.Echo != "still-alive" {
		t.Fatalf("follow-up call after oversized frame failed: res=%+v err=%v", after, err)
	}
}
