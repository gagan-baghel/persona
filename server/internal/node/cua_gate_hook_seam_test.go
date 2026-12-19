package node

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/computerport"
)

// cuaGateStub is the root-side stand-in for the computer-use module's CuaGateBridge. The gate's own verdict logic
// (protected apps, shell bypasses, element tokens) is tested in internal/modules/computer-use/nodecua; here we pin the
// hook wiring through the computerport seam: a non-empty verdict denies with the reason, an empty one lets the hook
// fall through, and the same applies to Bash commands.
type cuaGateStub struct {
	tool    string
	verdict string
	bash    string
	gotTool string
	gotArgs json.RawMessage
	gotBash string
}

func (g *cuaGateStub) ToolOf(name string) string {
	if name == "mcp__cua-driver__click" {
		return "click"
	}
	return ""
}

func (g *cuaGateStub) Verdict(_ context.Context, tool string, args json.RawMessage) string {
	g.gotTool, g.gotArgs = tool, args
	return g.verdict
}

func (g *cuaGateStub) BashVerdict(_ context.Context, command string) string {
	g.gotBash = command
	return g.bash
}

var _ computerport.CuaGateBridge = (*cuaGateStub)(nil)

func TestCuaGateHookThroughPort(t *testing.T) {
	n := codexTestNode(t)
	withFakeHub(t, n)

	gate := &cuaGateStub{verdict: "the agent must do this themselves for System Settings"}
	old := cuaGateFor
	cuaGateFor = func(moduleswitch.Set) computerport.CuaGateBridge { return gate }
	t.Cleanup(func() { cuaGateFor = old })

	const agent = "33333333-3333-4333-8333-333333333333"
	hook := func(tool, input string) string {
		t.Helper()
		raw, _ := json.Marshal(hookInput{HookEventName: "PreToolUse", SessionID: agent, ToolName: tool, ToolUseID: "toolu_1",
			ToolInput: hookwire.Payload(input)})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := n.handleHook(ctx, sockRequest{Input: raw, Attempt: "a1"})
		if err != nil {
			t.Fatal(err)
		}
		if out == nil {
			return ""
		}
		b, _ := json.Marshal(out)
		return string(b)
	}

	if out := hook("mcp__cua-driver__click", `{"app": "System Settings", "element_token": "s1:5"}`); !strings.Contains(out, `"permissionDecision":"deny"`) ||
		!strings.Contains(out, "do this themselves") {
		t.Fatalf("denied, with the gate's reason: %s", out)
	}
	if gate.gotTool != "click" || !strings.Contains(string(gate.gotArgs), "System Settings") {
		t.Fatalf("gate got tool %q args %s", gate.gotTool, gate.gotArgs)
	}

	// An empty verdict lets the hook fall through to the usual flow (no decision printed).
	gate.verdict = ""
	if out := hook("mcp__cua-driver__click", `{"app": "Calculator", "element_token": "s1:5"}`); out != "" {
		t.Fatalf("an allowed tool is left to the usual flow: %s", out)
	}

	// Bash cua-driver calls go through the same seam.
	gate.bash = "refused: System Settings is protected"
	if out := hook("Bash", `{"command": "cua-driver call click '{\"pid\": 70}'"}`); !strings.Contains(out, `"permissionDecision":"deny"`) ||
		!strings.Contains(out, "System Settings") {
		t.Fatalf("a Bash cua-driver call is denied with the reason: %s", out)
	}
	if !strings.Contains(gate.gotBash, "cua-driver call click") {
		t.Fatalf("bash gate got %q", gate.gotBash)
	}

	gate.bash = ""
	if out := hook("Bash", `{"command": "ls"}`); out != "" {
		t.Fatalf("an unrelated Bash command prints nothing at this gate: %s", out)
	}
}

// With no module gate wired (trimmed build or switched off), the hook must behave exactly as before: no cua decision.
func TestCuaGateHookAbsentPortIsInert(t *testing.T) {
	n := codexTestNode(t)
	withFakeHub(t, n)

	old := cuaGateFor
	cuaGateFor = func(moduleswitch.Set) computerport.CuaGateBridge { return nil }
	t.Cleanup(func() { cuaGateFor = old })

	const agent = "33333333-3333-4333-8333-333333333333"
	raw, _ := json.Marshal(hookInput{HookEventName: "PreToolUse", SessionID: agent, ToolName: "mcp__cua-driver__click", ToolUseID: "toolu_1",
		ToolInput: hookwire.Payload(`{"app": "System Settings"}`)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := n.handleHook(ctx, sockRequest{Input: raw, Attempt: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	if out != nil {
		t.Fatalf("no gate must leave the hook without a decision, got %v", out)
	}
}
