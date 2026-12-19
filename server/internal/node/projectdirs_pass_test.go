package node

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestProjectDirsInPassMemoized pins the per-list sharing that keeps a rebuild
// from re-running existingClaudeDirs discovery once per row (#27051).
func TestProjectDirsInPassMemoized(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude", "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home, dir: filepath.Join(home, "node"), paths: map[string]string{}, cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return map[int]procEnv{} }

	p := newCodexListPass()
	d1 := n.projectDirsIn(p)
	if !p.claudeProjectDirsSet {
		t.Fatal("projectDirsIn did not mark the pass cache")
	}
	if len(d1) == 0 {
		t.Fatal("expected at least the default projects dir")
	}
	d2 := n.projectDirsIn(p)
	if !reflect.DeepEqual(d1, d2) {
		t.Fatalf("cached project dirs differ: %v vs %v", d1, d2)
	}
	if reflect.ValueOf(d1).Pointer() != reflect.ValueOf(d2).Pointer() {
		t.Fatal("projectDirsIn recomputed the slice instead of reusing the pass cache")
	}

	// A nil pass behaves like the uncached call.
	if got := n.projectDirsIn(nil); len(got) != len(d1) {
		t.Fatalf("nil pass returned %d dirs, want %d", len(got), len(d1))
	}
}
