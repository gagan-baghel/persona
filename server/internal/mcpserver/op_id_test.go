package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Each tool call carries an operation id of its own: a UUID, the same on every try while the call waits out a hub
// switch (the node's socket gone), and another for the next call.
func TestToolsCallCarriesOneOpIDAcrossItsTries(t *testing.T) {
	oldDial, oldEvery := dialNode, retryEvery
	t.Cleanup(func() { dialNode, retryEvery = oldDial, oldEvery })
	retryEvery = time.Millisecond
	var ids []string
	dials := 0
	dialNode = func(_ context.Context, req any) ([]byte, error) {
		dials++
		call, _ := req.(map[string]any)
		id, _ := call["op_id"].(string)
		ids = append(ids, id)
		if dials == 2 { // the socket is gone for the first try of the second call only
			return nil, fmt.Errorf("%w: dial unix node.sock: no such file or directory", nodeclient.ErrNoNode)
		}
		return []byte(`{"content":[{"type":"text","text":"ok"}]}`), nil
	}
	for range 2 {
		if _, rerr := handle(context.Background(), "test", callRequest()); rerr != nil {
			t.Fatal(rerr)
		}
	}
	// ids: the first call's one try, the second call's two tries.
	if len(ids) != 3 {
		t.Fatalf("dialed %d times: %v", len(ids), ids)
	}
	for _, id := range ids {
		if !uuidV4.MatchString(id) {
			t.Fatalf("op id %q is not a UUID", id)
		}
	}
	if ids[1] != ids[2] {
		t.Fatalf("a call's tries carry different op ids: %q, %q", ids[1], ids[2])
	}
	if ids[0] == ids[1] {
		t.Fatalf("two calls carry the same op id %q", ids[0])
	}
}

// The wait for the node's socket covers a whole hub switch, as long as the node waits for the hub.
func TestToolsCallWaitsOutAHubSwitch(t *testing.T) {
	if callRedialFor < 30*time.Second {
		t.Fatalf("callRedialFor %s: a call made during a hub switch fails before the hub's 30 s window ends", callRedialFor)
	}
}

// When the manager announces op_id_dedup in tools/list, a transport drop after sending a tool call retries with the
// exact same op_id across the hub/node switch window and succeeds transparently; without the announcement (an N-1
// manager), disconnect-after-send keeps the send-once guard.
func TestToolsCallDisconnectResendRequiresOpIDDedupAnnouncement(t *testing.T) {
	runServeCase := func(t *testing.T, announce bool) (ids []string, reply string) {
		t.Helper()
		oldDial, oldEvery := dialNode, retryEvery
		t.Cleanup(func() { dialNode, retryEvery = oldDial, oldEvery })
		retryEvery = time.Millisecond

		var mu sync.Mutex
		callAttempt := 0
		dialNode = func(_ context.Context, req any) ([]byte, error) {
			m, _ := req.(map[string]any)
			switch m["kind"] {
			case "mcp.tools":
				if announce {
					return []byte(`{"tools":[{"name":"notify_user","description":"notify"}],"op_id_dedup":true}`), nil
				}
				return []byte(`{"tools":[{"name":"notify_user","description":"notify"}]}`), nil
			case "mcp.call":
				mu.Lock()
				callAttempt++
				n := callAttempt
				if id, _ := m["op_id"].(string); id != "" {
					ids = append(ids, id)
				}
				mu.Unlock()
				switch n {
				case 1:
					return nil, errors.New("node closed connection: EOF")
				case 2:
					return nil, fmt.Errorf("%w: dial unix node.sock: no such file or directory", nodeclient.ErrNoNode)
				default:
					return []byte(`{"content":[{"type":"text","text":"delivered-once"}]}`), nil
				}
			default:
				return []byte(`{}`), nil
			}
		}

		in, w := io.Pipe()
		out := &syncBuf{}
		done := make(chan error, 1)
		go func() { done <- Serve(context.Background(), "test", in, out) }()

		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
		waitFor(t, "tools/list response", func() bool { return strings.Contains(out.String(), `"id":1`) })
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify_user","arguments":{}}}`+"\n")
		waitFor(t, "tools/call response", func() bool { return strings.Contains(out.String(), `"id":2`) })
		_ = w.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ids...), out.String()
	}

	t.Run("announced", func(t *testing.T) {
		ids, out := runServeCase(t, true)
		if len(ids) != 3 {
			t.Fatalf("dials = %d (%v), want 3 (disconnect -> no-node -> success)", len(ids), ids)
		}
		if ids[0] != ids[1] || ids[1] != ids[2] || !uuidV4.MatchString(ids[0]) {
			t.Fatalf("op_ids across retries = %v, want identical UUIDv4", ids)
		}
		if !strings.Contains(out, "delivered-once") || strings.Contains(out, `"isError":true`) {
			t.Fatalf("unexpected reply: %s", out)
		}
	})

	t.Run("legacy_unannounced", func(t *testing.T) {
		ids, out := runServeCase(t, false)
		if len(ids) != 1 {
			t.Fatalf("legacy peer retried after disconnect: dials = %d (%v), want 1", len(ids), ids)
		}
		if !strings.Contains(out, "may have run") {
			t.Fatalf("legacy reply = %s, want may-have-run warning", out)
		}
	})

	t.Run("cancelled_context_stops_retry", func(t *testing.T) {
		oldDial, oldEvery := dialNode, retryEvery
		t.Cleanup(func() { dialNode, retryEvery = oldDial, oldEvery })
		retryEvery = time.Millisecond
		var flag atomic.Bool
		flag.Store(true)
		ctx, cancel := context.WithCancel(withOpIDDedup(context.Background(), &flag))
		dials := 0
		dialNode = func(context.Context, any) ([]byte, error) {
			dials++
			cancel()
			return nil, errors.New("node closed connection: EOF")
		}
		_, err := callNode(ctx, map[string]any{"kind": "mcp.call", "op_id": "00000000-0000-4000-8000-000000000001"})
		if err == nil || dials != 1 {
			t.Fatalf("cancelled resend: dials=%d err=%v, want 1 dial and error", dials, err)
		}
	})
}

