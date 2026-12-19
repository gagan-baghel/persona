package node

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestBundleUpdatePrepareParkCancelAndTTLExpiry(t *testing.T) {
	oldMark := markRestartHook
	var markCount int
	var markMu sync.Mutex
	markRestartHook = func() error {
		markMu.Lock()
		markCount++
		markMu.Unlock()
		return nil
	}
	t.Cleanup(func() { markRestartHook = oldMark })

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	peer, manager := rpc.New("node", a), rpc.New("manager", b)
	restarting := make(chan struct{}, 2)
	barriers := make(chan bool, 4)
	manager.OnEvent = func(event string, _ json.RawMessage) {
		if event == nodeproto.EventRestarting {
			restarting <- struct{}{}
		}
	}
	manager.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method == "state.load" {
			var p map[string]bool
			if json.Unmarshal(params, &p) == nil {
				if v, ok := p["restart_barrier"]; ok {
					barriers <- v
				}
			}
		}
		return map[string]any{}, nil
	}
	go func() { _ = peer.Serve(ctx, a) }()
	go func() { _ = manager.Serve(ctx, b) }()

	reload := &ResidentReload{}
	reload.peer(peer, func() { _ = a.Close() })

	token, err := reload.PrepareBundleUpdate(ctx, 2*time.Second, 5*time.Second)
	if err != nil || token == "" {
		t.Fatalf("PrepareBundleUpdate = (%q, %v), want non-empty token", token, err)
	}
	if !reload.BundleParked() {
		t.Fatal("expected BundleParked() == true after PrepareBundleUpdate")
	}
	markMu.Lock()
	gotMarks := markCount
	markMu.Unlock()
	if gotMarks != 1 {
		t.Fatalf("MarkRestart calls = %d, want 1", gotMarks)
	}
	select {
	case <-restarting:
	case <-ctx.Done():
		t.Fatal("manager did not receive node.restarting")
	}
	select {
	case v := <-barriers:
		if !v {
			t.Fatal("expected restart_barrier=true")
		}
	case <-ctx.Done():
		t.Fatal("manager did not receive restart_barrier=true")
	}
	if _, err := reload.enter(); err == nil {
		t.Fatal("enter() succeeded while parked for bundle update")
	}
	if err := reload.enterHeadless(); err == nil {
		t.Fatal("enterHeadless() succeeded while parked for bundle update")
	}

	// Idempotent re-prepare returns the same token without re-draining.
	again, err := reload.PrepareBundleUpdate(ctx, 2*time.Second, 5*time.Second)
	if err != nil || again != token {
		t.Fatalf("idempotent PrepareBundleUpdate = (%q, %v), want %q", again, err, token)
	}
	if reload.CancelBundlePark("wrong-token") {
		t.Fatal("CancelBundlePark accepted wrong token")
	}
	if !reload.BundleParked() {
		t.Fatal("park cleared after wrong token")
	}
	if !reload.CancelBundlePark(token) {
		t.Fatal("CancelBundlePark(token) = false, want true")
	}
	if reload.BundleParked() {
		t.Fatal("expected BundleParked() == false after cancel")
	}
	select {
	case v := <-barriers:
		if v {
			t.Fatal("expected restart_barrier=false after cancel")
		}
	case <-ctx.Done():
		t.Fatal("manager did not receive restart_barrier=false on cancel")
	}
	if leave, err := reload.enter(); err != nil {
		t.Fatalf("enter() after cancel failed: %v", err)
	} else {
		leave()
	}

	// Bounded park TTL automatically resumes and cancels the restart barrier if swap never finishes.
	ttlToken, err := reload.PrepareBundleUpdate(ctx, time.Second, 20*time.Millisecond)
	if err != nil || ttlToken == "" {
		t.Fatalf("TTL PrepareBundleUpdate = (%q, %v)", ttlToken, err)
	}
	<-restarting
	if v := <-barriers; !v {
		t.Fatal("expected restart_barrier=true on second prepare")
	}
	select {
	case v := <-barriers:
		if v {
			t.Fatal("expected restart_barrier=false after TTL expiry")
		}
	case <-ctx.Done():
		t.Fatal("park TTL did not expire and cancel barrier")
	}
	if reload.BundleParked() {
		t.Fatal("expected BundleParked() == false after TTL expiry")
	}
	if leave, err := reload.enter(); err != nil {
		t.Fatalf("enter() after TTL expiry failed: %v", err)
	} else {
		leave()
	}
}

func sendSockLine(t *testing.T, serve func(net.Conn), line string) map[string]any {
	t.Helper()
	sConn, cConn := net.Pipe()
	defer cConn.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(sConn)
	}()
	if _, err := cConn.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	respLine, err := bufio.NewReader(cConn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	_ = cConn.Close()
	<-done
	var out map[string]any
	if err := json.Unmarshal(respLine, &out); err != nil {
		t.Fatalf("unmarshal %q: %v", respLine, err)
	}
	return out
}

