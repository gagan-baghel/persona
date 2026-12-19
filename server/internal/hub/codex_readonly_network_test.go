package hub

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestHubAdvertisesCodexReadOnlyNetworkAndRespectsOldNodes(t *testing.T) {
	h := newTestHub(t)
	if !slices.Contains(h.features(), proto.FeatureCodexReadOnlyNetwork) {
		t.Fatalf("hub features lack %q: %v", proto.FeatureCodexReadOnlyNetwork, h.features())
	}

	m := &Machine{}
	// Unreported node must not be assumed to support networked Codex read-only turns.
	if m.announces(nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("unreported machine unexpectedly announced codex_readonly_network_v1")
	}

	// Pre-handshake node stays conservative.
	m.mu.Lock()
	m.info = proto.NodeInfo{Version: "v0.1"}
	m.mu.Unlock()
	if m.announces(nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("pre-handshake machine unexpectedly announced codex_readonly_network_v1")
	}

	// Older post-handshake node omitting the capability stays conservative.
	m.mu.Lock()
	m.info = proto.NodeInfo{Protocol: nodeproto.Version, Capabilities: []string{nodeproto.Sessions}}
	m.mu.Unlock()
	if m.announces(nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("older machine omitting capability unexpectedly announced codex_readonly_network_v1")
	}

	// Updated node explicitly announcing codex_readonly_network_v1 is recognized.
	m.mu.Lock()
	m.info.Capabilities = append(m.info.Capabilities, nodeproto.CodexReadOnlyNetwork)
	m.mu.Unlock()
	if !m.announces(nodeproto.CodexReadOnlyNetwork) {
		t.Fatal("machine announcing codex_readonly_network_v1 was not recognized")
	}
}
