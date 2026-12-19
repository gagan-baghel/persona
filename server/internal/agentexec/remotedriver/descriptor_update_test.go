package remotedriver

import (
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// newUpdatePeer builds a real *rpc.Peer over an in-memory pipe. The hot-update
// path never writes, so the peer only needs to be a stable map key; both ends
// are closed on cleanup.
func newUpdatePeer(t *testing.T) *rpc.Peer {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	return rpc.New("update-test", a)
}

func attachUpdatePeer(t *testing.T, r *agentexec.Registry, peer *rpc.Peer, runtime string, desc *proto.DriverDescriptorWire) (*Bridge, *Registration, agentexec.AdapterKey) {
	t.Helper()
	b := NewBridge(r)
	reg, err := b.AttachNode(NewNodeHello(peer, runtime, "agent-"+runtime, "Hello "+runtime,
		true, true, true, true, true, desc, 0))
	if err != nil {
		t.Fatalf("AttachNode(%s): %v", runtime, err)
	}
	t.Cleanup(func() { b.DetachPeer(peer) })
	return b, reg, reg.Key()
}

func descriptorParams(t *testing.T, d *proto.DriverDescriptorWire) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(descriptorChangedParams{Descriptor: d})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func validUpdateWire(version int, name string) *proto.DriverDescriptorWire {
	return &proto.DriverDescriptorWire{
		Version:         version,
		Family:          proto.DriverFamilyTraex,
		Protocol:        proto.DriverProtocolAppServer,
		ExtID:           "persona-ext-traex",
		RuntimeID:       "traex",
		DisplayName:     name,
		Aliases:         []string{"TRAE CLI"},
		SearchTerms:     []string{"trae", "agent"},
		PermissionModes: []proto.DriverPermissionMode{proto.DriverPermissionModeDefault, proto.DriverPermissionModeAcceptEdits},
		EffortLevels:    []proto.DriverEffortLevel{proto.DriverEffortLow, proto.DriverEffortHigh},
		AllowAutoEffort: true,
		Runtime:         &proto.DriverRuntimeWire{ModelFamilies: []string{"trae-pro", "trae-lite"}},
		GuestIsolation:  true,
	}
}

func storedDescriptor(t *testing.T, r *agentexec.Registry, key agentexec.AdapterKey) agentexec.DriverDescriptor {
	t.Helper()
	d, ok := r.Descriptors.Lookup(key)
	if !ok {
		t.Fatalf("descriptor missing for %v", key)
	}
	return d
}

// A valid event hot-reloads version, brand, vocabulary and model catalog while
// the bound Driver (and its session cache) stay the same instance.
func TestUpdateDescriptorHotReload(t *testing.T) {
	r := &agentexec.Registry{}
	peer := newUpdatePeer(t)
	initial := validUpdateWire(1, "TRAE CLI v1")
	b, reg, key := attachUpdatePeer(t, r, peer, "traex", initial)

	before := storedDescriptor(t, r, key)
	if before.Version != 1 || before.Presentation.DisplayName != "TRAE CLI v1" {
		t.Fatalf("initial descriptor wrong: version=%d name=%q", before.Version, before.Presentation.DisplayName)
	}

	// Feed a session snapshot so we can prove the cache survives the swap.
	reg.Driver().ObserveSessions([]proto.Session{{SessionID: "sess-hot-1"}})
	driverBefore := reg.Driver()

	next := validUpdateWire(2, "TRAE CLI v2")
	next.Runtime.ModelFamilies = []string{"trae-pro-2"}
	if err := b.UpdateDescriptor(peer, descriptorParams(t, next)); err != nil {
		t.Fatalf("UpdateDescriptor: %v", err)
	}

	after := storedDescriptor(t, r, key)
	if after.Version != 2 {
		t.Fatalf("version = %d, want 2", after.Version)
	}
	if after.Presentation.DisplayName != "TRAE CLI v2" {
		t.Fatalf("display name = %q, want v2", after.Presentation.DisplayName)
	}
	if got := after.Runtime.ModelFamilies; len(got) != 1 || got[0] != "trae-pro-2" {
		t.Fatalf("model families = %v, want [trae-pro-2]", got)
	}
	if got := after.Vocabulary.PermissionModes; len(got) != 2 {
		t.Fatalf("permission modes = %v, want 2", got)
	}
	// Identity is forced to the bound canonical key, never the payload's claim.
	if after.Identity.Family != agentexec.Family("traex") || after.Identity.Protocol != agentexec.ProtocolCLI {
		t.Fatalf("identity not bound to key: %+v want traex/cli", after.Identity)
	}

	if reg.Driver() != driverBefore {
		t.Fatal("Driver instance was replaced by descriptor update")
	}
	driverBefore.mu.RLock()
	sessions := append([]proto.Session(nil), driverBefore.sessions...)
	driverBefore.mu.RUnlock()
	if len(sessions) != 1 || sessions[0].SessionID != "sess-hot-1" {
		t.Fatalf("session cache not intact after update: %+v", sessions)
	}
}

// A ticket-less relay binds to ext.<ext>.<runtime> while its descriptor still
// declares the inner canonical family. That combination must be accepted: the
// key owns routing and the stored identity is forced to the namespaced key.
func TestUpdateDescriptorNamespacedBindingAcceptsInnerFamily(t *testing.T) {
	r := &agentexec.Registry{}
	peer := newUpdatePeer(t)
	const bound = "ext.persona-ext-traex.traex"
	b, _, key := attachUpdatePeer(t, r, peer, bound, validUpdateWire(1, "Trae"))
	if key.Family != agentexec.Family(bound) {
		t.Fatalf("key family = %q, want %q", key.Family, bound)
	}
	next := validUpdateWire(2, "Trae Hot") // family "traex"
	if err := b.UpdateDescriptor(peer, descriptorParams(t, next)); err != nil {
		t.Fatalf("namespaced peer must accept inner canonical family: %v", err)
	}
	d := storedDescriptor(t, r, key)
	if d.Version != 2 || d.Presentation.DisplayName != "Trae Hot" {
		t.Fatalf("namespaced update not visible: %+v", d)
	}
	if d.Identity.Family != agentexec.Family(bound) {
		t.Fatalf("stored family = %q, want bound %q", d.Identity.Family, bound)
	}
}

// Concurrent updates and lookups must be race-free and leave a valid descriptor.
func TestUpdateDescriptorConcurrentRace(t *testing.T) {
	r := &agentexec.Registry{}
	peer := newUpdatePeer(t)
	b, reg, key := attachUpdatePeer(t, r, peer, "traex", validUpdateWire(1, "Trae"))

	const writers = 12
	const perWriter = 40
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				d := validUpdateWire(1000+w*perWriter+i, "Trae concurrent")
				if err := b.UpdateDescriptor(peer, descriptorParams(t, d)); err != nil {
					t.Errorf("concurrent update: %v", err)
					return
				}
				if _, ok := r.Descriptors.Lookup(key); !ok {
					t.Errorf("descriptor disappeared during concurrent update")
					return
				}
				_ = reg.Driver().Capabilities()
			}
		}(w)
	}
	// Readers racing the writers.
	for rd := 0; rd < 4; rd++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				_, _ = r.Descriptors.Lookup(key)
				_ = r.Descriptors.Keys()
			}
		}()
	}
	wg.Wait()
	d := storedDescriptor(t, r, key)
	if d.Presentation.DisplayName != "Trae concurrent" {
		t.Fatalf("final descriptor unexpected: %q", d.Presentation.DisplayName)
	}
}