func TestBundleUpdateCommitExitOverActiveAndStandbySockets(t *testing.T) {
	oldMark := markRestartHook
	markRestartHook = func() error { return nil }
	t.Cleanup(func() { markRestartHook = oldMark })

	reload := &ResidentReload{}
	exitCh := make(chan struct{}, 2)
	reload.SetBundleExit(func() { exitCh <- struct{}{} })

	n := assistantNode(t)
	n.Program = nodeproto.ProgramPersonaNode
	n.Version = "1.2.3"
	n.SetResidentReload(reload)

	t.Run("active-node-socket", func(t *testing.T) {
		ping := sendSockLine(t, func(c net.Conn) { n.serveSock(t.Context(), c) }, `{"kind":"ping"}`)
		if ping["pid"] != float64(os.Getpid()) {
			t.Fatalf("ping pid = %v, want %d", ping["pid"], os.Getpid())
		}
		prep := sendSockLine(t, func(c net.Conn) { n.serveSock(t.Context(), c) }, `{"kind":"bundle_update.prepare","input":{"handoff_grace_seconds":1,"park_ttl_seconds":5}}`)
		if prep["ok"] != true || prep["parked"] != true {
			t.Fatalf("prepare resp = %#v", prep)
		}
		token, _ := prep["token"].(string)
		if token == "" {
			t.Fatalf("missing park token in %#v", prep)
		}

		bad := sendSockLine(t, func(c net.Conn) { n.serveSock(t.Context(), c) }, `{"kind":"bundle_update.commit_exit","input":{"token":"wrong"}}`)
		if bad["ok"] != false {
			t.Fatalf("mismatched token commit_exit = %#v, want ok=false", bad)
		}

		exitResp := sendSockLine(t, func(c net.Conn) { n.serveSock(t.Context(), c) }, `{"kind":"bundle_update.commit_exit","input":{"token":"`+token+`"}}`)
		if exitResp["ok"] != true || exitResp["exiting"] != true {
			t.Fatalf("commit_exit resp = %#v", exitResp)
		}
		select {
		case <-exitCh:
		case <-time.After(time.Second):
			t.Fatal("bundleExit callback did not fire after commit_exit")
		}
		reload.Resume()
	})

	t.Run("standby-socket-and-busy-refusal", func(t *testing.T) {
		sb := newStandby(nil, t.Logf)
		sb.reload = reload

		ping := sendSockLine(t, func(c net.Conn) { sb.serve(t.Context(), c) }, `{"kind":"ping"}`)
		if ping["pid"] != float64(os.Getpid()) || ping["standby"] != true {
			t.Fatalf("standby ping = %#v", ping)
		}
		prep := sendSockLine(t, func(c net.Conn) { sb.serve(t.Context(), c) }, `{"kind":"bundle_update.prepare","input":{"park_ttl_seconds":5}}`)
		if prep["ok"] != true {
			t.Fatalf("standby prepare = %#v", prep)
		}
		token, _ := prep["token"].(string)
		cancelResp := sendSockLine(t, func(c net.Conn) { sb.serve(t.Context(), c) }, `{"kind":"bundle_update.cancel","input":{"token":"`+token+`"}}`)
		if cancelResp["ok"] != true || cancelResp["canceled"] != true {
			t.Fatalf("standby cancel = %#v", cancelResp)
		}

		// Busy assistant refuses unparked commit_exit.
		busyProc := &assistantProc{id: "busy-bundle-check", agent: "claude", busy: true, exited: make(chan struct{})}
		liveAssistants.Store(busyProc, struct{}{})
		defer liveAssistants.Delete(busyProc)

		refused := sendSockLine(t, func(c net.Conn) { sb.serve(t.Context(), c) }, `{"kind":"bundle_update.commit_exit"}`)
		if refused["ok"] != false {
			t.Fatalf("unparked busy commit_exit = %#v, want ok=false", refused)
		}
	})
}

func TestBundleUpdateNodeInfoCapabilitiesAndTriggerRPC(t *testing.T) {
	home := t.TempDir()
	n := assistantNode(t)
	n.home = home
	n.dir = filepath.Join(home, ".persona")
	n.bundleOS = "darwin"
	n.exe = "/Applications/Persona Link.app/Contents/Helpers/persona-node"

	var gotBundle, gotChannel string
	n.launchBundleUpdate = func(_ context.Context, bundlePath, channel string) error {
		gotBundle, gotChannel = bundlePath, channel
		return nil
	}

	info := n.info(t.Context())
	if info.UpdateManagedBy != proto.UpdateManagedByPersonaLinkApp {
		t.Fatalf("UpdateManagedBy = %q, want %q", info.UpdateManagedBy, proto.UpdateManagedByPersonaLinkApp)
	}
	if !slices.Contains(info.Capabilities, nodeproto.MacBundleUpdate) {
		t.Fatalf("Capabilities missing %q: %v", nodeproto.MacBundleUpdate, info.Capabilities)
	}

	rawRes, err := n.handleUpdate(t.Context(), nodeproto.MethodUpdateTriggerBundle, json.RawMessage(`{"channel":"beta"}`))
	if err != nil {
		t.Fatalf("handleUpdate(trigger_bundle) error: %v", err)
	}
	res, ok := rawRes.(proto.NodeUpdateTriggerBundleResult)
	if !ok || !res.Triggered {
		t.Fatalf("trigger_bundle result = %#v", rawRes)
	}
	if gotBundle != "/Applications/Persona Link.app" || gotChannel != "beta" {
		t.Fatalf("launch args = (%q, %q), want (/Applications/Persona Link.app, beta)", gotBundle, gotChannel)
	}

	if _, err := n.handleUpdate(t.Context(), nodeproto.MethodUpdateTriggerBundle, json.RawMessage(`{"channel":"evil://payload"}`)); err == nil {
		t.Fatal("accepted invalid channel in trigger_bundle")
	}

	n.exe = "/usr/local/bin/personad"
	plainInfo := n.info(t.Context())
	if plainInfo.UpdateManagedBy != "" {
		t.Fatalf("non-bundle UpdateManagedBy = %q, want empty", plainInfo.UpdateManagedBy)
	}
	if slices.Contains(plainInfo.Capabilities, nodeproto.MacBundleUpdate) {
		t.Fatalf("non-bundle advertised %q", nodeproto.MacBundleUpdate)
	}
	if _, err := n.handleUpdate(t.Context(), nodeproto.MethodUpdateTriggerBundle, json.RawMessage(`{}`)); err == nil {
		t.Fatal("non-bundle node allowed trigger_bundle")
	}
}
