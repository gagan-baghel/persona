package node

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// When a computer's shell defines another Claude launcher alias, mergeLaunchers omits plain "claude" from
// launchers.list. Verify that the node still recognizes and starts plain "claude" when the execution layer selects
// native:claude (following #4660's Agent-start fallback), without requiring zsh on the test host.
func TestPlainClaudeStartWhenOmittedFromLaunchersList(t *testing.T) {
	// The pre-start sign-in gate probes the selected Claude launcher. Pin a signed-in fake CLI so this
	// launcher-routing test stays independent of the developer machine's Claude login and config dir.
	useSignedInClaudeProbe(t)
	// Simulate shell output containing a custom Claude alias (ANTHROPIC_BASE_URL) and plain claude on PATH.
	parts := []string{
		"", // helper
		"work-claude\x1fANTHROPIC_BASE_URL=https://gw.example.com\x1fclaude\x1f", // aliases
		"",                      // codexPath
		"",                      // traexPath
		"",                      // ompPath
		"",                      // piPath
		"",                      // cursorPath
		"",                      // agyPath
		"work-claude",           // shellNames
		"",                      // pathVar
		"/usr/local/bin/claude", // claudePath
	}
	listed, _, _, _ := mergeLaunchers(launcherBegin + strings.Join(parts, "\x1d") + launcherEnd)
	if !slices.ContainsFunc(listed, func(l proto.Launcher) bool { return l.Name == "work-claude" }) {
		t.Fatalf("mergeLaunchers omitted alias work-claude: %+v", listed)
	}
	if slices.ContainsFunc(listed, func(l proto.Launcher) bool { return l.Name == "claude" }) {
		t.Fatalf("expected mergeLaunchers to omit plain claude when another Claude alias exists: %+v", listed)
	}

	// Put only the alias (no plain "claude") in the node's launcher cache and start a session with launcher="claude".
	shellLaunchersOf(t, listed...)
	n, herdr, cwd := herdrNode(t)
	startHerdr(herdr, "w1:p2", proto.StatusUnknown)
	ctx := context.Background()

	if !n.knownLauncher(ctx, "claude") {
		t.Fatal("knownLauncher(claude) = false when launchers.list omits plain claude")
	}
	if !n.launcherListed(ctx, "claude") {
		t.Fatal("launcherListed(claude) = false when launchers.list omits plain claude")
	}
	if cmd := n.launcherCommand("claude"); cmd != "claude" {
		t.Fatalf("launcherCommand(claude) = %q, want claude", cmd)
	}

	raw, err := json.Marshal(map[string]any{
		"cwd":          cwd,
		"workspace_id": "w1",
		"launcher":     "claude",
		"agent_type":   "claude",
		"async":        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.handle(ctx, "session.start", raw); err != nil {
		t.Fatalf("session.start(claude) refused when launchers.list omits plain claude: %v", err)
	}
	waitCalls(t, herdr, "pane.send_input", 1)
	if got := strings.Join(herdr.trace("pane.send_input"), "\n"); !strings.Contains(got, "claude --session-id") {
		t.Fatalf("pane command did not start plain claude: %s", got)
	}
}