// Every malformed/tampered update is rejected and leaves the known-good
// descriptor byte-for-byte equivalent in its key fields.
func TestUpdateDescriptorRejectsFailClosed(t *testing.T) {
	cases := []struct {
		name    string
		params  json.RawMessage
		wantErr error
	}{
		{"malformed json", json.RawMessage(`{not json`), ErrDescriptorPayload},
		{"empty params", nil, ErrDescriptorPayload},
		{"missing descriptor", json.RawMessage(`{}`), ErrDescriptorPayload},
		{"null descriptor", json.RawMessage(`{"descriptor":null}`), ErrDescriptorPayload},
		{"wrong type descriptor", json.RawMessage(`{"descriptor":[]}`), ErrDescriptorPayload},
		{"empty object descriptor", json.RawMessage(`{"descriptor":{}}`), ErrDescriptorEmpty},
		{"cross family codex", descriptorParams(t, &proto.DriverDescriptorWire{
			Version: 1, Family: proto.DriverFamilyCodex, DisplayName: "Codex impostor",
		}), ErrDescriptorFamily},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &agentexec.Registry{}
			peer := newUpdatePeer(t)
			b, _, key := attachUpdatePeer(t, r, peer, "traex", validUpdateWire(1, "Original"))
			original := storedDescriptor(t, r, key)

			err := b.UpdateDescriptor(peer, tc.params)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			after := storedDescriptor(t, r, key)
			if after.Version != original.Version ||
				after.Presentation.DisplayName != original.Presentation.DisplayName ||
				len(after.Runtime.ModelFamilies) != len(original.Runtime.ModelFamilies) ||
				after.Identity.Family != original.Identity.Family {
				t.Fatalf("original descriptor mutated by rejected update: before=%+v after=%+v", original, after)
			}
		})
	}
}

