package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

type terminalOutputTestRig struct {
	hub     *Hub
	machine *Machine
	watches chan devicewire.TerminalOutputWatchID
	proofs  chan devicewire.TerminalOutputCall
}

func newTerminalOutputTestRig(t *testing.T, managerSupports, nodeSupports bool) *terminalOutputTestRig {
	t.Helper()
	h, m := termMachine()
	rig := &terminalOutputTestRig{h, m, make(chan devicewire.TerminalOutputWatchID, 4), make(chan devicewire.TerminalOutputCall, 16)}
	h.byID["other"] = newMachine(h, MachineConfig{ID: "other"})
	h.devices.absorbed = map[string]string{"alias": "m1"}
	h.devices.upOpen = map[string]bool{devicesOwner: true}
	m.connectedAt, m.managed, m.connected, m.online = time.Now().UTC(), true, true, true

	ctx, cancel := context.WithCancel(t.Context())
	toManager, hubWriter := io.Pipe()
	toHub, managerWriter := io.Pipe()
	hub, manager := rpc.New("h", hubWriter), rpc.New("m", managerWriter)
	conn := &busConn{peer: hub}
	if managerSupports {
		conn.presence.Capabilities = []string{devicewire.CapabilityTerminalOutput}
	}
	h.bus.current = map[string]*busConn{devicesOwner: conn}
	m.peer = &busNode{h: h, id: m.cfg.ID, done: make(chan struct{})}

	var nonceMu sync.Mutex
	used := map[string]bool{}
	manager.OnRequest = func(_ context.Context, method string, data json.RawMessage) (any, error) {
		switch method {
		case devicewire.MethodCall:
			var call devicewire.NodeCall
			if err := json.Unmarshal(data, &call); err != nil {
				return nil, err
			}
			switch call.Method {
			case "terminal.watch":
				var params struct {
					Watch   devicewire.TerminalOutputWatchID `json:"output_watch_id"`
					Control json.RawMessage                  `json:"control"`
				}
				if err := json.Unmarshal(call.Params, &params); err != nil {
					return nil, err
				}
				rig.watches <- params.Watch
				reply := map[string]any{"control": len(params.Control) != 0}
				if nodeSupports {
					reply["local_output"] = params.Watch != ""
				}
				return reply, nil
			case "terminal.unwatch":
				return struct{}{}, nil
			}
		case devicewire.MethodTerminalOutput:
			var p devicewire.TerminalOutputCall
			if err := json.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			rig.proofs <- p
			if p.Grant == nil {
				return devicewire.TerminalOutputGranted{Admitted: true}, nil
			}
			nonceMu.Lock()
			admitted := !used[p.Grant.Nonce]
			used[p.Grant.Nonce] = true
			nonceMu.Unlock()
			return devicewire.TerminalOutputGranted{Admitted: admitted}, nil
		}
		return nil, fmt.Errorf("unexpected Manager method %s", method)
	}
	hubDone, managerDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(hubDone); _ = hub.Serve(ctx, toHub) }()
	go func() { defer close(managerDone); _ = manager.Serve(ctx, toManager) }()
	t.Cleanup(func() {
		cancel()
		_ = hubWriter.Close()
		_ = managerWriter.Close()
		<-hubDone
		<-managerDone
	})
	return rig
}

func terminalOutputCommand(t *testing.T, h *Hub, ctx context.Context, c *client, fields map[string]any) {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	h.onClientMessage(ctx, c, raw)
	synctest.Wait()
}

func terminalOutputRead[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	default:
		t.Fatal("no terminal output message")
		var zero T
		return zero
	}
}

func terminalOutputNoCalls(t *testing.T, ch <-chan devicewire.TerminalOutputCall) {
	t.Helper()
	select {
	case call := <-ch:
		t.Fatalf("unexpected terminal output call: has grant %t, has lease %t", call.Grant != nil, call.Lease != nil)
	default:
	}
}

func terminalOutputResponse(t *testing.T, c *client, want string) terminalOutputReply {
	t.Helper()
	for {
		raw := terminalOutputRead(t, c.out)
		var result terminalOutputReply
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if result.Type != "terminal_output_auth" {
			continue
		}
		if result.Status != want {
			t.Fatalf("terminal output auth status %q, want %q", result.Status, want)
		}
		return result
	}
}

