package botmuxhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStampStableAndChanges(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "botmux")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	if got := stamp(""); got != "" {
		t.Fatalf("empty bin stamp = %q, want empty", got)
	}
	if got := stamp(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("missing bin stamp = %q, want empty", got)
	}

	first := stamp(bin)
	if first == "" {
		t.Fatal("expected non-empty stamp for existing bin")
	}
	if again := stamp(bin); again != first {
		t.Fatalf("stamp unstable for unchanged file: %q vs %q", first, again)
	}
	if !strings.HasPrefix(first, filepath.Clean(bin)+"\x00") {
		t.Fatalf("stamp should key on the clean path, got %q", first)
	}

	// Replacing the content changes size (and/or mtime), so the stamp changes.
	if err := os.WriteFile(bin, []byte("a much longer replacement contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := stamp(bin); got == first {
		t.Fatal("stamp did not change after the CLI file was replaced")
	}
}

// A symlink that is retargeted to a different target must change the stamp via
// the followed target's metadata, even without EvalSymlinks in the hot path.
func TestStampFollowsRetargetedSymlink(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "botmux-v1")
	b := filepath.Join(dir, "botmux-v2")
	if err := os.WriteFile(a, []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("two-much-longer"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "botmux")
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	first := stamp(link)
	if first == "" {
		t.Fatal("expected stamp for symlinked bin")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	if got := stamp(link); got == first {
		t.Fatal("stamp did not change after symlink was retargeted to a different file")
	}
}
