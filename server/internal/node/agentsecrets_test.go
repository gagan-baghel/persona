package node

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Agent credentials are refused in every Claude Code config directory and Codex home the node knows, whether asked
// directly or through a link, while the rest of those directories stays readable (#1959).
func TestPathGuardAgentCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	n := &Node{home: home, cdirs: newClaudeDirs(), codices: newCodexRegistry()}
	n.cdirs.known = []string{"~/.claude-work"}
	n.cdirs.found = []string{filepath.Join(home, "profiles/claude-team")}
	n.codices.config = proto.CodexConfig{Homes: []string{"~/codex-work"}}
	write := func(rel string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"token":"fixture-secret"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refused := []string{
		".claude/.credentials.json",
		".claude/settings.json",
		".claude/settings.local.json",
		".claude-work/.credentials.json",
		".claude-work/settings.json",
		"profiles/claude-team/.credentials.json",
		".codex/auth.json",
		"codex-work/auth.json",
	}
	readable := []string{
		".claude/projects/p/s.jsonl",
		".claude-work/projects/p/s.jsonl",
		"codex-work/sessions/2026/rollout.jsonl",
		"code/repo/settings.json", // the same name outside an agent directory
		"code/repo/auth.json",
	}
	for _, rel := range append(append([]string{}, refused...), readable...) {
		write(rel)
	}
	if err := os.Symlink(filepath.Join(home, ".claude-work"), filepath.Join(home, "work-link")); err != nil {
		t.Skip("symlinks:", err)
	}
	for _, rel := range append(refused, "work-link/.credentials.json", "work-link/settings.json") {
		if _, err := n.readFile("~/"+rel, "", 0, false); !errors.Is(err, errOffLimits) {
			t.Errorf("read %s: %v, want off limits", rel, err)
		}
		if _, _, _, err := n.openRegular("~/"+rel, ""); !errors.Is(err, errOffLimits) {
			t.Errorf("download %s: %v, want off limits", rel, err)
		}
	}
	for _, rel := range readable {
		if fc, err := n.readFile("~/"+rel, "", 0, false); err != nil || fc.Text == "" {
			t.Errorf("read %s: %+v %v, want its text", rel, fc, err)
		}
	}
	stat := n.statPaths([]string{"~/.claude-work/.credentials.json", "~/.claude-work/projects/p/s.jsonl"}, "")
	if stat[0].Kind != "missing" || stat[1].Kind != "file" {
		t.Errorf("stat: %+v", stat)
	}
}

// Managed Antigravity profiles keep their OAuth raw files in private HOMEs under ~/.persona/agy-profiles. The
// generic file interface refuses the whole folder whether or not a profile is still registered, since a disabled
// profile or one deregistered without a purge leaves its credential files on disk; a link into the folder is
// refused as the folder is.
func TestPathGuardManagedAgyProfileSecrets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", "")
	// The rule is anchored at the home folder, not at PERSONA_HOME: point the node's state directory elsewhere to
	// prove it still closes ~/.persona/agy-profiles.
	n := &Node{home: home, dir: filepath.Join(home, "elsewhere-state"), cdirs: newClaudeDirs(), codices: newCodexRegistry()}

	profileToken := func(id string) string {
		return filepath.Join(agyProfileData(agyProfileHome(home, id)), agyProfileToken)
	}
	// "work" stands in for a registered profile; "left" has no registry entry, as after a non-purge deregistration.
	for _, id := range []string{"work", "left"} {
		writeAgyProfileFixture(t, profileToken(id), `{"access_token":"fixture-`+id+`"}`)
	}
	writeAgyProfileFixture(t, filepath.Join(home, ".persona", agyProfileDir, agyProfileRegistry), "[]")
	privateNote := filepath.Join(agyProfileHome(home, "work"), "installation_id")
	writeAgyProfileFixture(t, privateNote, "fixture")

	refused := []string{
		profileToken("work"),
		profileToken("left"),
		privateNote,
		filepath.Join(home, ".persona", agyProfileDir, agyProfileRegistry),
	}
	for _, p := range refused {
		if _, err := n.readFile(p, "", 0, false); !errors.Is(err, errOffLimits) {
			t.Errorf("read %s: %v, want off limits", p, err)
		}
		if _, _, _, err := n.openRegular(p, ""); !errors.Is(err, errOffLimits) {
			t.Errorf("download %s: %v, want off limits", p, err)
		}
		if !n.agentSecret(p) {
			t.Errorf("agentSecret(%s) = false, want true", p)
		}
	}
	if _, err := n.listDir(filepath.Join(home, ".persona", agyProfileDir), ""); !errors.Is(err, errOffLimits) {
		t.Errorf("list the managed profiles root: %v, want off limits", err)
	}

	// A link outside the folder hands out nothing: its resolved target is checked component by component.
	if err := os.Symlink(profileToken("work"), filepath.Join(home, "agy-token-link")); err != nil {
		t.Skip("symlinks:", err)
	} else if _, err := n.readFile(filepath.Join(home, "agy-token-link"), "", 0, false); !errors.Is(err, errOffLimits) {
		t.Errorf("read through a link into a managed profile: %v, want off limits", err)
	}

	// Prefix anchoring: a lookalike sibling folder and an ordinary state file stay readable.
	sibling := filepath.Join(home, ".persona", "agy-profiles-backup", "notes.txt")
	writeAgyProfileFixture(t, sibling, "ordinary")
	ordinary := filepath.Join(home, ".persona", "assistant", "notes.md")
	writeAgyProfileFixture(t, ordinary, "ordinary")
	for _, p := range []string{sibling, ordinary} {
		if fc, err := n.readFile(p, "", 0, false); err != nil || fc.Text == "" {
			t.Errorf("read %s: %+v %v, want its text", p, fc, err)
		}
	}
}
