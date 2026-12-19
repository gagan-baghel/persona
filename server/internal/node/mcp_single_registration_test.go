package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// These tests pin the registration negotiation rule for the shared Agent MCP registration: the generated mcp.json and the
// Agent --allowedTools list use the same connection snapshot as the assistant's per-process config
// (Node.hubSupportsPersonaContracts, set from the hub's persona_contracts_v1 feature). A negotiated hub gets the
// single canonical persona namespace; an old or unknown hub keeps the dual persona + compat.MCPServer registration so rolling
// upgrades and automatic resumes stay compatible. All fixtures are synthetic temp directories.

// mcpServersConfig is the subset of mcp.json the namespace assertions read.
type mcpServersConfig struct {
	Servers map[string]map[string]any `json:"mcpServers"`
}

func readMCPServers(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg mcpServersConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse %s: %v\n%s", path, err, raw)
	}
	return cfg.Servers
}

// TestGeneratedFilesMCPNamespacePolicy checks generatedFiles itself for both snapshot policies: the mcp.json entry
// set, the server command/env, and that the legacy alias is the identical built-in handler.
func TestGeneratedFilesMCPNamespacePolicy(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "personad")
	dir := filepath.Join(t.TempDir(), "node")
	for _, tc := range []struct {
		name    string
		legacy  bool
		wantN   int
		wantLeg bool
	}{
		{name: "negotiated-single-persona", legacy: false, wantN: 1, wantLeg: false},
		{name: "old-or-unknown-dual", legacy: true, wantN: 2, wantLeg: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, err := generatedFiles(bin, dir, tc.legacy)
			if err != nil {
				t.Fatal(err)
			}
			var mcpFile *generatedFile
			for i := range files {
				if files[i].Group == "mcp.json" {
					mcpFile = &files[i]
					break
				}
			}
			if mcpFile == nil {
				t.Fatal("generatedFiles produced no mcp.json")
			}
			var cfg mcpServersConfig
			if err := json.Unmarshal(mcpFile.Content, &cfg); err != nil {
				t.Fatalf("parse mcp.json: %v", err)
			}
			servers := cfg.Servers
			if len(servers) != tc.wantN {
				t.Fatalf("server count = %d, want %d: %s", len(servers), tc.wantN, mcpFile.Content)
			}
			persona, ok := servers["persona"]
			if !ok {
				t.Fatalf("missing canonical persona server: %s", mcpFile.Content)
			}
			if persona["command"] != bin {
				t.Errorf("persona command = %v, want %q", persona["command"], bin)
			}
			args, _ := persona["args"].([]any)
			if len(args) != 1 || args[0] != "mcp" {
				t.Errorf("persona args = %v, want [mcp]", persona["args"])
			}
			env, _ := persona["env"].(map[string]any)
			if env["PERSONA_HOME"] != dir {
				t.Errorf("PERSONA_HOME = %v, want %q", env["PERSONA_HOME"], dir)
			}
			legacy, hasLegacy := servers[compat.MCPServer]
			if hasLegacy != tc.wantLeg {
				t.Fatalf("legacy %q presence = %v, want %v", compat.MCPServer, hasLegacy, tc.wantLeg)
			}
			if tc.wantLeg {
				// The legacy alias is the identical built-in handler except its
				// environment carries PERSONA_MCP_ALIAS=1 so the alias process advertises
				// exactly the two fold meta-tools; the canonical entry stays unmarked.
				personaEnv, _ := persona["env"].(map[string]any)
				legacyEnv, _ := legacy["env"].(map[string]any)
				if personaEnv[compat.FoldAliasEnv] != nil {
					t.Errorf("canonical persona env must not carry %s: %v", compat.FoldAliasEnv, personaEnv)
				}
				if legacyEnv[compat.FoldAliasEnv] != "1" {
					t.Errorf("legacy alias env must carry %s=1: %v", compat.FoldAliasEnv, legacyEnv)
				}
				for key, want := range persona {
					if key == "env" {
						continue
					}
					if !reflect.DeepEqual(legacy[key], want) {
						t.Errorf("legacy handler field %q differs from persona:\npersona=%v\nlegacy=%v", key, want, legacy[key])
					}
				}
				// Every mirrored HOME/identity value is shared in content; only the marker differs.
				for key, want := range personaEnv {
					if key == compat.FoldAliasEnv {
						continue
					}
					if !reflect.DeepEqual(legacyEnv[key], want) {
						t.Errorf("legacy env %q = %v, want persona value %v", key, legacyEnv[key], want)
					}
				}
			} else if env, _ := persona["env"].(map[string]any); env[compat.FoldAliasEnv] != nil {
				t.Errorf("negotiated single persona must not carry %s: %v", compat.FoldAliasEnv, env)
			}
		})
	}
}

