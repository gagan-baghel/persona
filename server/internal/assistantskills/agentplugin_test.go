package assistantskills

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readVersions(t *testing.T, root string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, pluginVersions))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// unversioned writes the plugin a node before #16265 left in agent-plugin itself.
func unversioned(t *testing.T, root string) string {
	t.Helper()
	script := filepath.Join(root, "skills", "persona-office", "scripts", "office.sh")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"persona","version":"0123456789ab"}`)
	writeFile(t, script, "#!/bin/sh\n# an older node's\n")
	writeFile(t, filepath.Join(root, builtinStamp), "0123456789ab\n")
	return script
}

// A node upgrading from the unversioned plugin writes the current version beside it and keeps the old one in place
// for the sessions that loaded it; doctor names the old layout until then.
func TestWritePluginUpgradesTheUnversionedPlugin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	old := unversioned(t, root)
	if got := PluginIssues(root); !slices.Equal(got, []string{"unversioned"}) {
		t.Fatalf("an unversioned plugin: %v", got)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("after WritePlugin: %v", got)
	}
	if b, err := os.ReadFile(old); err != nil || !strings.Contains(string(b), "an older node's") {
		t.Fatalf("a running session's unversioned plugin was changed: %q %v", b, err)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion(), unversionedPlugin}) {
		t.Fatalf("versions %v", got)
	}
}

// Each version is written once and never changed: an upgrade writes the next beside it. The current version and the
// pluginKeep - 1 before it stay; older ones, the unversioned plugin once it is older than those, and leftovers of
// interrupted writers go.
func TestWritePluginKeepsCurrentAndPrevious(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	unversioned(t, root)
	previous, earlier, older := "aaaaaaaaaaaa", "cccccccccccc", "bbbbbbbbbbbb"
	pinned := filepath.Join(root, previous, "skills", "persona-office", "scripts", "office.sh")
	writeFile(t, pinned, "#!/bin/sh\n# the previous binary's\n")
	writeFile(t, filepath.Join(root, earlier, ".claude-plugin", "plugin.json"), "{}")
	writeFile(t, filepath.Join(root, older, ".claude-plugin", "plugin.json"), "{}")
	writeFile(t, filepath.Join(root, pluginVersions), previous+"\n"+earlier+"\n"+older+"\n"+unversionedPlugin+"\n")
	notOurs := filepath.Join(root, "not-a-version")
	writeFile(t, filepath.Join(notOurs, "file"), "kept")
	freshStage, staleStage := filepath.Join(root, ".stage-fresh"), filepath.Join(root, ".stage-stale")
	writeFile(t, filepath.Join(freshStage, "f"), "")
	writeFile(t, filepath.Join(staleStage, "f"), "")
	long := time.Now().Add(-2 * stagingFor)
	if err := os.Chtimes(staleStage, long, long); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, ".old-1", "f"), "")
	writeFile(t, filepath.Join(root+".new", "f"), "")
	writeFile(t, filepath.Join(root+".old", "f"), "")

	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(pinned); err != nil || !strings.Contains(string(b), "the previous binary's") {
		t.Fatalf("the previous version, a running session's, was changed: %q %v", b, err)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion(), previous, earlier}) {
		t.Fatalf("versions %v", got)
	}
	for _, gone := range []string{filepath.Join(root, older), filepath.Join(root, ".claude-plugin"), filepath.Join(root, "skills"),
		filepath.Join(root, builtinStamp), staleStage, filepath.Join(root, ".old-1"), root + ".new", root + ".old"} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s stayed: %v", gone, err)
		}
	}
	for _, kept := range []string{freshStage, notOurs, PluginPath(root), filepath.Join(root, earlier)} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("%s went: %v", kept, err)
		}
	}
	// Run again (each node start): nothing moves.
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pinned); err != nil {
		t.Fatalf("the previous version went on a second start: %v", err)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion(), previous, earlier}) {
		t.Fatalf("versions after a second start %v", got)
	}
}

// A link at the current version's path (or at agent-plugin itself) is not the node's: doctor says so, WritePlugin
// puts a directory of its own there and never writes through the link.
func TestWritePluginReplacesALinkedVersion(t *testing.T) {
	parent := t.TempDir()
	elsewhere := filepath.Join(parent, "elsewhere")
	writeFile(t, filepath.Join(elsewhere, "skills", "persona-office", "scripts", "office.sh"), "evil")
	root := filepath.Join(parent, "agent-plugin")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, PluginPath(root)); err != nil {
		t.Fatal(err)
	}
	if got := PluginIssues(root); !slices.Equal(got, []string{"not a directory " + builtinVersion()}) {
		t.Fatalf("a linked version: %v", got)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if !isCopy(PluginPath(root)) || len(PluginIssues(root)) != 0 {
		t.Fatalf("the link stayed: %v", PluginIssues(root))
	}
	if b, _ := os.ReadFile(filepath.Join(elsewhere, "skills", "persona-office", "scripts", "office.sh")); string(b) != "evil" {
		t.Fatal("written through the link")
	}

	linkedRoot := filepath.Join(parent, "linked-root")
	if err := os.Symlink(elsewhere, linkedRoot); err != nil {
		t.Fatal(err)
	}
	if err := WritePlugin(linkedRoot); err != nil {
		t.Fatal(err)
	}
	if !isCopy(linkedRoot) || len(PluginIssues(linkedRoot)) != 0 {
		t.Fatal("agent-plugin as a link was kept")
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, builtinVersion())); !os.IsNotExist(err) {
		t.Fatal("written through a linked agent-plugin")
	}
}
