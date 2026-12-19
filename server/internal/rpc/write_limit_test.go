package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type writeRejectRecord struct {
	kind, op    string
	size, limit int
}

type rejectionLog struct {
	sync.Mutex
	records []writeRejectRecord
}

func (l *rejectionLog) record(kind, op string, size, limit int) {
	l.Lock()
	defer l.Unlock()
	l.records = append(l.records, writeRejectRecord{kind, op, size, limit})
}

func (l *rejectionLog) snapshot() []writeRejectRecord {
	l.Lock()
	defer l.Unlock()
	return slices.Clone(l.records)
}

func TestPeerWriteLimitExactBoundary(t *testing.T) {
	const secret = "SECRET_PAYLOAD_MARKER_DO_NOT_LEAK"
	type params struct {
		Secret string `json:"secret"`
		Pad    string `json:"pad"`
	}
	payload := func(fill string) (params, []byte) {
		v := params{secret, strings.Repeat(fill, 128)}
		raw, err := json.Marshal(v)
		requireOK(t, err)
		return v, raw
	}
	checkRejection := func(t *testing.T, err error, log *rejectionLog, want writeRejectRecord) {
		t.Helper()
		requireErrorIs(t, err, ErrMessageTooLarge)
		require(t, !strings.Contains(err.Error(), secret), "error disclosed payload: %v", err)
		require(t, slices.Equal(log.snapshot(), []writeRejectRecord{want}), "rejections %v, want %v", log.snapshot(), want)
	}
	t.Run("requests", func(t *testing.T) {
		_, raw := payload("x")
		line, err := oldCall("h1", "devices.call", json.RawMessage(raw))
		requireOK(t, err)
		for _, mode := range []string{"value", "appended", "marshaled"} {
			for _, budget := range []int{len(line), len(line) - 1} {
				t.Run(fmt.Sprintf("%s/%d", mode, budget), func(t *testing.T) {
					var wire bytes.Buffer
					var log rejectionLog
					w := &lineCatcher{}
					p := New("h", io.MultiWriter(&wire, w))
					w.p, p.WriteLimit, p.OnWriteRejected = p, budget, log.record
					var arg any = json.RawMessage(raw)
					appendedOnWire := false
					switch mode {
					case "marshaled":
						arg = Marshaled(raw)
					case "appended":
						arg = Appended{len(raw), func(b []byte) []byte { appendedOnWire = true; return append(b, raw...) }}
					}
					err := p.Call(t.Context(), "devices.call", arg, nil)
					if budget == len(line) {
						requireErrorIs(t, err, ErrDropped)
						require(t, bytes.Equal(w.line, line), "wire %q, want %q", w.line, line)
						requireEqual(t, len(log.snapshot()), 0)
						return
					}
					checkRejection(t, err, &log, writeRejectRecord{"request", "devices.call", len(line), budget})
					require(t, len(w.line) == 0 && wire.Len() == 0, "oversized request reached the wire")
					require(t, !appendedOnWire && !ready(p.Done()), "oversized request encoded or closed the peer")
					require(t, strings.Contains(err.Error(), "devices.call") && strings.Contains(err.Error(), strconv.Itoa(len(line))), "missing operation or size: %v", err)
				})
			}
		}
	})
	t.Run("events", func(t *testing.T) {
		v, raw := payload("y")
		line, err := oldNotify("fleet.sessions", json.RawMessage(raw))
		requireOK(t, err)
		for mode, arg := range map[string]any{"marshaled": Marshaled(raw), "raw": json.RawMessage(raw), "struct": v} {
			t.Run(mode, func(t *testing.T) {
				var wire bytes.Buffer
				var log rejectionLog
				p := New("s", &wire)
				p.WriteLimit, p.OnWriteRejected = len(line)-1, log.record
				checkRejection(t, p.Notify("fleet.sessions", arg), &log, writeRejectRecord{"event", "fleet.sessions", len(line), p.WriteLimit})
				requireEqual(t, wire.Len(), 0)
				p.WriteLimit = len(line)
				requireOK(t, p.Notify("fleet.sessions", arg))
				require(t, bytes.Equal(wire.Bytes(), line), "wire %q, want %q", wire.Bytes(), line)
			})
		}
	})
	t.Run("oversized reply returns bounded error and keeps peer alive", func(t *testing.T) {
		const limit = 256
		var log rejectionLog
		client, _ := pipePair(t, "c", "s", func(client, server *Peer) {
			client.ReadLimit, client.WriteLimit = limit, limit
			server.ReadLimit, server.WriteLimit, server.OnWriteRejected = limit, limit, log.record
			server.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
				switch method {
				case "big.result":
					return map[string]string{"secret": secret, "pad": strings.Repeat("z", limit)}, nil
				case "big.error":
					return nil, fmt.Errorf("%s %s", secret, strings.Repeat("e", limit))
				default:
					return map[string]bool{"ok": true}, nil
				}
			}
		})
		ctx := testTimeout(t, 5*time.Second)
		for _, method := range []string{"big.result", "big.error"} {
			err := client.Call(ctx, method, nil, nil)
			var re *Error
			require(t, errors.As(err, &re), "%s: got %T %v, want *rpc.Error", method, err, err)
			require(t, !(!strings.Contains(re.Message, method) || !strings.Contains(re.Message, "bytes") || strings.Contains(re.Message, secret)), "%s: unexpected error reply %q", method, re.Message)
		}

		// Subsequent normal call must still succeed on the exact same connection.
		var out struct {
			OK bool `json:"ok"`
		}
		if err := client.Call(ctx, "ping", nil, &out); err != nil || !out.OK {
			t.Fatalf("ping after oversized replies failed: out=%+v err=%v", out, err)
		}

		got := log.snapshot()
		require(t, !(len(got) != 2 || got[0].kind != "reply" || got[0].op != "big.result" || got[0].size <= limit ||
			got[1].kind != "reply" || got[1].op != "big.error" || got[1].size <= limit), "unexpected rejection records: %+v", got)
	})

	t.Run("unrepresentable error reply closes peer", func(t *testing.T) {
		var wire bytes.Buffer
		p := New("h", &wire)
		p.WriteLimit = 16
		p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
			return strings.Repeat("x", 64), nil
		}
		p.handle(context.Background(), message{ID: "r1", Method: "tiny"})
		require(t, ready(p.Done()), "unrepresentable error reply must close peer")
	})

	t.Run("Limits.FrameBytes still takes precedence over WriteLimit", func(t *testing.T) {
		var wire bytes.Buffer
		p := New("h", &wire)
		p.WriteLimit = 1024
		p.Limits.FrameBytes = 128
		p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
			return strings.Repeat("x", 256), nil
		}
		p.handle(context.Background(), message{ID: "r1", Method: "large"})
		var reply message
		requireOK(t, json.NewDecoder(bufio.NewReader(&wire)).Decode(&reply))
		if reply.Error == nil || reply.Error.Message != errFrameBudget.Error() {
			t.Fatalf("reply error = %+v, want %q", reply.Error, errFrameBudget.Error())
		}
	})
}

