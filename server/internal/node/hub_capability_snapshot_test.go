package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

// Alias HUP boundary (#23568): a SIGHUP/deploy process replacement starts a
// fresh Node whose capability atomic is false until the new hub hello/configure
// arrives. Serve's startup writeClaudeConfig used to rewrite the shared mcp.json
// as the dual canonical-plus-pre-rename file in that window, briefly downgrading a
// previously confirmed single-namespace file. The node-local
// hub-capabilities.json seed makes the startup write reuse the confirmed
// snapshot; configure still refreshes and persists the live truth.

func writeHubCapabilityCache(t *testing.T, dir string, supported bool) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(hubCapabilitySnapshot{PersonaContracts: supported})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hubCapabilitySnapshotPath(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readHubCapabilityCache(t *testing.T, dir string) hubCapabilitySnapshot {
	t.Helper()
	raw, err := os.ReadFile(hubCapabilitySnapshotPath(dir))
	if err != nil {
		t.Fatalf("read capability cache: %v", err)
	}
	var snap hubCapabilitySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("parse capability cache: %v", err)
	}
	return snap
}

func TestLoadHubPersonaContractsSeed(t *testing.T) {
	dir := t.TempDir()
	if loadHubPersonaContracts(dir) {
		t.Fatal("missing cache must seed false (fail-safe legacy dual)")
	}
	writeHubCapabilityCache(t, dir, true)
	if !loadHubPersonaContracts(dir) {
		t.Fatal("confirmed cache must seed true")
	}
	writeHubCapabilityCache(t, dir, false)
	if loadHubPersonaContracts(dir) {
		t.Fatal("explicit false cache must seed false")
	}
	// Corrupt JSON fails safe.
	if err := os.WriteFile(hubCapabilitySnapshotPath(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadHubPersonaContracts(dir) {
		t.Fatal("corrupt cache must seed false")
	}
	// Test-only relative/empty dirs never read a path.
	if loadHubPersonaContracts("relative/dir") || loadHubPersonaContracts("") {
		t.Fatal("non-absolute dir must yield false")
	}
}

// The HUP replay: a replacement Node seeds true from the previous process's
// cache and its Serve startup config write produces the single-persona mcp.json
// (no dual-entry window), with no alias marker anywhere.
func TestHUPRestartStartupWriteKeepsSingleNamespace(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "personad")
	writeHubCapabilityCache(t, dir, true)

	n := &Node{dir: dir, bin: bin}
	n.seedHubPersonaContracts()
	if !n.hubSupportsPersonaContracts() {
		t.Fatal("the replacement Node must seed the confirmed contracts snapshot")
	}
	// This is exactly the call Node.Serve makes before the hub handshake.
	if err := n.writeClaudeConfig(); err != nil {
		t.Fatalf("startup writeClaudeConfig: %v", err)
	}
	servers := readMCPServers(t, filepath.Join(dir, "mcp.json"))
	if len(servers) != 1 || servers["persona"] == nil {
		t.Fatalf("HUP startup must not rewrite the dual file: %v", servers)
	}
	if servers[compat.MCPServer] != nil {
		t.Fatalf("HUP startup must not contain the legacy alias: %v", servers)
	}
	personaEnv, _ := servers["persona"]["env"].(map[string]any)
	if personaEnv[compat.FoldAliasEnv] != nil {
		t.Fatalf("single persona startup file must not carry the alias marker: %v", personaEnv)
	}
}

// Cold start with no cache keeps the safe dual default and the alias entry carries
// PERSONA_MCP_ALIAS=1 (the alias registration golden), exactly as the pre-handshake negotiation window.
func TestColdStartStartupWriteIsDualWithAliasMarker(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "personad")
	n := &Node{dir: dir, bin: bin} // zero atomic: no cache
	if n.hubSupportsPersonaContracts() {
		t.Fatal("cold Node must start without the contracts snapshot")
	}
	if err := n.writeClaudeConfig(); err != nil {
		t.Fatalf("startup writeClaudeConfig: %v", err)
	}
	servers := readMCPServers(t, filepath.Join(dir, "mcp.json"))
	if len(servers) != 2 || servers["persona"] == nil || servers[compat.MCPServer] == nil {
		t.Fatalf("cold startup must write the dual registration: %v", servers)
	}
	aliasEnv, _ := servers[compat.MCPServer]["env"].(map[string]any)
	if aliasEnv[compat.FoldAliasEnv] != "1" {
		t.Fatalf("legacy alias golden must carry %s=1: %v", compat.FoldAliasEnv, aliasEnv)
	}
	personaEnv, _ := servers["persona"]["env"].(map[string]any)
	if personaEnv[compat.FoldAliasEnv] != nil {
		t.Fatalf("canonical entry must not carry the marker: %v", personaEnv)
	}
}

// The live configure handshake refreshes the cache in both directions: a capable
// hub persists true and narrows the file; an empty feature list (old hub
// reconnect/downgrade) persists false and restores the dual marked alias.
func TestConfigurePersistsCapabilitySnapshotAcrossHUP(t *testing.T) {
	n, home := testNode(t)
	n.dir = filepath.Join(home, ".persona")
	n.bin = filepath.Join(home, "personad")
	if err := os.MkdirAll(n.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulate the old process having confirmed contracts and written the cache.
	writeHubCapabilityCache(t, n.dir, true)
	n.seedHubPersonaContracts()
	if err := n.writeAgentMCPConfig(); err != nil {
		t.Fatal(err)
	}
	if servers := readMCPServers(t, filepath.Join(n.dir, "mcp.json")); len(servers) != 1 {
		t.Fatalf("seeded true setup should be single: %v", servers)
	}

	if _, err := nodeCall(t, n, "node.configure", map[string]any{
		"machine_id":   "computer-hup",
		"hub_features": []string{nodeproto.PersonaContracts},
	}); err != nil {
		t.Fatal(err)
	}
	if snap := readHubCapabilityCache(t, n.dir); !snap.PersonaContracts {
		t.Fatal("configure with persona_contracts_v1 must persist true")
	}
	if servers := readMCPServers(t, filepath.Join(n.dir, "mcp.json")); len(servers) != 1 {
		t.Fatalf("configure true must keep single namespace: %v", servers)
	}

	if _, err := nodeCall(t, n, "node.configure", map[string]any{
		"machine_id":   "computer-hup",
		"hub_features": []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if snap := readHubCapabilityCache(t, n.dir); snap.PersonaContracts {
		t.Fatal("empty feature list must persist false (old-hub fallback)")
	}
	servers := readMCPServers(t, filepath.Join(n.dir, "mcp.json"))
	if len(servers) != 2 || servers[compat.MCPServer] == nil {
		t.Fatalf("old-hub configure must restore dual registration: %v", servers)
	}
	aliasEnv, _ := servers[compat.MCPServer]["env"].(map[string]any)
	if aliasEnv[compat.FoldAliasEnv] != "1" {
		t.Fatalf("restored alias must carry the fold marker: %v", aliasEnv)
	}
}