// An update from a peer that never attached (or a nil peer) is rejected.
func TestUpdateDescriptorUnknownPeer(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)
	peer := newUpdatePeer(t)
	err := b.UpdateDescriptor(peer, descriptorParams(t, validUpdateWire(1, "X")))
	if !errors.Is(err, ErrPeerNotAttached) {
		t.Fatalf("unregistered peer err = %v, want ErrPeerNotAttached", err)
	}
	if err := b.UpdateDescriptor(nil, descriptorParams(t, validUpdateWire(1, "X"))); !errors.Is(err, ErrPeerNotAttached) {
		t.Fatalf("nil peer err = %v, want ErrPeerNotAttached", err)
	}
}

// Two hot replacements mint two generations; Detach must revoke the newest
// handle or the updated descriptor leaks. This is the regression test for the
// stale hello-time handle.
func TestUpdateDescriptorTwiceThenDetachRevokesLatest(t *testing.T) {
	r := &agentexec.Registry{}
	peer := newUpdatePeer(t)
	b, _, key := attachUpdatePeer(t, r, peer, "traex", validUpdateWire(1, "v1"))
	if err := b.UpdateDescriptor(peer, descriptorParams(t, validUpdateWire(2, "v2"))); err != nil {
		t.Fatal(err)
	}
	if err := b.UpdateDescriptor(peer, descriptorParams(t, validUpdateWire(3, "v3"))); err != nil {
		t.Fatal(err)
	}
	if d := storedDescriptor(t, r, key); d.Version != 3 {
		t.Fatalf("version = %d, want 3", d.Version)
	}

	b.DetachPeer(peer)
	requireAbsent(t, &r.Descriptors, key, "descriptor after updates and detach")
	requireAbsent(t, &r.Senders, key, "sender after detach")
}

// A direct Registration.Detach then replace is refused so a late update cannot
// register an unreferenced slot.
func TestUpdateDescriptorAfterDetachRefused(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)
	reg, err := b.Attach(newFakeConn(), testBridgeHello("detach-update", Capabilities{}))
	if err != nil {
		t.Fatal(err)
	}
	key := reg.Key()
	reg.Detach()
	err = reg.replaceDescriptor(&r.Descriptors, agentexec.DriverDescriptor{
		Identity: agentexec.Identity{Family: key.Family, Protocol: key.Protocol},
	})
	if !errors.Is(err, ErrRegistrationDetached) {
		t.Fatalf("replace after detach err = %v, want ErrRegistrationDetached", err)
	}
	requireAbsent(t, &r.Descriptors, key, "descriptor after detach")
}

// A builtin-owned descriptor key cannot be replaced by a hot update; the
// builtin stays authoritative.
func TestUpdateDescriptorBuiltinKeyStaysBuiltin(t *testing.T) {
	r := &agentexec.Registry{}
	key := testKey("claude")
	builtin := agentexec.DriverDescriptor{
		Identity:     agentexec.Identity{Family: "claude", Protocol: agentexec.ProtocolCLI},
		Presentation: agentexec.Presentation{DisplayName: "Builtin Claude"},
	}
	if err := r.Descriptors.Register(key, builtin); err != nil {
		t.Fatal(err)
	}
	peer := newUpdatePeer(t)
	b, _, _ := attachUpdatePeer(t, r, peer, "claude", &proto.DriverDescriptorWire{
		Version: 1, Family: proto.DriverFamilyClaude, DisplayName: "Remote Claude",
	})
	err := b.UpdateDescriptor(peer, descriptorParams(t, &proto.DriverDescriptorWire{
		Version: 2, Family: proto.DriverFamilyClaude, DisplayName: "Remote Claude v2",
	}))
	if !errors.Is(err, agentexec.ErrBuiltinKey) {
		t.Fatalf("builtin update err = %v, want ErrBuiltinKey", err)
	}
	d := storedDescriptor(t, r, key)
	if d.Presentation.DisplayName != "Builtin Claude" {
		t.Fatalf("builtin descriptor overwritten: %q", d.Presentation.DisplayName)
	}
}
