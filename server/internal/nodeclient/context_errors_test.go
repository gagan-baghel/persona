package nodeclient

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listenDialTestNode puts a throwaway socket at SocketPath. The accepted connection reads one request line, then
// either closes immediately or stays silent until the client goes away.
func listenDialTestNode(t *testing.T, closeAfterRequest bool) <-chan struct{} {
	t.Helper()
	// A unix socket path is limited to about 104 bytes; a full t.TempDir plus a long test name can exceed it.
	dir, err := os.MkdirTemp("/tmp", "nc")
	if err != nil {
		dir, err = os.MkdirTemp("", "nc")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("PERSONA_HOME", dir)
	if err := os.MkdirAll(filepath.Dir(SocketPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		accepted <- struct{}{}
		_, _ = bufio.NewReader(conn).ReadBytes('\n')
		if closeAfterRequest {
			return
		}
		_, _ = conn.Read(make([]byte, 1))
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return accepted
}

func TestDialInterruptibleDeadlineIsNotAPeerClose(t *testing.T) {
	listenDialTestNode(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := DialInterruptible(ctx, Request{Kind: "ping"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dial error = %v, want context.DeadlineExceeded", err)
	}
	if strings.Contains(err.Error(), "node closed connection") || strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("deadline was misreported as a node failure: %v", err)
	}
}

func TestDialInterruptibleCancelIsNotAPeerClose(t *testing.T) {
	accepted := listenDialTestNode(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-accepted
		cancel()
	}()
	_, err := DialInterruptible(ctx, Request{Kind: "ping"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("dial error = %v, want context.Canceled", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "node closed connection") {
		t.Fatalf("cancellation was misreported: %v", err)
	}
}

func TestDialInterruptibleRealPeerCloseStillReportsClosedConnection(t *testing.T) {
	listenDialTestNode(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := DialInterruptible(ctx, Request{Kind: "ping"})
	if err == nil || !strings.Contains(err.Error(), "node closed connection") {
		t.Fatalf("dial error = %v, want node closed connection", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Fatalf("peer close was misclassified as a context error: %v", err)
	}
}