// TestWriteGeneratedConfigMCPNamespacePolicy writes the full generated set through writeGeneratedConfig for both
// policies and reads mcp.json back from disk.
func TestWriteGeneratedConfigMCPNamespacePolicy(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "personad")
	for _, tc := range []struct {
		name    string
		legacy  bool
		wantN   int
		wantLeg bool
	}{
		{name: "negotiated", legacy: false, wantN: 1, wantLeg: false},
		{name: "legacy", legacy: true, wantN: 2, wantLeg: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := writeGeneratedConfig(dir, bin, tc.legacy); err != nil {
				t.Fatal(err)
			}
			servers := readMCPServers(t, filepath.Join(dir, "mcp.json"))
			if len(servers) != tc.wantN {
				t.Fatalf("server count = %d, want %d", len(servers), tc.wantN)
			}
			if servers["persona"] == nil {
				t.Fatal("mcp.json on disk lost persona")
			}
			if (servers[compat.MCPServer] != nil) != tc.wantLeg {
				t.Fatalf("legacy presence on disk wrong: %v", servers[compat.MCPServer] != nil)
			}
		})
	}
}

// TestAgentAllowedToolsFollowContractsSnapshot pins the --allowedTools side of the same negotiation: exactly the
// AgentOwnTools names under the canonical namespace when negotiated, and one extra legacy name per tool otherwise.
func TestAgentAllowedToolsFollowContractsSnapshot(t *testing.T) {
	n, _ := testNode(t)
	for _, contracts := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy-dual", true: "negotiated-single"}[contracts], func(t *testing.T) {
			n.hubPersonaContracts.Store(contracts)
			got := strings.Split(n.agentAllowedToolsWith(""), ",")
			wantPerTool := 1
			if !contracts {
				wantPerTool = 2
			}
			if len(got) != len(assistantwire.AgentOwnTools)*wantPerTool {
				t.Fatalf("allowed tool count = %d, want %d: %v", len(got), len(assistantwire.AgentOwnTools)*wantPerTool, got)
			}
			for _, tool := range assistantwire.AgentOwnTools {
				canonical := "mcp__persona__" + tool
				if !slices.Contains(got, canonical) {
					t.Errorf("missing canonical rule %q in %v", canonical, got)
				}
				legacyName := "mcp__" + compat.MCPServer + "__" + tool
				if has := slices.Contains(got, legacyName); has == contracts {
					t.Errorf("legacy rule %q presence = %v, want %v (contracts=%v)", legacyName, has, !contracts, contracts)
				}
			}
			// The Agent is never allowed a whole MCP server, only its own tool names.
			for _, whole := range []string{"mcp__persona", "mcp__" + compat.MCPServer} {
				if slices.Contains(got, whole) {
					t.Errorf("whole-server rule %q must not be issued: %v", whole, got)
				}
			}
		})
	}
}

