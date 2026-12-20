package agentexec

import (
	"strings"
	"testing"
)

// posixQuote is the minimal POSIX single-quote rendering the health-check
// golden table exercises; the node injects its platform localShellQuote.
func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// TestCheckArgsPerFamily pins the one-turn non-interactive argv table. A pi
// launcher must never receive Codex's --skip-git-repo-check (#8194).
func TestCheckArgsPerFamily(t *testing.T) {
	cases := []struct {
		agent                 Family
		before, noSave, after string
	}{
		{FamilyClaude, ` -p 'say hi' --output-format json --max-turns 1`, "--no-session-persistence", ""},
		{FamilyCodex, ` exec`, "--ephemeral", ` --skip-git-repo-check 'say hi'`},
		{FamilyTraex, ` exec`, "--ephemeral", ` --skip-git-repo-check 'say hi'`},
		{FamilyPi, ` -p 'say hi'`, "--no-session", ""},
		{FamilyOmp, ` -p 'say hi'`, "", ""},
		{FamilyAgy, ` -p 'say hi'`, "", ""},
		{FamilyCursor, ` -p 'say hi' --trust`, "", ""},
		{Family("some-other-cli"), ` -p 'say hi'`, "", ""},
	}
	for _, c := range cases {
		got := CheckArgs(c.agent, "say hi", posixQuote)
		if got.Before != c.before || got.NoSave != c.noSave || got.After != c.after {
			t.Errorf("%s: CheckArgs = %q %q %q, want %q %q %q",
				c.agent, got.Before, got.NoSave, got.After, c.before, c.noSave, c.after)
		}
		if c.agent != FamilyCodex && c.agent != FamilyTraex &&
			strings.Contains(got.Before+got.NoSave+got.After, "skip-git-repo-check") {
			t.Errorf("%s: gets Codex's flag", c.agent)
		}
	}
}

func TestParsePurposeWire(t *testing.T) {
	cases := map[string]LaunchPurpose{
		PurposeWireAssistant: HostedAssistant,
		PurposeWireModelRun:  ModelInvocation,
	}
	for wire, want := range cases {
		got, ok := ParsePurposeWire(wire)
		if !ok || got != want {
			t.Errorf("ParsePurposeWire(%q) = %v, %v; want %v, true", wire, got, ok, want)
		}
	}
	if p, ok := ParsePurposeWire(""); ok || p != 0 {
		t.Fatalf("empty wire token = %v, %v; want 0, false", p, ok)
	}
	if p, ok := ParsePurposeWire("unknown"); ok || p != 0 {
		t.Fatalf("unknown wire token = %v, %v; want 0, false", p, ok)
	}
}
