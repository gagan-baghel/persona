package node

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSettingsAssistStripsBuiltinToolsAndDeniesThemAtExecution(t *testing.T) {
	n, _ := testNode(t)
	n.state.put("settings-side", sessionState{Origin: originSettingsAssist, OriginKnown: true})
	n.state.put("ordinary-side", sessionState{Origin: originAside, OriginKnown: true})

	args := n.claudeAssistantMCPAndToolsFor("settings-side", t.TempDir(), false, "")
	if !slices.Contains(args, "--tools") {
		t.Fatal("Claude launch has no --tools flag")
	}
	if got := argAfter(args, "--tools"); got != "" {
		t.Fatalf("settings aside built-in tools = %q, want none", got)
	}
	if !slices.Contains(args, "--strict-mcp-config") {
		t.Fatal("settings aside does not use strict MCP config")
	}
	var mcp struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(argAfter(args, "--mcp-config")), &mcp); err != nil {
		t.Fatal(err)
	}
	if len(mcp.Servers) != 1 || mcp.Servers["persona"] == nil {
		t.Fatalf("settings aside MCP servers = %v, want only persona", mcp.Servers)
	}

	for _, tool := range []string{"Bash", "Read", "Write", "Edit", "mcp__other__search"} {
		if !n.settingsAssistToolDenied("settings-side", tool) {
			t.Fatalf("settings aside allowed %s", tool)
		}
	}
	for _, tool := range []string{"mcp__persona__persona_settings", "mcp__persona__model_profiles_list", "mcp__persona__ask_user_withdraw"} {
		if n.settingsAssistToolDenied("settings-side", tool) {
			t.Fatalf("settings aside denied Persona tool %s", tool)
		}
	}
	if n.settingsAssistToolDenied("ordinary-side", "Bash") {
		t.Fatal("ordinary aside inherited the settings restriction")
	}
}
