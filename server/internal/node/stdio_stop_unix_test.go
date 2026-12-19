//go:build !windows

package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// A stdio node whose context is cancelled (SIGTERM, cmd/personad) ends its connection and runs Serve's cleanup though
// the read on stdin never returns: stdin from sshd is a blocking descriptor, which neither Close nor a deadline
// interrupts, so the node used to go on serving until it was killed, and a kill skips the cleanup (#23087).
func TestStdioNodeStopsWhenCancelledWithStdinStillOpen(t *testing.T) {
	shortenKeeperStop(t, 200*time.Millisecond, 10*time.Second)
	home := shortHome(t)
	t.Setenv("PERSONA_HOME", filepath.Join(home, ".persona"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CODEX_CONFIG_DIR", "")
	t.Setenv("HERDR_CONFIG_PATH", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", os.Getenv("PATH")) // New puts ~/.local/bin and the like in front
	n, err := New("test")
	if err != nil {
		t.Fatal(err)
	}
	n.logger.SetOutput(io.Discard)
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.codices.scan = func() []codexProcess { return nil }
	n.codices.checked = func() ([]codexProcess, bool) { return nil, true }
	stubborn, polite, spare := connectionEndProcs(t, n)

	// The hub's end stays open for the whole test: after the ping below nothing more arrives, and nothing closes it.
	n2hR, n2hW := io.Pipe()
	h2nR, h2nW := io.Pipe()
	hub := rpc.New("h", h2nW)
	hub.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return map[string]any{}, nil }
	hubCtx, hubStop := context.WithCancel(context.Background())
	go func() { _ = hub.Serve(hubCtx, n2hR) }()

	ctx, cancel := context.WithCancel(context.Background())
	var serveErr error
	served := make(chan struct{})
	go func() {
		defer close(served)
		serveErr = serveStandalone(ctx, n, DefaultLocalConfig(), struct{ io.Reader }{h2nR}, n2hW) // no Close to reach: as a blocking stdin
	}()
	t.Cleanup(func() {
		cancel()
		hubStop()
		_ = h2nW.Close() // only now does the read return: a Serve still waiting on it ends with the test
		_ = n2hR.Close()
		select {
		case <-served:
		case <-time.After(30 * time.Second):
		}
	})

	// The answer is the hook: the node is serving, and its read loop is back on a read that will not return.
	callCtx, callDone := context.WithTimeout(context.Background(), 20*time.Second)
	defer callDone()
	if err := hub.Call(callCtx, "ping", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}

	cancel() // SIGTERM
	select {
	case <-served:
		if !errors.Is(serveErr, context.Canceled) {
			t.Errorf("Serve returned %v, want the cancellation", serveErr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Serve still waits on stdin 30s after its context was cancelled")
	}
	allExited(t, "Serve returned", stubborn, polite, spare)
}
