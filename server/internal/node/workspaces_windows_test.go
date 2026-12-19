package node

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkspaceResolveJunctionDirectory(t *testing.T) {
	home := filepath.Join(t.TempDir(), "用户")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	assistant := filepath.Join(target, "assistant")
	if err := os.Mkdir(assistant, 0o700); err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(assistant)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".persona")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("no junctions here: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })

	n := &Node{home: home}
	w, err := n.resolveWorkspace(filepath.Join(link, "assistant"), false)
	if err != nil {
		t.Fatalf("resolveWorkspace: %v", err)
	}

	// EvalSymlinks may fail on the junction (#28163) or return it unresolved.
	// Use os.SameFile to check that either case yields a usable workspace.
	for _, field := range []struct{ name, path string }{
		{"Cwd", w.Cwd},
		{"ID", w.ID},
		{"SourceID", w.SourceID},
	} {
		got, err := os.Stat(field.path)
		if err != nil {
			t.Fatalf("stat workspace %s %q: %v", field.name, field.path, err)
		}
		if !got.IsDir() || !os.SameFile(got, want) {
			t.Fatalf("workspace %s %q does not name target directory %q", field.name, field.path, assistant)
		}
	}

	if err := os.WriteFile(filepath.Join(target, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "missing"} {
		if got := openWorkspaceDirectory(filepath.Join(link, name)); got != "" {
			t.Errorf("handle fallback accepted %q as a directory: %q", name, got)
		}
	}
}
