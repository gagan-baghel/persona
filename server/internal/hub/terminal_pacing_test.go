package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

type terminalPacingCall struct {
	method string
	params json.RawMessage
}

type terminalPacingPipe struct {
	hub   *Hub
	node  *rpc.Peer
	calls chan terminalPacingCall
}

func newTerminalPacingPipe(t *testing.T, supportsPacing bool) *terminalPacingPipe {
	t.Helper()
	return newTerminalPacingPipeWithHandler(t, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "terminal.watch":
			// The old node decodes only its original fields and skips unfamiliar additions.
			var watch struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(params, &watch); err != nil || watch.SessionID != "s1" {
				return nil, fmt.Errorf("invalid watch parameters %s", params)
			}
			reply := map[string]any{"control": false, "cols": 80, "rows": 24}
			if supportsPacing {
				reply["pacing"] = true
			}
			return reply, nil
		case "terminal.pace":
			if supportsPacing {
				return map[string]any{}, nil
			}
		case "terminal.unwatch":
			return map[string]any{}, nil
		}
		return nil, fmt.Errorf("unknown method %s", method)
	})
}

func newTerminalPacingPipeWithHandler(t *testing.T, answer rpc.Handler) *terminalPacingPipe {
	t.Helper()
	h, machine := termMachine()
	ctx, cancel := context.WithCancel(t.Context())
	toNode, hubWriter := io.Pipe()
	toHub, nodeWriter := io.Pipe()
	hubPeer, nodePeer := rpc.New("h", hubWriter), rpc.New("n", nodeWriter)
	machine.swapPeerForTest(hubPeer)
	pipe := &terminalPacingPipe{hub: h, node: nodePeer, calls: make(chan terminalPacingCall, 16)}
	hubPeer.OnEvent = machine.onEvent
	nodePeer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		pipe.calls <- terminalPacingCall{method: method, params: params}
		return answer(ctx, method, params)
	}
	hubDone, nodeDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(hubDone); _ = hubPeer.Serve(ctx, toHub) }()
	go func() { defer close(nodeDone); _ = nodePeer.Serve(ctx, toNode) }()
	t.Cleanup(func() {
		cancel()
		_ = hubWriter.Close()
		_ = nodeWriter.Close()
		<-hubDone
		<-nodeDone
	})
	return pipe
}

func (p *terminalPacingPipe) subscribe(t *testing.T, c *client, pace any, epoch string, after int) {
	t.Helper()
	msg := map[string]any{"type": "terminal_subscribe", "machine_id": "m1", "session_id": "s1", "epoch": epoch, "after_seq": after}
	if pace != nil {
		msg["pace"] = pace
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	p.hub.onClientMessage(t.Context(), c, raw)
	synctest.Wait()
}

func (p *terminalPacingPipe) wantCall(t *testing.T, method, pace string) {
	t.Helper()
	select {
	case call := <-p.calls:
		var params struct {
			SessionID string  `json:"session_id"`
			Pace      *string `json:"pace"`
		}
		if err := json.Unmarshal(call.params, &params); err != nil {
			t.Fatal(err)
		}
		if call.method != method || params.SessionID != "s1" ||
			(pace == "" && params.Pace != nil) || (pace != "" && (params.Pace == nil || *params.Pace != pace)) {
			t.Fatalf("node received %s %s, want %s for s1 with pace %q", call.method, call.params, method, pace)
		}
	default:
		t.Fatalf("node received no call, want %s with pace %q", method, pace)
	}
}

func (p *terminalPacingPipe) wantNoCalls(t *testing.T) {
	t.Helper()
	select {
	case call := <-p.calls:
		t.Fatalf("unexpected node call %s %s", call.method, call.params)
	default:
	}
}

func (p *terminalPacingPipe) frame(t *testing.T, seq int, full bool) {
	t.Helper()
	if err := p.node.Notify("terminal.frame", map[string]any{
		"session_id": "s1", "epoch": "e1", "seq": seq, "full": full, "cols": 80, "rows": 24, "data": "eA==",
	}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func wantTerminalPacingFrame(t *testing.T, c *client, seq int, full bool) {
	t.Helper()
	select {
	case b := <-c.out:
		var got termPush
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.Type != "terminal" || got.Epoch != "e1" || got.Seq != seq || got.Full != full || got.Data != "eA==" {
			t.Fatalf("got terminal message %s, want e1/%d (full=%t)", b, seq, full)
		}
	default:
		t.Fatalf("no terminal frame, want e1/%d", seq)
	}
}

func TestTerminalSubscribePaceDefaultsToLegacyCadence(t *testing.T) {
	for _, tc := range []struct {
		name string
		pace any
	}{
		{"omitted", nil},
		{"unknown", "future_profile"},
		{"malformed", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newTerminalPacingPipe(t, true)
				app := &client{role: roleFull, out: make(chan []byte, 4)}
				p.subscribe(t, app, tc.pace, "", 0)
				p.wantCall(t, "terminal.watch", "")
				p.frame(t, 1, true)
				wantTerminalPacingFrame(t, app, 1, true)
				p.wantNoCalls(t)
			})
		})
	}
}

func TestTerminalPacingWithLegacyNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTerminalPacingPipe(t, false)
		remote := &client{role: roleFull, out: make(chan []byte, 4)}
		local := &client{role: roleFull, out: make(chan []byte, 4)}
		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantCall(t, "terminal.watch", "desktop_remote")
		p.frame(t, 1, true)
		wantTerminalPacingFrame(t, remote, 1, true)
		p.subscribe(t, local, "desktop_local", "e1", 1)
		p.wantNoCalls(t)
		p.frame(t, 2, false)
		wantTerminalPacingFrame(t, remote, 2, false)
		wantTerminalPacingFrame(t, local, 2, false)
	})
}

func TestTerminalRelaySelectsFastestActivePace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTerminalPacingPipe(t, true)
		mobile := &client{role: roleFull, out: make(chan []byte, 1)}
		remote := &client{role: roleFull, out: make(chan []byte, 4)}
		local := &client{role: roleFull, out: make(chan []byte, 4)}
		p.subscribe(t, mobile, "mobile", "", 0)
		p.wantCall(t, "terminal.watch", "mobile")
		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.subscribe(t, local, "desktop_local", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_local")
		p.hub.terminalDrop(local)
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.hub.terminalUnsubscribe(remote, "m1", "s1")
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "mobile")
		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_remote")

		// Deliberately leave the phone's one-slot transport queue full. It cannot hold back the desktop.
		p.frame(t, 1, true)
		p.frame(t, 2, false)
		wantTerminalPacingFrame(t, remote, 1, true)
		wantTerminalPacingFrame(t, remote, 2, false)
		if !mobile.dropped.Load() {
			t.Fatal("full mobile transport queue was kept alive after it missed a diff")
		}
		p.hub.terminalDrop(mobile)
		synctest.Wait()
		p.wantNoCalls(t)
	})
}

func TestTerminalPaceChangeKeepsEpochAndResumesAfterSequence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTerminalPacingPipe(t, true)
		mobile := &client{role: roleFull, out: make(chan []byte, 8)}
		before := &client{role: roleFull, out: make(chan []byte, 8)}
		after := &client{role: roleFull, out: make(chan []byte, 8)}
		p.subscribe(t, mobile, "mobile", "", 0)
		p.wantCall(t, "terminal.watch", "mobile")
		p.subscribe(t, before, "desktop_local", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_local")
		p.frame(t, 1, true)
		p.frame(t, 2, false)
		wantTerminalPacingFrame(t, before, 1, true)
		wantTerminalPacingFrame(t, before, 2, false)
		p.hub.terminalDrop(before)
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "mobile")

		p.frame(t, 3, false)
		p.subscribe(t, after, "desktop_local", "e1", 2)
		p.wantCall(t, "terminal.pace", "desktop_local")
		p.frame(t, 4, false)
		wantTerminalPacingFrame(t, after, 3, false)
		wantTerminalPacingFrame(t, after, 4, false)
		if len(after.out) != 0 || len(before.out) != 0 {
			t.Fatal("resumed desktop received extra frames")
		}
		for seq := 1; seq <= 4; seq++ {
			wantTerminalPacingFrame(t, mobile, seq, seq == 1)
		}
		p.wantNoCalls(t)
	})
}