// TestWriteAgentMCPConfigFollowsSnapshot checks the narrow start-boundary writer: it rewrites only mcp.json from the
// live snapshot and flips the file between single and dual registration as the snapshot changes.
func TestWriteAgentMCPConfigFollowsSnapshot(t *testing.T) {
	n, home := testNode(t)
	n.dir = filepath.Join(home, "mcp-only") // without the settings files testNode writes on Windows (#32725)
	n.bin = filepath.Join(home, "personad")
	if err := os.MkdirAll(n.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, contracts := range []bool{true, false} {
		n.hubPersonaContracts.Store(contracts)
		if err := n.writeAgentMCPConfig(); err != nil {
			t.Fatal(err)
		}
		servers := readMCPServers(t, filepath.Join(n.dir, "mcp.json"))
		if servers["persona"] == nil {
			t.Fatal("persona server missing after writeAgentMCPConfig")
		}
		if (servers[compat.MCPServer] != nil) != !contracts {
			t.Fatalf("contracts=%v: legacy presence = %v, want %v", contracts, servers[compat.MCPServer] != nil, !contracts)
		}
		// The narrow writer must not touch the reusable settings/hooks/plugin files.
		for _, rel := range []string{"claude-settings.json", "assistant-settings.json", "claude-hooks", "agent-plugin"} {
			if _, err := os.Stat(filepath.Join(n.dir, rel)); !os.IsNotExist(err) {
				t.Fatalf("writeAgentMCPConfig created %s (err=%v); it must write only mcp.json", rel, err)
			}
		}
	}
}

// TestSingleNamespaceKeepsOffLauncherDetection proves the OffLauncher identity check is independent of the
// namespace policy: it matches the shared file's PATH (Node.agentMCPConfig), which never changes. A claude started
// with that path stays on its launcher even when the file registers only persona; a bare resume without the path is
// still off the launcher.
func TestSingleNamespaceKeepsOffLauncherDetection(t *testing.T) {
	n, _, home, cwd, _ := switchNode(t, proto.StatusIdle, nil)
	n.state.put(sidA, sessionState{Launcher: "work", Cwd: cwd})
	n.hubPersonaContracts.Store(true)
	if err := n.writeAgentMCPConfig(); err != nil {
		t.Fatal(err)
	}
	if servers := readMCPServers(t, n.agentMCPConfig()); len(servers) != 1 || servers["persona"] == nil {
		t.Fatalf("setup: expected single persona mcp.json, got %v", servers)
	}

	scannedClaude(t, n, home, 4242, sidA, procEnv{Cmd: true, MCPConfig: n.agentMCPConfig()})
	if n.offLauncher(sidA) {
		t.Fatal("a claude carrying Persona's shared mcp.json path must be on its launcher with the single namespace")
	}

	// Replace the scan with the same pid seen on a bare resume (the helper overwrites that pid's session record).
	scannedClaude(t, n, home, 4242, sidA, procEnv{Cmd: true})
	if !n.offLauncher(sidA) {
		t.Fatal("a bare claude resume without Persona's --mcp-config must still be detected off its launcher")
	}
}

// TestAgentStartBoundaryNegotiatesSingleNamespace drives a real session.start through the fake herdr with the
// capability snapshot set. The start boundary itself must write the single-namespace mcp.json and type a command
// whose --allowedTools names only mcp__persona__<AgentOwnTools>; no test setup writes the config first.
func TestAgentStartBoundaryNegotiatesSingleNamespace(t *testing.T) {
	oldVersionOf := claudeVersionOf
	claudeVersionOf = func(context.Context) string { return "" } // unknown Claude version: no plugin dir
	t.Cleanup(func() { claudeVersionOf = oldVersionOf })

	n, f, home := herdrNode(t)
	n.hubPersonaContracts.Store(true)
	cwd := mkdir(t, filepath.Join(home, "proj"))
	f.reply("workspace.list", map[string]any{"workspaces": []any{map[string]any{"workspace_id": "w1", "label": "proj"}}})
	startHerdr(f, "w1:p2", proto.StatusIdle)
	f.reply("tab.create", map[string]any{"tab": map[string]any{"tab_id": "w1:t2"}, "root_pane": map[string]any{"pane_id": "w1:p2"}})
	f.screenSteps("w1:p2", isKeys(), screenFixture(t, "claude-2.1.312-empty-162.txt"))

	if _, err := request(t, n, "session.start", map[string]any{"session_id": startID, "cwd": cwd, "async": true}); err != nil {
		t.Fatal(err)
	}
	waitCalls(t, f, "pane.send_input", 1)
	starts := typedStarts(f, "w1:p2")
	if len(starts) == 0 {
		t.Fatal("the start typed no command into the herdr pane")
	}
	cmd := strings.Join(starts, "\n")
	if !strings.Contains(cmd, "--strict-mcp-config") {
		t.Errorf("async start bypassed MCP isolation:\n%s", cmd)
	}
	for _, tool := range assistantwire.AgentOwnTools {
		if !strings.Contains(cmd, "mcp__persona__"+tool) {
			t.Errorf("start command missing canonical rule mcp__persona__%s:\n%s", tool, cmd)
		}
		if strings.Contains(cmd, "mcp__"+compat.MCPServer+"__") {
			t.Errorf("negotiated start command must not carry legacy namespace rules:\n%s", cmd)
		}
	}
	servers := readMCPServers(t, filepath.Join(n.dir, "mcp.json"))
	if len(servers) != 1 || servers["persona"] == nil || servers[compat.MCPServer] != nil {
		t.Fatalf("start boundary mcp.json = %v, want exactly persona", servers)
	}
}

// TestConfigureHubFeaturesNarrowsSharedMCPConfig covers the lifecycle closure: node startup writes the dual file
// before the hub handshake, but the node.configure push carrying persona_contracts_v1 must narrow the shared
// mcp.json on disk by itself (so a herdr resume or the Paseo bridge reading the file before the next startOnce
// sees the single namespace). A later empty feature list (old hub reconnect) restores the dual file.
func TestConfigureHubFeaturesNarrowsSharedMCPConfig(t *testing.T) {
	n, home := testNode(t)
	n.dir = filepath.Join(home, ".persona")
	n.bin = filepath.Join(home, "personad")
	if err := os.MkdirAll(n.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := n.writeClaudeConfig(); err != nil {
		t.Fatal(err)
	}
	if servers := readMCPServers(t, n.agentMCPConfig()); len(servers) != 2 {
		t.Fatalf("startup default before the handshake must be dual, got %v", servers)
	}

	if _, err := nodeCall(t, n, "node.configure", map[string]any{
		"machine_id":   "computer-test",
		"hub_features": []string{nodeproto.PersonaContracts},
	}); err != nil {
		t.Fatal(err)
	}
	if !n.hubSupportsPersonaContracts() {
		t.Fatal("the contracts snapshot was not stored")
	}
	servers := readMCPServers(t, n.agentMCPConfig())
	if len(servers) != 1 || servers["persona"] == nil || servers[compat.MCPServer] != nil {
		t.Fatalf("configure with persona_contracts_v1 must narrow mcp.json to persona, got %v", servers)
	}

	if _, err := nodeCall(t, n, "node.configure", map[string]any{
		"machine_id":   "computer-test",
		"hub_features": []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if n.hubSupportsPersonaContracts() {
		t.Fatal("an empty feature list must clear the contracts snapshot")
	}
	servers = readMCPServers(t, n.agentMCPConfig())
	if len(servers) != 2 || servers["persona"] == nil || servers[compat.MCPServer] == nil {
		t.Fatalf("an old-hub configuration must restore the dual mcp.json, got %v", servers)
	}
}

// TestHerdrResumeCommandAlignsMCPConfigWithSnapshot covers the resume entry: building herdr's resume_argv through
// claudeResumeArgv (which constructs the --mcp-config/--allowedTools line in herdrresume.go) must refresh the
// shared mcp.json from the same snapshot, so the resumed Agent's file and permission list are both the single
// persona namespace.
func TestHerdrResumeCommandAlignsMCPConfigWithSnapshot(t *testing.T) {
	n, home := testNode(t)
	n.dir = filepath.Join(home, ".persona")
	n.bin = filepath.Join(home, "personad")
	n.hubPersonaContracts.Store(true)

	argv, ok := n.claudeResumeArgv(claudeLaunch{Launcher: "claude"}, sidA)
	if !ok {
		t.Fatal("claudeResumeArgv refused the resume command")
	}
	cmd := strings.Join(argv, " ")

	servers := readMCPServers(t, n.agentMCPConfig())
	if len(servers) != 1 || servers["persona"] == nil || servers[compat.MCPServer] != nil {
		t.Fatalf("the resume builder must narrow the shared mcp.json to persona, got %v", servers)
	}
	for _, tool := range assistantwire.AgentOwnTools {
		if !strings.Contains(cmd, "mcp__persona__"+tool) {
			t.Errorf("resume command missing canonical rule mcp__persona__%s:\n%s", tool, cmd)
		}
		if strings.Contains(cmd, "mcp__"+compat.MCPServer+"__") {
			t.Errorf("resume command must not carry legacy namespace rules:\n%s", cmd)
		}
	}
}
