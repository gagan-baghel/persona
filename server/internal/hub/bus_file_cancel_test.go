package hub

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestBusFileCallCancelReachesManager(t *testing.T) {
	checkBusCancellation(t, devicewire.MethodFileCall, "file.copy", `{}`, false)
}

// Exercise the node entry point for file/read operations and the manager bus entry point for retirement.
func checkBusCancellation(t *testing.T, method, operation, params string, direct bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		started, cancelled := make(chan struct{}), make(chan struct{})
		playManager(t, h, func(ctx context.Context, got string, _ json.RawMessage) (any, error) {
			if got != method {
				return map[string]any{}, nil
			}
			close(started)
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		})
		if !direct {
			setBusNodeReady(h)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			raw := json.RawMessage(params)
			if direct {
				done <- h.callBusAsIs(ctx, busAssistant, method, devicewire.NodeCall{MachineID: "m1", Method: operation, Params: raw}, nil)
			} else {
				done <- (&busNode{h: h, id: "m1"}).Call(ctx, operation, raw, nil)
			}
		}()
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("%s ended before reaching the manager: %v", operation, err)
		case <-time.After(time.Second):
			t.Fatalf("manager did not receive %s", method)
		}
		cancel()
		receiveWithin(t, cancelled, time.Second, method+" cancellation")
		err := receiveWithin(t, done, time.Second, operation+" caller")
		if direct {
			requireThat(t, err != nil, "%s succeeded after cancellation", operation)
		} else {
			requireThat(t, errors.Is(err, context.Canceled), "%s returned %v after cancellation", operation, err)
		}
	})
}

func setBusNodeReady(h *Hub) {
	h.devices.mu.Lock()
	defer h.devices.mu.Unlock()
	h.devices.upOpen = map[string]bool{devicesOwner: true}
}

func TestBusOrdinaryCallRunsOnAfterCallerCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		started, ended := make(chan struct{}), make(chan string, 1)
		playManager(t, h, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != devicewire.MethodCall {
				return map[string]any{}, nil
			}
			close(started)
			select {
			case <-ctx.Done():
				ended <- "cancelled"
			case <-time.After(300 * time.Millisecond):
				ended <- "ran on"
			}
			return map[string]any{}, nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- h.callBusAsIs(ctx, assistantwire.AssistantID, devicewire.MethodCall,
				devicewire.NodeCall{MachineID: "m1", Method: "session.send", Params: json.RawMessage(`{}`)}, nil)
		}()
		receiveWithin(t, started, time.Second, "manager did not receive session.send")
		cancel()
		requireErrorIs(t, <-done, context.Canceled)
		select {
		case got := <-ended:
			requireThat(t, got == "ran on", "ordinary devices.call was %q; the manager must run on", got)
		case <-time.After(time.Second):
			t.Fatal("manager's ordinary call did not finish")
		}
	})
}

func TestBusFileCallFallsBackOnlyForOldManager(t *testing.T) {
	for _, tc := range []struct {
		name      string
		method    string
		firstErr  *rpc.Error
		wantCalls []string
		wantErr   bool
	}{
		{name: "old manager copy", method: "file.copy", firstErr: &rpc.Error{Code: bus.CodeUnknownMethod, Message: "unknown method devices.file_call"}, wantCalls: []string{devicewire.MethodFileCall, devicewire.MethodCall}},
		{name: "old manager zip", method: "file.zip", firstErr: &rpc.Error{Code: bus.CodeUnknownMethod, Message: "unknown method devices.file_call"}, wantCalls: []string{devicewire.MethodFileCall, devicewire.MethodCall}},
		{name: "other error is not retried", method: "file.copy", firstErr: &rpc.Error{Code: bus.CodeInvalidParams, Message: "bad file call", Data: json.RawMessage(`{"field":"path"}`)}, wantCalls: []string{devicewire.MethodFileCall}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newTestHub(t)
				calls := make(chan string, 2)
				playManager(t, h, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
					if method != devicewire.MethodFileCall && method != devicewire.MethodCall {
						return map[string]any{}, nil
					}
					calls <- method
					if method == devicewire.MethodFileCall {
						return nil, tc.firstErr
					}
					return map[string]any{"ok": true}, nil
				})
				setBusNodeReady(h)
				var out map[string]any
				err := (&busNode{h: h, id: "m1"}).Call(context.Background(), tc.method, map[string]any{}, &out)
				if tc.wantErr {
					var got *rpc.Error
					if !errors.As(err, &got) || got.Code != tc.firstErr.Code || got.Message != tc.firstErr.Message || string(got.Data) != string(tc.firstErr.Data) {
						t.Fatalf("Call error = %#v (%v), want %#v", got, err, tc.firstErr)
					}
				} else {
					requireThat(t, err == nil && out["ok"] == true, "Call result = %#v, %v", out, err)
				}
				if len(calls) != len(tc.wantCalls) {
					t.Fatalf("manager received %d calls, want %d", len(calls), len(tc.wantCalls))
				}
				for _, want := range tc.wantCalls {
					checkEqual(t, <-calls, want, "manager call")
				}
			})
		})
	}
}