func TestTerminalMobileAndOmittedPaceShareCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTerminalPacingPipe(t, true)
		legacy := &client{role: roleFull, out: make(chan []byte, 4)}
		mobile := &client{role: roleFull, out: make(chan []byte, 4)}
		remote := &client{role: roleFull, out: make(chan []byte, 4)}
		p.subscribe(t, legacy, nil, "", 0)
		p.wantCall(t, "terminal.watch", "")
		p.subscribe(t, mobile, "mobile", "", 0)
		p.wantNoCalls(t)
		p.hub.terminalUnsubscribe(mobile, "m1", "s1")
		synctest.Wait()
		p.wantNoCalls(t)

		p.subscribe(t, mobile, "mobile", "", 0)
		p.hub.terminalUnsubscribe(legacy, "m1", "s1")
		synctest.Wait()
		p.wantNoCalls(t)
		p.subscribe(t, legacy, nil, "", 0)
		p.hub.terminalDrop(mobile)
		synctest.Wait()
		p.wantNoCalls(t)

		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.hub.terminalUnsubscribe(remote, "m1", "s1")
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "")
		p.wantNoCalls(t)
	})
}

func TestTerminalControlNotRepeatedWhilePaceSyncs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		watchReply := make(chan struct{})
		paceReply := make(chan struct{})
		p := newTerminalPacingPipeWithHandler(t, func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
			switch method {
			case "terminal.watch":
				select {
				case <-watchReply:
					return map[string]any{"control": true, "pacing": true}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "terminal.pace":
				select {
				case <-paceReply:
					return map[string]any{}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return nil, fmt.Errorf("unexpected method %s", method)
		})
		driver := &client{role: roleFull, out: make(chan []byte, 8)}
		remote := &client{role: roleFull, out: make(chan []byte, 4)}
		local := &client{role: roleFull, out: make(chan []byte, 4)}
		p.hub.terminalSubscribe(t.Context(), driver, "m1", "s1", "", 0, &termCtl{80, 24}, false)
		synctest.Wait()
		p.wantCall(t, "terminal.watch", "")
		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantNoCalls(t)
		close(watchReply)
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.hub.terminalSubscribeFit(t.Context(), local, "m1", "s1", "", 0, nil, false, false, devicewire.TerminalPaceDesktopLocal)
		close(paceReply)
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "desktop_local")
		p.wantNoCalls(t)
		if got := controlStates(driver); !slices.Equal(got, []string{"active"}) {
			t.Fatalf("terminal control states = %v, want one active", got)
		}
	})
}

func TestTerminalControlHandoffAfterPaceError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failPace := true
		p := newTerminalPacingPipeWithHandler(t, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			switch method {
			case "terminal.watch":
				return map[string]any{"control": true, "pacing": true}, nil
			case "terminal.pace":
				if failPace {
					return nil, fmt.Errorf("pace update failed")
				}
				return map[string]any{}, nil
			}
			return nil, fmt.Errorf("unexpected method %s", method)
		})
		first := &client{role: roleFull, out: make(chan []byte, 4)}
		next := &client{role: roleFull, out: make(chan []byte, 4)}
		remote := &client{role: roleFull, out: make(chan []byte, 4)}
		ctl := &termCtl{80, 24}
		p.hub.terminalSubscribe(t.Context(), first, "m1", "s1", "", 0, ctl, false)
		synctest.Wait()
		p.wantCall(t, "terminal.watch", "")
		p.subscribe(t, remote, "desktop_remote", "", 0)
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.wantNoCalls(t)

		// Taking control at the same grid reuses the watch and reconciles its unknown pace.
		failPace = false
		p.hub.terminalSubscribe(t.Context(), next, "m1", "s1", "", 0, ctl, false)
		synctest.Wait()
		p.wantCall(t, "terminal.pace", "desktop_remote")
		p.wantNoCalls(t)
		if got := controlStates(first); !slices.Equal(got, []string{"active", "taken"}) {
			t.Fatalf("first driver's control states = %v, want active then taken", got)
		}
		if got := controlStates(next); !slices.Equal(got, []string{"active"}) {
			t.Fatalf("next driver's control states = %v, want one active", got)
		}
	})
}
