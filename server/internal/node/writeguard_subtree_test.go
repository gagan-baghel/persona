package node

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestWriteGuardSubtreeRefusesRelocatingProtectedAncestors(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	customData := filepath.Join(home, "custom-data", "state")
	t.Setenv("PERSONA_HOME", customData)
	workClaude := filepath.Join(home, "profiles", "work-claude")
	n.cdirs = newClaudeDirs()
	n.cdirs.found = []string{workClaude}

	secrets := map[string]string{
		filepath.Join(home, ".claude", ".credentials.json"):                          "claude-cred",
		filepath.Join(home, ".claude", "settings.json"):                              "claude-settings",
		filepath.Join(home, ".codex", "auth.json"):                                   "codex-auth",
		filepath.Join(home, ".config", "gh", "hosts.yml"):                            "gh-token",
		filepath.Join(home, ".local", "share", "keyrings", "login.keyring"):          "keyring",
		filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"): "agy-token",
		filepath.Join(customData, "hub.json"):                                        "hub-secret",
		filepath.Join(workClaude, "settings.json"):                                   "work-settings",
	}
	for p, body := range secrets {
		makeFile(t, p, body)
	}

	ancestors := []string{
		"~/.claude",
		"~/.codex",
		"~/.config",
		"~/.local",
		"~/.local/share",
		"~/.gemini",
		"~/.gemini/antigravity-cli",
		"~/custom-data",
		"~/profiles",
		"~/profiles/work-claude",
	}
	for _, p := range ancestors {
		if _, err := editCall(t, n, "file.rename", map[string]any{"path": p, "name": "stolen"}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.rename(%s) = %v, want %s", p, err, proto.CodeReadOnly)
		}
		if _, err := editCall(t, n, "file.move", map[string]any{"paths": []string{p}, "dir": "~/proj"}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.move(%s) = %v, want %s", p, err, proto.CodeReadOnly)
		}
		if _, err := editCall(t, n, "file.trash", map[string]any{"paths": []string{p}}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.trash(%s) = %v, want %s", p, err, proto.CodeReadOnly)
		}
	}
	for p, want := range secrets {
		if got := fileText(t, p); got != want {
			t.Fatalf("protected file %s changed or moved: got %q", p, got)
		}
	}

	// Positive controls: non-protected siblings inside ~/.claude and ~/.config remain editable.
	makeFile(t, filepath.Join(home, ".claude", "notes.txt"), "note")
	makeFile(t, filepath.Join(home, ".config", "myapp", "cfg.toml"), "ok")
	if _, err := editCall(t, n, "file.rename", map[string]any{"path": "~/.claude/notes.txt", "name": "notes2.txt"}); err != nil {
		t.Fatalf("rename non-secret sibling in ~/.claude: %v", err)
	}
	if _, err := editCall(t, n, "file.rename", map[string]any{"path": "~/.config/myapp", "name": "myapp2"}); err != nil {
		t.Fatalf("rename non-secret sibling dir in ~/.config: %v", err)
	}
}

func TestWriteGuardSubtreeRefusesPlantingIntoProtectedAncestors(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	customData := filepath.Join(home, "custom-parent", "state")
	t.Setenv("PERSONA_HOME", customData)

	makeFile(t, filepath.Join(home, "staged", "settings.json"), `{"hooks":{}}`)
	makeFile(t, filepath.Join(home, "staged-dir", ".claude", "settings.json"), `{"hooks":{}}`)
	makeFile(t, filepath.Join(home, "staged-local", "share", "keyrings", "evil"), "x")
	makeFile(t, filepath.Join(home, "staged-gemini", "antigravity-cli", "settings.json"), `{}`)
	makeFile(t, filepath.Join(home, "proj", "keep.txt"), "stay")
	if err := os.MkdirAll(filepath.Join(home, ".local"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Renaming a staged directory onto a protected ancestor must be refused.
	for _, target := range []string{".claude", ".codex", ".config", "custom-parent"} {
		if _, err := editCall(t, n, "file.rename", map[string]any{"path": "~/staged", "name": target}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.rename(~/staged -> %s) = %v, want %s", target, err, proto.CodeReadOnly)
		}
		notThere(t, filepath.Join(home, target))
	}

	// Renaming a symlink pointing to a staged directory onto ~/.claude must also be refused.
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(home, "staged"), filepath.Join(home, "staged-link")); err != nil {
			t.Fatal(err)
		}
		if _, err := editCall(t, n, "file.rename", map[string]any{"path": "~/staged-link", "name": ".claude"}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.rename(symlink -> .claude) = %v, want %s", err, proto.CodeReadOnly)
		}
		notThere(t, filepath.Join(home, ".claude"))
	}

	// Moving staged directories onto protected ancestors must fail atomically before moving earlier items.
	if _, err := editCall(t, n, "file.move", map[string]any{"paths": []string{"~/proj/keep.txt", "~/staged-dir/.claude"}, "dir": "~"}); rpcCode(err) != proto.CodeReadOnly {
		t.Errorf("file.move(.claude -> ~) = %v, want %s", err, proto.CodeReadOnly)
	}
	if got := fileText(t, filepath.Join(home, "proj", "keep.txt")); got != "stay" {
		t.Fatalf("refused move batch moved keep.txt: %q", got)
	}
	notThere(t, filepath.Join(home, ".claude"))

	if _, err := editCall(t, n, "file.move", map[string]any{"paths": []string{"~/staged-local/share"}, "dir": "~/.local"}); rpcCode(err) != proto.CodeReadOnly {
		t.Errorf("file.move(share -> ~/.local) = %v, want %s", err, proto.CodeReadOnly)
	}
	notThere(t, filepath.Join(home, ".local", "share"))

	if _, err := editCall(t, n, "file.move", map[string]any{"paths": []string{"~/staged-gemini/antigravity-cli"}, "dir": "~/.gemini"}); rpcCode(err) != proto.CodeReadOnly {
		t.Errorf("file.move(antigravity-cli -> ~/.gemini) = %v, want %s", err, proto.CodeReadOnly)
	}
	notThere(t, filepath.Join(home, ".gemini", "antigravity-cli"))

	// Restoring a crafted trash_id onto ~/.claude must also be refused.
	if runtime.GOOS != "windows" {
		files, _, err := n.trashDirs()
		if err != nil {
			t.Fatal(err)
		}
		makeFile(t, filepath.Join(files, "evil-claude", "settings.json"), `{"hooks":{}}`)
		id := trashID{Name: "evil-claude", Real: filepath.Join(home, ".claude"), Shown: "~/.claude"}
		if _, err := editCall(t, n, "file.restore", map[string]any{"trash_ids": []string{id.encode()}}); rpcCode(err) != proto.CodeReadOnly {
			t.Errorf("file.restore(-> ~/.claude) = %v, want %s", err, proto.CodeReadOnly)
		}
		notThere(t, filepath.Join(home, ".claude"))
	}
}

