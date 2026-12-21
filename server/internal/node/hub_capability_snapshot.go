package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// hubCapabilitySnapshotFile is the node-local cache of the hub feature snapshot
// last confirmed by node.configure (the alias HUP boundary, #23568).
//
// Why it exists: a SIGHUP/deploy hot restart replaces the resident node process
// (cmd/persona-link nodeswitch / nodecmd handover exec). The fresh Node starts
// with hubPersonaContracts=false and Serve writes the shared mcp.json at startup
// (writeClaudeConfig) BEFORE the new hub handshake arrives; without a seed that
// startup write briefly downgraded the previously confirmed single-namespace
// file back to the dual canonical-plus-pre-rename registration. The cache lets the new
// process reuse the confirmed snapshot for that startup write, so the shared
// mcp.json never flashes a dual entry during a HUP restart.
//
// The file is only a startup seed: the first node.configure always overwrites
// it with the live snapshot (including an empty feature list for an old hub),
// so a hub downgrade still restores the dual registration at handshake time.
// A missing, unreadable or corrupt file fails safe to the legacy dual policy,
// exactly like the zero-value atomic did before this cache existed. It is a
// regenerable node cache (never user state, never backed up as runtime data).
const hubCapabilitySnapshotFile = "hub-capabilities.json"

// hubCapabilitySnapshot is the on-disk seed. The fields are intentionally small
// and versioned by the file name; unknown future fields are ignored by JSON.
type hubCapabilitySnapshot struct {
	PersonaContracts bool      `json:"persona_contracts"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func hubCapabilitySnapshotPath(dir string) string {
	return filepath.Join(dir, hubCapabilitySnapshotFile)
}

// loadHubPersonaContracts reads the persisted seed. A relative or empty dir is
// a test-only fixture without a shared node directory and yields false.
func loadHubPersonaContracts(dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return false
	}
	raw, err := os.ReadFile(hubCapabilitySnapshotPath(dir))
	if err != nil {
		return false
	}
	var snap hubCapabilitySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return false
	}
	return snap.PersonaContracts
}

// seedHubPersonaContracts initializes the connection-local capability atomic
// from the persisted snapshot before Serve's startup config write.
func (n *Node) seedHubPersonaContracts() {
	n.hubPersonaContracts.Store(loadHubPersonaContracts(n.dir))
}

// persistHubPersonaContracts atomically records the live snapshot so the next
// process replacement can seed from it. A write failure is logged and never
// blocks configuration; the in-memory snapshot remains authoritative.
func (n *Node) persistHubPersonaContracts(supported bool) {
	if n == nil || n.dir == "" || !filepath.IsAbs(n.dir) {
		return
	}
	snap := hubCapabilitySnapshot{PersonaContracts: supported, UpdatedAt: time.Now().UTC()}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	if err := writeFileAtomic(hubCapabilitySnapshotPath(n.dir), raw); err != nil {
		n.logf("write hub capability snapshot: %v", err)
	}
}

// hubSupportsPersonaContracts snapshots the hub capability for one process start.
// Until the authenticated hub's configuration arrives, keep the legacy MCP alias.
func (n *Node) hubSupportsPersonaContracts() bool { return n.hubPersonaContracts.Load() }

// A full handshake from a pre-feature hub restores both MCP names.
// Partial configuration without a feature list leaves the policy alone.
func (n *Node) applyHubCapabilities(features *[]string) {
	contracts := features != nil && slices.Contains(*features, nodeproto.PersonaContracts)
	n.hubPersonaContracts.Store(contracts)
	n.hubMCPWait.Store(features != nil && slices.Contains(*features, nodeproto.MCPWait))
	// Remember the confirmed snapshot for the next process replacement's startup
	// mcp.json write at the HUP boundary; the cache only seeds New and this
	// configure is the authoritative refresh, including an empty feature list.
	n.persistHubPersonaContracts(contracts)
	// Node startup wrote the dual legacy mcp.json before the handshake. Once the capability snapshot is
	// known, narrow (or restore) just that shared file so a herdr resume or the Paseo bridge that reads it
	// before the next startOnce sees the same namespace policy as the --allowedTools lists. A write
	// failure is logged and never blocks applying the configuration.
	if err := n.writeAgentMCPConfig(); err != nil {
		n.logf("write agent mcp config after hub features: %v", err)
	}
}
