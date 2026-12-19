package foldadapt

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
)

func TestToolVisibilityExpiryAndExactAliasMatching(t *testing.T) {
	legacyMCPName := func(name string) string { return "mcp__" + compat.MCPServer + "__" + name }
	expires := time.Date(2035, 3, 1, 0, 0, 0, 0, time.UTC)
	rule, err := normalizeVisibilityRule(assistantwire.ToolVisibilityRule{
		Denylist: []string{legacyMCPName("persona_settings"), "mcp__persona__ask_persona"}, ExpiresAt: expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := assistantwire.ToolVisibilityDecision{Mode: assistantwire.ToolVisibilityOpen}
	ApplyVisibilityRule(&decision, rule, expires.Add(-time.Nanosecond))
	for _, name := range []string{"persona_settings", compat.SettingsTool, compat.VoiceTool, legacyMCPName("ask_persona")} {
		if decision.Allows(compat.MCPToolIdentity(name)) {
			t.Errorf("denied alias %q was allowed", name)
		}
	}
	for _, name := range []string{"my_" + compat.SettingsTool, "mcp__" + compat.MCPServer + "_extra__persona_settings", "mcp__other__ask_persona", compat.SettingsTool + "_extra"} {
		if !decision.Allows(compat.MCPToolIdentity(name)) {
			t.Errorf("near match %q was denied", name)
		}
	}
	decision = assistantwire.ToolVisibilityDecision{Mode: assistantwire.ToolVisibilityOpen}
	ApplyVisibilityRule(&decision, rule, expires)
	if !decision.Allows("persona_settings") {
		t.Fatal("expiry remained restrictive at its boundary")
	}
}