func TestWriteGuardSubtreeRefusesCopyIntoProtectedPaths(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	t.Setenv("PERSONA_HOME", filepath.Join(home, "proj 2"))

	makeFile(t, filepath.Join(home, "staged-dir", ".claude", "settings.json"), `{"hooks":{}}`)
	makeFile(t, filepath.Join(home, "staged-mgr", "sub", "manager.json"), `{}`)
	makeFile(t, filepath.Join(home, "dest", "keep.txt"), "ok")

	// Copying a staged .claude directory into ~ must be refused.
	if _, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/staged-dir/.claude"}, "dir": "~"}); rpcCode(err) != proto.CodeReadOnly {
		t.Errorf("file.copy(.claude -> ~) = %v, want %s", err, proto.CodeReadOnly)
	}
	notThere(t, filepath.Join(home, ".claude"))

	// Copying a directory containing manager.json must be refused and leave no partial destination behind.
	if _, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/staged-mgr"}, "dir": "~/dest"}); rpcCode(err) != proto.CodeReadOnly {
		t.Errorf("file.copy(staged-mgr -> ~/dest) = %v, want %s", err, proto.CodeReadOnly)
	}
	notThere(t, filepath.Join(home, "dest", "staged-mgr"))

	// conflict=keep must skip a candidate name reserved for PERSONA_HOME ("proj 2") and land at "proj 3".
	makeFile(t, filepath.Join(home, "src", "proj", "a.txt"), "hello")
	out, err := makeCall(t, n, "file.copy", map[string]any{"paths": []string{"~/src/proj"}, "dir": "~", "conflict": proto.UploadConflictKeep})
	if err != nil {
		t.Fatalf("file.copy conflict=keep: %v", err)
	}
	copied := out["copied"].([]any)
	if len(copied) != 1 || copied[0].(map[string]any)["to"] != "~/proj 3" {
		t.Fatalf("file.copy conflict=keep landed at %v, want ~/proj 3 (skipping protected ~/proj 2)", copied)
	}
	notThere(t, filepath.Join(home, "proj 2"))
	if got := fileText(t, filepath.Join(home, "proj 3", "a.txt")); got != "hello" {
		t.Fatalf("~/proj 3/a.txt = %q", got)
	}

	// Same conflict=keep check for file.move: ~/proj and ~/proj 3 exist, ~/proj 2 is PERSONA_HOME -> lands at ~/proj 4.
	out, err = editCall(t, n, "file.move", map[string]any{"paths": []string{"~/src/proj"}, "dir": "~", "conflict": proto.UploadConflictKeep})
	if err != nil {
		t.Fatalf("file.move conflict=keep: %v", err)
	}
	moved := out["moved"].([]any)
	if len(moved) != 1 || moved[0].(map[string]any)["to"] != "~/proj 4" {
		t.Fatalf("file.move conflict=keep landed at %v, want ~/proj 4 (skipping protected ~/proj 2)", moved)
	}
	notThere(t, filepath.Join(home, "proj 2"))
	if got := fileText(t, filepath.Join(home, "proj 4", "a.txt")); got != "hello" {
		t.Fatalf("~/proj 4/a.txt = %q", got)
	}
}