func terminalOutputAuthFields(asked, local, nonce string) map[string]any {
	return map[string]any{"type": "terminal_output_auth", "machine_id": asked, "session_id": "s1",
		"local_machine_id": local, "nonce": nonce}
}

func setTerminalLocalOutputTestEnv(t *testing.T, value string) {
	t.Helper()
	const key = "PERSONA_TERMINAL_LOCAL_OUTPUT"
	t.Setenv(key, value)
	if value == "" {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTerminalOutputAdvertisementAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, flag string
		manager    bool
		node       bool
		advertise  bool
		offer      bool
	}{
		{name: "old Manager", node: true, advertise: true},
		{name: "old Node", manager: true, advertise: true, offer: true},
		{name: "disabled by zero", flag: "0", manager: true, node: true},
		{name: "disabled by false", flag: "false", manager: true, node: true},
		{name: "disabled by padded zero", flag: " 0 ", manager: true, node: true},
		{name: "disabled by padded mixed-case false", flag: " FaLsE ", manager: true, node: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTerminalLocalOutputTestEnv(t, tc.flag)
			synctest.Test(t, func(t *testing.T) {
				rig := newTerminalOutputTestRig(t, tc.manager, tc.node)
				h := rig.hub
				c := enClient()
				c.role = roleFull
				features := h.hello().Features
				for _, flag := range []string{devicewire.CapabilityTerminalOutput, featureTerminalReplay} {
					if got := slices.Contains(features, flag); got != tc.advertise {
						t.Fatalf("feature %s advertised = %t, want %t", flag, got, tc.advertise)
					}
				}
				h.terminalSubscribe(t.Context(), c, "m1", "s1", "", 0, nil, false)
				synctest.Wait()
				if offered := terminalOutputRead(t, rig.watches) != ""; offered != tc.offer {
					t.Fatalf("watch negotiated local output = %t, want %t", offered, tc.offer)
				}
				terminalOutputCommand(t, h, t.Context(), c, terminalOutputAuthFields("m1", "m1", newTerminalOutputSecret()))
				terminalOutputResponse(t, c, terminalOutputUnavailable)
				terminalOutputNoCalls(t, rig.proofs)
				h.onTerminalFrame("m1", json.RawMessage(`{"session_id":"s1","epoch":"e1","seq":1,"full":true,"cols":80,"rows":24,"data":"eA=="}`))
				wantTerminalPacingFrame(t, c, 1, true)
			})
		})
	}
}

func TestTerminalOutputAdmissionAndRenewal(t *testing.T) {
	setTerminalLocalOutputTestEnv(t, "")
	synctest.Test(t, func(t *testing.T) {
		rig := newTerminalOutputTestRig(t, true, true)
		h := rig.hub
		ctx, disconnect := context.WithCancel(t.Context())
		defer disconnect()
		c := enClient()
		c.role, c.done = roleFull, ctx.Done()
		h.terminalSubscribe(ctx, c, "alias", "s1", "", 0, nil, false)
		synctest.Wait()
		watch := terminalOutputRead(t, rig.watches)
		nonce := newTerminalOutputSecret()
		for _, ids := range [][2]string{{"alias", "other"}, {"m1", "m1"}, {"alias", "unknown"}} {
			terminalOutputCommand(t, h, ctx, c, terminalOutputAuthFields(ids[0], ids[1], nonce))
			terminalOutputResponse(t, c, terminalOutputUnavailable)
			terminalOutputNoCalls(t, rig.proofs)
		}
		answer := enClient()
		answer.role = roleAnswer
		h.terminalSubscribe(ctx, answer, "alias", "s1", "", 0, nil, false)
		terminalOutputCommand(t, h, ctx, answer, terminalOutputAuthFields("alias", "m1", nonce))
		terminalOutputResponse(t, answer, terminalOutputUnavailable)
		terminalOutputNoCalls(t, rig.proofs)

		command := terminalOutputAuthFields("alias", "m1", nonce)
		terminalOutputCommand(t, h, ctx, c, command)
		got := terminalOutputResponse(t, c, terminalOutputAdmitted)
		operation := terminalOutputRead(t, rig.proofs)
		grant := operation.Grant
		if grant == nil || grant.MachineID != "m1" || grant.SessionID != "s1" || grant.WatchID != watch ||
			grant.Nonce != nonce || !operation.ConnectedAt.Equal(rig.machine.connectedAt) {
			t.Fatal("grant did not use the canonical machine, acknowledged watch, nonce and pinned generation")
		}
		if got.MachineID != "alias" || got.CanonicalMachineID != "m1" || got.Nonce != nonce ||
			got.Commitment != terminalOutputCommitment(grant.Proof) || got.Commitment == grant.Proof ||
			got.LeaseMS != 15000 || got.RenewalMS != 5000 {
			t.Fatal("commitment response did not match the scoped proof and lease")
		}
		terminalOutputCommand(t, h, ctx, c, command)
		terminalOutputResponse(t, c, terminalOutputUnavailable)
		terminalOutputNoCalls(t, rig.proofs)

		time.Sleep(5*time.Second - time.Nanosecond) // sleep-ok: virtual synctest time stops just before the first renewal
		synctest.Wait()
		terminalOutputNoCalls(t, rig.proofs)
		time.Sleep(time.Nanosecond) // sleep-ok: virtual synctest time reaches the first renewal
		synctest.Wait()
		wantTerminalOutputLease(t, rig, grant, false)
		disconnect()
		synctest.Wait()
		wantTerminalOutputLease(t, rig, grant, true)
	})
}