func TestDeviceBusMethod(t *testing.T) {
	for method, want := range map[string]string{
		"file.copy":          devicewire.MethodFileCall,
		"file.zip":           devicewire.MethodFileCall,
		"file.move":          devicewire.MethodCall,
		"session.send":       devicewire.MethodCall,
		nodeproto.StopIfIdle: devicewire.MethodRetireCall,
	} {
		checkEqual(t, deviceBusMethod(method).Name, want, "response")
	}
}

// Cancel an admitted session read at the manager (#18578).
func TestBusReadCallCancelPropagatesToManager(t *testing.T) {
	checkBusCancellation(t, devicewire.MethodReadCall, "session.items", `{"session_id":"s1"}`, false)
}

// An older manager explicitly refuses the read lane before legacy fallback.
func TestBusReadCallFallsBackForOldManager(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		calls := make(chan string, 2)
		playManager(t, h, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method != devicewire.MethodReadCall && method != devicewire.MethodCall {
				return map[string]any{}, nil
			}
			calls <- method
			if method == devicewire.MethodReadCall {
				return nil, &rpc.Error{Code: bus.CodeUnknownMethod, Message: "unknown method devices.read_call"}
			}
			return map[string]any{"items": []any{}}, nil
		})
		setBusNodeReady(h)

		var out map[string]any
		requireNoError(t, (&busNode{h: h, id: "m1"}).Call(context.Background(), "git.status", map[string]any{}, &out))
		requireThat(t, len(calls) == 2 && <-calls == devicewire.MethodReadCall && <-calls == devicewire.MethodCall, "expected devices.read_call followed by devices.call fallback on old manager")
	})
}

func TestBusRetirementCancelReachesManager(t *testing.T) {
	checkBusCancellation(t, devicewire.MethodRetireCall, nodeproto.StopIfIdle, `{}`, true)
}

func TestBusRetirementNeverFallsBackForOldManager(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		calls := make(chan string, 3)
		playManager(t, h, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method != devicewire.MethodRetireCall && method != devicewire.MethodCall {
				return map[string]any{}, nil
			}
			calls <- method
			return nil, &rpc.Error{Code: bus.CodeUnknownMethod, Message: "old manager"}
		})
		setBusNodeReady(h)
		node := &busNode{h: h, id: "m1"}
		requireThat(t, node.Call(context.Background(), nodeproto.StopIfIdle, map[string]any{}, nil) != nil, "an old manager accepted guarded retirement")
		requireThat(t, len(calls) == 1 && <-calls == devicewire.MethodRetireCall, "guarded retirement fell back to an unconditional call")
	})
}

func TestBusRetirementOnlyAcceptsGuardedStop(t *testing.T) {
	handler := busMethods[assistantwire.MethodDeviceRetire]
	requireThat(t, handler != nil, "the guarded retirement route is not registered")
	for _, method := range []string{"session.stop", "session.send", "file.copy"} {
		raw, _ := json.Marshal(assistantwire.DeviceCall{Device: "m1", Method: method})
		if _, err := handler(newTestHub(t), context.Background(), &busConn{}, raw); err == nil {
			t.Fatalf("device.retire accepted %s", method)
		}
	}
}

func TestBusCallerCancelDuringDeviceWrite(t *testing.T) {
	for _, method := range []string{devicewire.MethodRetireCall, devicewire.MethodSSHProbe, devicewire.MethodCall, "cancellable"} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started, release := make(chan struct{}), make(chan struct{})
				p := rpc.New("h", writerFunc(func(b []byte) (int, error) {
					close(started)
					<-release
					return len(b), nil
				}))
				defer func() {
					p.Close(context.Canceled)
					close(release)
				}()
				p.Cancels = map[string]bool{method: method != devicewire.MethodCall}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- deviceError("m", (&busConn{peer: p}).Call(ctx, method, struct{}{}, nil)) }()
				<-started
				cancel()
				err := <-done
				requireErrorIs(t, err, context.Canceled)
				if errors.Is(err, errBusDropped) || errors.Is(err, errBusOffline) || errors.Is(err, rpc.ErrDropped) || errors.Is(err, rpc.ErrClosed) {
					t.Fatalf("open-bus caller cancel misclassified as dropped/closed: %v", err)
				}
			})
		})
	}
}