func TestCallNodeRedialWindowStartsOnFirstFailure(t *testing.T) {
	t.Run("long_running_call_recovers_after_hub_switch", func(t *testing.T) {
		oldDial, oldEvery, oldRedial := dialNode, retryEvery, callRedialFor
		t.Cleanup(func() { dialNode, retryEvery, callRedialFor = oldDial, oldEvery, oldRedial })
		retryEvery = 500 * time.Millisecond
		callRedialFor = 30 * time.Second

		synctest.Test(t, func(t *testing.T) {
			var flag atomic.Bool
			flag.Store(true)
			ctx := withOpIDDedup(context.Background(), &flag)

			var ids []string
			dials := 0
			dialNode = func(ctx context.Context, req any) ([]byte, error) {
				dials++
				m, _ := req.(map[string]any)
				if id, _ := m["op_id"].(string); id != "" {
					ids = append(ids, id)
				}
				switch dials {
				case 1:
					// Simulate an in-flight tool call that runs longer than callRedialFor before a hub switch drops the socket.
					timer := time.NewTimer(callRedialFor + 15*time.Second)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return nil, errors.New("node closed connection: EOF")
				case 2:
					return nil, fmt.Errorf("%w: dial unix node.sock: no such file or directory", nodeclient.ErrNoNode)
				default:
					return []byte(`{"content":[{"type":"text","text":"recovered"}]}`), nil
				}
			}

			opID := "00000000-0000-4000-8000-000000000042"
			line, err := callNode(ctx, map[string]any{"kind": "mcp.call", "op_id": opID})
			if err != nil {
				t.Fatalf("callNode failed after long-running disconnect: err=%v dials=%d", err, dials)
			}
			if !strings.Contains(string(line), "recovered") {
				t.Fatalf("callNode reply = %s, want recovered", string(line))
			}
			if dials != 3 || len(ids) != 3 || ids[0] != opID || ids[1] != opID || ids[2] != opID {
				t.Fatalf("unexpected redial attempts: dials=%d ids=%v", dials, ids)
			}
		})
	})

	t.Run("long_running_call_still_bounds_redial_window", func(t *testing.T) {
		oldDial, oldEvery, oldRedial := dialNode, retryEvery, callRedialFor
		t.Cleanup(func() { dialNode, retryEvery, callRedialFor = oldDial, oldEvery, oldRedial })
		retryEvery = 5 * time.Second
		callRedialFor = 30 * time.Second

		synctest.Test(t, func(t *testing.T) {
			var flag atomic.Bool
			flag.Store(true)
			ctx := withOpIDDedup(context.Background(), &flag)

			start := time.Now()
			dials := 0
			dialNode = func(ctx context.Context, _ any) ([]byte, error) {
				dials++
				if dials == 1 {
					timer := time.NewTimer(callRedialFor + 15*time.Second)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return nil, errors.New("node closed connection: EOF")
				}
				return nil, fmt.Errorf("%w: dial unix node.sock: no such file or directory", nodeclient.ErrNoNode)
			}

			_, err := callNode(ctx, map[string]any{"kind": "mcp.call", "op_id": "00000000-0000-4000-8000-000000000043"})
			if err == nil {
				t.Fatal("callNode succeeded when node never recovered, want error")
			}
			elapsed := time.Since(start)
			// 45s initial run + 30s bounded redial window = 75s total.
			if dials < 2 || elapsed < 75*time.Second || elapsed > 80*time.Second {
				t.Fatalf("redial bounding: dials=%d elapsed=%s, want >=2 dials and ~75s total", dials, elapsed)
			}
		})
	})

	t.Run("zero_redial_window_does_not_retry", func(t *testing.T) {
		oldDial, oldEvery, oldRedial := dialNode, retryEvery, callRedialFor
		t.Cleanup(func() { dialNode, retryEvery, callRedialFor = oldDial, oldEvery, oldRedial })
		retryEvery = time.Millisecond
		callRedialFor = 0

		dials := 0
		dialNode = func(context.Context, any) ([]byte, error) {
			dials++
			return nil, fmt.Errorf("%w: dial unix node.sock: connection refused", nodeclient.ErrNoNode)
		}
		_, err := callNode(context.Background(), map[string]any{"kind": "mcp.call", "op_id": "00000000-0000-4000-8000-000000000044"})
		if err == nil || dials != 1 {
			t.Fatalf("zero redial window: dials=%d err=%v, want 1 dial and error", dials, err)
		}
	})
}
