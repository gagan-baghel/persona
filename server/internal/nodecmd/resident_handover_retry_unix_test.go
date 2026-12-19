//go:build unix

package nodecmd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/rpc"
)

// newHandoverCancelPeer backs the peer registered with the reload with a real
// rpc.Peer over a net.Pipe and a manager that answers the restart-barrier
// state.load call CancelAnnouncement issues on the failed-announce path. A
// zero rpc.Peer has nil pending/methods maps, so Peer.Call panics on the map
// write; rpc.New initializes them and the pipe makes the cancel call a real
// round trip instead of a nil-map assignment.
func newHandoverCancelPeer(t *testing.T) *rpc.Peer {
	t.Helper()
	peerConn, managerConn := net.Pipe()
	t.Cleanup(func() {
		_ = peerConn.Close()
		_ = managerConn.Close()
	})
	peer := rpc.New("node", peerConn)
	manager := rpc.New("manager", managerConn)
	manager.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "state.load" {
			return map[string]bool{"restart_barrier": false}, nil
		}
		return map[string]any{}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { _ = manager.Serve(ctx, managerConn) }()
	go func() { _ = peer.Serve(ctx, peerConn) }()
	return peer
}

// A deployment handover whose ack fails because the hub connection closed tries again once that
// connection is serving, and the retry still waits out Prepare before it announces.
func TestDeploymentHandoverRetriesAfterClosedAck(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ackErr  error
		reason  string
		update  string
		retries bool
	}{
		{name: "connection-closed", ackErr: errors.New("rpc: connection closed"), reason: "deployment", retries: true},
		{name: "ack-deadline", ackErr: context.DeadlineExceeded, reason: "deployment", retries: true},
		{name: "wire-closed", ackErr: &rpc.Error{Message: rpc.ErrClosed.Error()}, reason: "tailcat update", retries: true},
		{name: "other-failure", ackErr: errors.New("peer timeout"), reason: "deployment", retries: false},
		{name: "canceled", ackErr: context.Canceled, reason: "deployment", retries: false},
		{name: "update-id", ackErr: errors.New("rpc: connection closed"), reason: "update", update: "upd-1", retries: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortResidentHome(t)
			t.Setenv("INVOCATION_ID", "")
			t.Setenv("XPC_SERVICE_NAME", "")
			transport, err := node.OpenResidentTransport(t.Context(), node.DefaultLocalConfig())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { transport.Close() })

			exe := filepath.Join(t.TempDir(), "persona-node")
			if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
				t.Fatal(err)
			}
			updater := nodeupdate.NewForTest("old", exe, func(string) {}, nodeupdate.Options{Supervised: true})
			t.Cleanup(updater.Close)

			reload := &node.ResidentReload{}
			var logs strings.Builder
			logger := log.New(&logs, "", 0)
			reload.SetLogger(logger)
			peer := newHandoverCancelPeer(t)

			var prepares atomic.Int32
			release := make(chan struct{})
			entered := make(chan struct{})
			failed := make(chan struct{})
			var announces atomic.Int32
			plan := residentHandoverPlan{
				updater:   updater,
				reload:    reload,
				transport: transport,
				logger:    logger,
				program:   "persona-node",
				preflight: func(context.Context, *log.Logger, string, string) (*nodeupdate.Check, error) {
					return &nodeupdate.Check{Version: "next", OS: runtime.GOOS, Arch: runtime.GOARCH, ResidentHandover: true}, nil
				},
				prepare: func(ctx context.Context) error {
					if prepares.Add(1) == 2 {
						close(entered)
						select {
						case <-release:
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				},
				announce: func(context.Context) error {
					if announces.Add(1) == 1 {
						close(failed)
						return tc.ackErr
					}
					return nil
				},
			}

			type result struct {
				ok   bool
				stop bool
			}
			done := make(chan result, 1)
			go func() {
				files, ok, stop := plan.attempt(t.Context(), tc.reason, tc.update)
				if files != nil {
					files.Close()
				}
				done <- result{ok: ok, stop: stop}
			}()

			if tc.retries {
				select {
				case <-failed:
				case got := <-done:
					t.Fatalf("handover finished before the ack failed: %+v logs=%s", got, logs.String())
				case <-t.Context().Done():
					t.Fatal(t.Context().Err())
				}
				// The failed ack closed nothing here. The next serving connection is what lets the retry start.
				reload.SetTestPeer(peer)
				reload.MarkServing(peer)
				select {
				case <-entered:
				case got := <-done:
					t.Fatalf("handover finished before the retry drain: %+v logs=%s", got, logs.String())
				case <-t.Context().Done():
					t.Fatal(t.Context().Err())
				}
				if got := announces.Load(); got != 1 {
					t.Fatalf("announce calls while the retry is still draining = %d, want 1", got)
				}
				close(release)
			} else {
				close(release)
			}

			select {
			case got := <-done:
				if tc.retries {
					if !got.ok || got.stop {
						t.Fatalf("attempt = %+v, want handover logs=%s", got, logs.String())
					}
					if announces.Load() != 2 {
						t.Fatalf("announce calls = %d, want 2", announces.Load())
					}
				} else if got.ok || announces.Load() != 1 {
					t.Fatalf("attempt = %+v announces=%d, want one failed ack and no handover", got, announces.Load())
				}
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			}
		})
	}
}
