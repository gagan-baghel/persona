package proto

import (
	"slices"
	"testing"
)

func TestCodexDirBlocked(t *testing.T) {
	home := "/home/me"
	pats := []string{"~/multica_workspaces_*/**/codex-home", "~/.automation/*", "/opt/bots/codex-x", "*ephemeral_codex*"}
	for _, c := range []struct {
		dir  string
		want bool
	}{
		{"/home/me/multica_workspaces_1/ws1/issue-42/codex-home", true},
		{"/home/me/multica_workspaces_1/codex-home", true},
		{"/home/me/multica_workspaces_1/ws1/issue-42/codex-home/sessions", true},
		{"/home/me/multica_workspaces_1/ws1/other", false},
		{"~/.automation/codex-a", true},
		{"/home/me/.automation/codex-b/", true},
		{"/opt/bots/codex-x", true},
		{"/opt/bots/codex-xy", false},
		{"/var/tmp/ephemeral_codex_99/home", true},
		{"~/.codex", false},
		{"", false},
	} {
		if got := CodexDirBlocked(c.dir, home, pats); got != c.want {
			t.Errorf("%q: got %v, want %v", c.dir, got, c.want)
		}
	}
	if by := CodexDirBlockedBy("/home/me/multica_workspaces_a/ws/i1/codex-home", home, pats); by != "~/multica_workspaces_*/**/codex-home" {
		t.Fatalf("blocked by = %q", by)
	}
}

func TestCleanCodexDirPatterns(t *testing.T) {
	got := CleanCodexDirPatterns([]string{" ~/multica_workspaces_*/**/codex-home/ ", "", "~/multica_workspaces_*/**/codex-home", "~", "~/", "~/**", "/", "/*", "/**", "*", "**", "/opt/c/"})
	want := []string{"~/multica_workspaces_*/**/codex-home", "/opt/c"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for p, ok := range map[string]bool{
		"~/multica_workspaces_*/**/codex-home": true,
		"~/.automation/*":                      true,
		"/opt/codex":                           true,
		"*ephemeral*":                          true,
		"relative/codex":                       false,
		"~/[":                                  false,
		"~/a/**/[":                             false,
	} {
		if ValidCodexDirPattern(p) != ok {
			t.Errorf("ValidCodexDirPattern(%q) = %v, want %v", p, !ok, ok)
		}
	}
}