// Rejecting an oversized Marshaled event must not allocate the envelope line.
func TestPeerWriteLimitMarshaledEventAvoidsEnvelopeAlloc(t *testing.T) {
	raw := Marshaled(`{"pad":"` + strings.Repeat("a", 256<<10) + `"}`)
	p := New("s", io.Discard)
	p.WriteLimit = 64 << 10
	allocs := testing.AllocsPerRun(20, func() {
		if err := p.Notify("fleet.sessions", raw); !errors.Is(err, ErrMessageTooLarge) {
			t.Fatalf("got %v, want ErrMessageTooLarge", err)
		}
	})
	require(t, allocs <= 4, "rejected oversized Marshaled Notify allocated %.0f times, want <= 4 (no envelope allocation)", allocs)
}

func TestRuntimeRequestBudget(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := New("h", io.Discard)
	p.Limits = Limits{FrameBytes: 1024, ConcurrentRequests: 2}
	var entered atomic.Int32
	p.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
		entered.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	frames := `{"id":"1","method":"wait"}` + "\n" + `{"id":"2","method":"wait"}` + "\n" + `{"id":"3","method":"wait"}` + "\n"
	if err := p.Serve(ctx, strings.NewReader(frames)); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatal(err)
	}
	require(t, entered.Load() <= 2, "unbounded handler creation")
}
func TestRuntimeFrameAndPendingBudgets(t *testing.T) {
	p := New("h", io.Discard)
	p.Limits = Limits{FrameBytes: 64, PendingCalls: 1}
	require(t, p.Notify("large", strings.Repeat("x", 65)) != nil, "oversized outgoing frame accepted")
	p.pending["already"] = pendingCall{reply: make(chan message, 1), method: "held"}
	ctx := testTimeout(t, time.Second)
	if err := p.Call(ctx, "next", nil, nil); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatal(err)
	}
	require(t, p.Serve(ctx, strings.NewReader(strings.Repeat("x", 65))) != nil, "oversized incoming frame accepted")
}

func TestRuntimeClosureCancelsAcceptedWork(t *testing.T) {
	for _, budgetViolation := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit-close", true: "request-budget"}[budgetViolation], func(t *testing.T) {
			p := New("h", io.Discard)
			p.Limits = Limits{ConcurrentRequests: 1}
			entered := make(chan context.Context, 1)
			finished := make(chan struct{})
			p.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
				entered <- ConnContext(ctx)
				<-ctx.Done()
				close(finished)
				return nil, ctx.Err()
			}
			reader, writer := io.Pipe()
			defer reader.Close()
			defer writer.Close()
			served := async(func() error { return p.Serve(context.Background(), reader) })
			io.WriteString(writer, "{\"id\":\"1\",\"method\":\"wait\"}\n")
			var conn context.Context
			select {
			case conn = <-entered:
			case <-time.After(time.Second):
				t.Fatal("request did not enter")
			}
			if budgetViolation {
				io.WriteString(writer, "{\"id\":\"2\",\"method\":\"wait\"}\n")
			} else {
				p.Close(ErrClosed)
			}
			receiveWithin(t, finished, time.Second, "closure retained the accepted handler")
			require(t, conn.Err() != nil, "connection-scoped work remained alive")
			writer.Close()
			receiveWithin(t, served, time.Second, "Serve did not finish")
		})
	}
}

func TestRuntimeOversizedResponseReturnsError(t *testing.T) {
	var wire bytes.Buffer
	p := New("h", &wire)
	p.Limits = Limits{FrameBytes: 256}
	p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
		return strings.Repeat("x", 1024), nil
	}
	p.handle(context.Background(), message{ID: "request", Method: "large"})
	var reply message
	requireOK(t, json.NewDecoder(bufio.NewReader(&wire)).Decode(&reply))
	require(t, reply.ID == "request" && reply.Error != nil && strings.Contains(reply.Error.Message, "budget"), "missing bounded failure reply: %+v", reply)
	p.Limits.FrameBytes = 16
	p.handle(context.Background(), message{ID: "request", Method: "large"})
	require(t, ready(p.Done()), "unrepresentable error reply must close the peer")
}