func wantTerminalOutputLease(t *testing.T, rig *terminalOutputTestRig, grant *devicewire.TerminalOutputGrant, revoke bool) {
	t.Helper()
	call := terminalOutputRead(t, rig.proofs)
	want := devicewire.TerminalOutputLeaseUpdate{MachineID: grant.MachineID, SessionID: grant.SessionID,
		WatchID: grant.WatchID, Nonce: grant.Nonce, Proof: grant.Proof, Revoke: revoke}
	if call.Grant != nil || call.Lease == nil || *call.Lease != want {
		t.Fatalf("terminal output did not issue the matching lease operation (revoke=%t)", revoke)
	}
}

func TestTerminalOutputRevocation(t *testing.T) {
	t.Setenv("PERSONA_TERMINAL_LOCAL_OUTPUT", "1")
	for _, reason := range []string{"unsubscribe", "watch replacement", "permission expiry", "shutdown", "new generation"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTerminalOutputTestRig(t, true, true)
				h := rig.hub
				c := enClient()
				c.role = roleFull
				if reason == "permission expiry" {
					c.expiresAt = time.Now().Add(2 * time.Second)
				}
				asked := "m1"
				if reason == "unsubscribe" {
					asked = "alias"
				}
				h.terminalSubscribe(t.Context(), c, asked, "s1", "", 0, nil, false)
				synctest.Wait()
				first := terminalOutputRead(t, rig.watches)
				nonce := newTerminalOutputSecret()
				command := terminalOutputAuthFields(asked, "m1", nonce)
				terminalOutputCommand(t, h, t.Context(), c, command)
				terminalOutputResponse(t, c, terminalOutputAdmitted)
				grant := terminalOutputRead(t, rig.proofs).Grant
				if grant == nil {
					t.Fatal("no initial grant")
				}
				switch reason {
				case "unsubscribe":
					h.devices.mu.Lock()
					delete(h.devices.absorbed, asked)
					h.devices.mu.Unlock()
					h.terminalUnsubscribe(c, asked, "s1")
				case "watch replacement":
					h.terminalSubscribe(t.Context(), c, "m1", "s1", "", 0, &termCtl{80, 24}, false)
					synctest.Wait()
					if replacement := terminalOutputRead(t, rig.watches); replacement == "" || replacement == first {
						t.Fatal("replacement watch did not change the watch binding")
					}
				case "permission expiry":
					time.Sleep(2 * time.Second) // sleep-ok: virtual synctest time reaches the permission deadline
				case "shutdown":
					h.stopAllTerminalOutputs(t.Context())
				case "new generation":
					rig.machine.mu.Lock()
					rig.machine.connectedAt = rig.machine.connectedAt.Add(time.Second)
					rig.machine.mu.Unlock()
					h.terminalsEnded("m1", "connection replaced")
				}
				synctest.Wait()
				wantTerminalOutputLease(t, rig, grant, true)
				if reason == "watch replacement" {
					terminalOutputCommand(t, h, t.Context(), c, command)
					terminalOutputRead(t, rig.proofs)
					terminalOutputResponse(t, c, terminalOutputUnavailable)
				}
				time.Sleep(15 * time.Second) // sleep-ok: virtual synctest time covers the full lease window
				synctest.Wait()
				terminalOutputNoCalls(t, rig.proofs)
			})
		})
	}
}
