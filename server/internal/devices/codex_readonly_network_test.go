package devices

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// codex_readonly_network_v1 is optional for rolling upgrades: managers continue
// driving older nodes that omit it, while conservatively reporting false for
// pre-handshake and older nodes so permissions are never widened implicitly.
func TestCodexReadOnlyNetworkCapabilityCompatibility(t *testing.T) {
	without := proto.NodeInfo{
		Protocol:     nodeproto.Version,
		ProtocolMin:  nodeproto.MinManagerVersion,
		Capabilities: []string{nodeproto.Sessions},
	}
	if c := compatOf(without); c.Incompatible != "" {
		t.Fatalf("older node without %s rejected as %q", nodeproto.CodexReadOnlyNetwork, c.Incompatible)
	}
	if nodeHas(without, nodeproto.CodexReadOnlyNetwork) {
		t.Fatalf("node omitting %s unexpectedly reported true", nodeproto.CodexReadOnlyNetwork)
	}

	// Pre-handshake nodes (both with a version string and empty test info) stay conservative.
	for _, legacy := range []proto.NodeInfo{{Version: "v0.1"}, {}} {
		if nodeHas(legacy, nodeproto.CodexReadOnlyNetwork) {
			t.Fatalf("pre-handshake node %+v unexpectedly reported %s", legacy, nodeproto.CodexReadOnlyNetwork)
		}
	}

	with := without
	with.Capabilities = append([]string(nil), without.Capabilities...)
	with.Capabilities = append(with.Capabilities, nodeproto.CodexReadOnlyNetwork)
	if c := compatOf(with); c.Incompatible != "" {
		t.Fatalf("node announcing %s rejected as %q", nodeproto.CodexReadOnlyNetwork, c.Incompatible)
	}
	if !nodeHas(with, nodeproto.CodexReadOnlyNetwork) {
		t.Fatalf("node announcing %s reported false", nodeproto.CodexReadOnlyNetwork)
	}

	// Wire round-trip via NodeInfo JSON.
	raw, err := json.Marshal(with)
	if err != nil {
		t.Fatal(err)
	}
	var decoded proto.NodeInfo
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !nodeHas(decoded, nodeproto.CodexReadOnlyNetwork) {
		t.Fatalf("decoded NodeInfo lost %s: %+v", nodeproto.CodexReadOnlyNetwork, decoded)
	}

	// Devices.NodeAnnounced checks connection state + explicit handshake announcement.
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "box", Name: "box"})
	d.addEntry(m)

	// Disconnected machine with capability set still returns false.
	m.mu.Lock()
	m.info = with
	m.mu.Unlock()
	if d.NodeAnnounced("box", nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("disconnected machine reported NodeAnnounced true")
	}

	// Connected pre-handshake or older node returns false.
	m.mu.Lock()
	m.peer = rpc.New("h", io.Discard)
	m.info = proto.NodeInfo{Version: "v0.1"}
	m.mu.Unlock()
	if d.NodeAnnounced("box", nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("connected pre-handshake node reported NodeAnnounced true")
	}

	m.mu.Lock()
	m.info = without
	m.mu.Unlock()
	if d.NodeAnnounced("box", nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("connected older node omitting capability reported NodeAnnounced true")
	}

	// Connected node announcing codex_readonly_network_v1 returns true.
	m.mu.Lock()
	m.info = with
	m.mu.Unlock()
	if !d.NodeAnnounced("box", nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("connected announcing node reported NodeAnnounced false")
	}
}
