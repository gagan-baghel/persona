package agentexec_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
)

// quote is a deterministic stand-in for the node's shell-aware quoting so the
// rule tests pin composition without depending on the host shell.
func quote(s string) string { return "Q(" + s + ")" }

func TestAgyModeFlags(t *testing.T) {
	for mode, want := range map[string]string{
		"":               "",
		"default":        "",
		"acceptEdits":    " --mode accept-edits",
		"auto":           " --mode auto",
		proto.ModePlan:   " --mode plan",
		proto.ModeBypass: " --dangerously-skip-permissions",
		"unexpected":     "",
	} {
		if got := agentexec.AgyModeFlags(mode); got != want {
			t.Errorf("AgyModeFlags(%q) = %q, want %q", mode, got, want)
		}
	}
}

func TestCursorModeFlags(t *testing.T) {
	for mode, want := range map[string]string{
		"":               "",
		"default":        "",
		"acceptEdits":    "",
		"auto":           "",
		proto.ModePlan:   " --mode plan",
		proto.ModeBypass: " --force",
	} {
		if got := agentexec.CursorModeFlags(mode); got != want {
			t.Errorf("CursorModeFlags(%q) = %q, want %q", mode, got, want)
		}
	}
}

func TestWorkAgentCommand(t *testing.T) {
	tests := []struct {
		name                string
		launcher, program   string
		model, effort, mode string
		settingsJSON        string
		want                string
	}{
		{
			name:     "pi canonical name with model and approve",
			launcher: "pi", program: "pi", model: "ag-chat/cursor/grok-4.7",
			want: "pi --model Q(ag-chat/cursor/grok-4.7) --approve",
		},
		{
			name:     "pi empty launcher uses program",
			launcher: "", program: "pi", want: "pi --approve",
		},
		{
			name:     "pi wrapper keeps its own command",
			launcher: "my-pi", program: "pi", want: "my-pi --approve",
		},
		{
			name:     "cursor bypass always trusts and forces",
			launcher: "cursor", program: agentexec.CursorProgram, model: "cursor/grok-4.7",
			mode: proto.ModeBypass,
			want: "cursor-agent --model Q(cursor/grok-4.7) --trust --force",
		},
		{
			name:     "cursor plan",
			launcher: "cursor-agent", program: agentexec.CursorProgram, mode: proto.ModePlan,
			want: "cursor-agent --trust --mode plan",
		},
		{
			name:     "cursor default mode trusts without extra flag",
			launcher: "cursor-agent", program: agentexec.CursorProgram, mode: "default",
			want: "cursor-agent --trust",
		},
		{
			name:     "agy bypass with effort and settings",
			launcher: "agy", program: "agy", model: "gemini-2.5-pro", effort: "high",
			mode: proto.ModeBypass, settingsJSON: `{"a":1}`,
			want: "agy --model Q(gemini-2.5-pro) --effort Q(high) --settings Q({\"a\":1}) --dangerously-skip-permissions",
		},
		{
			name:     "agy accept edits",
			launcher: "agy", program: "agy", mode: "acceptEdits",
			want: "agy --mode accept-edits",
		},
		{
			name:     "agy auto",
			launcher: "agy", program: "agy", mode: "auto",
			want: "agy --mode auto",
		},
		{
			name:     "agy default mode adds no flag",
			launcher: "agy", program: "agy", mode: "default", want: "agy",
		},
		{
			name:     "agy orchestrator model suppresses effort",
			launcher: "agy", program: "agy", model: "gemini-pro-orchestrator", effort: "high",
			mode: proto.ModeBypass,
			want: "agy --model Q(gemini-pro-orchestrator) --dangerously-skip-permissions",
		},
		{
			name:     "program differs from launcher keeps launcher",
			launcher: "wrap-agy", program: "agy", want: "wrap-agy",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := agentexec.WorkAgentCommand(tc.launcher, tc.program, tc.model, tc.effort, tc.mode, tc.settingsJSON, quote)
			if got != tc.want {
				t.Fatalf("WorkAgentCommand() =\n  %q\nwant\n  %q", got, tc.want)
			}
		})
	}
}

// The quote callback is always applied to every interpolated value.
func TestWorkAgentCommandAppliesQuoteToValues(t *testing.T) {
	got := agentexec.WorkAgentCommand("agy", "agy", "m", "e", "auto", "s", quote)
	for _, want := range []string{"Q(m)", "Q(e)", "Q(s)"} {
		if !strings.Contains(got, want) {
			t.Errorf("command %q missing quoted %s", got, want)
		}
	}
}
