//go:build unix

package node

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// A standalone stdio node whose hub pinged it and then went silent, stdin still open as over a half-open link, ends
// its connection and frees its sockets for the hub's next node (#30255). It kept them until sshd's ClientAlive probes
// killed it, minutes later, and every node the hub started meanwhile exited with "a node is already listening".
func TestStdioNodeEndsTheConnectionWhenItsHubFallsSilent(t *testing.T) {
	silence := hubSilence
	hubSilence = 200 * time.Millisecond
	t.Cleanup(func() { hubSilence = silence })
	n := stdioTestNode(t, shortHome(t))
	logs := &syncBuffer{}
	n.logger.SetOutput(logs)

	// The hub's end stays open for the whole test, and after the calls below nothing more arrives.
	n2hR, n2hW := io.Pipe()
	h2nR, h2nW := io.Pipe()
	hub := rpc.New("h", h2nW)
	hub.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return map[string]any{}, nil }
	hubCtx, hubStop := context.WithCancel(context.Background())
	go func() { _ = hub.Serve(hubCtx, n2hR) }()

	ctx, cancel := context.WithCancel(context.Background())
	config := DefaultLocalConfig()
	var serveErr error
	served := make(chan struct{})
	go func() {
		defer close(served)
		serveErr = serveStandalone(ctx, n, config, struct{ io.Reader }{h2nR}, n2hW) // no Close to reach: as a blocking stdin
	}()
	t.Cleanup(func() {
		cancel()
		hubStop()
		_ = h2nW.Close()
		_ = n2hR.Close()
		select {
		case <-served:
		case <-time.After(30 * time.Second):
		}
	})
	callCtx, callDone := context.WithTimeout(context.Background(), 20*time.Second)
	defer callDone()

	// Before the hub's first ping nothing is cut, and the node holds the sockets a next one would claim.
	if err := hub.Call(callCtx, "test.not_a_method", map[string]any{}, nil); err == nil {
		t.Fatal("an unknown method answered without an error")
	}
	select {
	case <-served:
		t.Fatalf("the connection ended before the hub pinged: %v", serveErr)
	default:
	}
	claimCtx, claimDone := context.WithTimeout(context.Background(), 10*time.Second)
	defer claimDone()
	next := newSocketOwner(config.AttachPath+".run", nil, config.HookPath, config.RuntimePath)
	if err := next.claimStandalone(claimCtx, config); err == nil || !strings.Contains(err.Error(), "already listening") {
		next.close(nil)
		t.Fatalf("a next node claimed the sockets of one still serving: %v", err)
	}

	if err := hub.Call(callCtx, "ping", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
		if serveErr != nil {
			t.Errorf("Serve returned %v, want nil: the hub went away", serveErr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the connection still waits on stdin 30s after the hub fell silent")
	}
	if !strings.Contains(logs.String(), "no frame from the hub for") {
		t.Errorf("the log does not say why the connection ended:\n%s", logs)
	}
	if err := next.claimStandalone(claimCtx, config); err != nil {
		t.Fatalf("the hub's next node cannot claim the sockets: %v", err)
	}
	next.close(nil)
}
