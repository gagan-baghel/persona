package runtimeextras

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepStaleAgyMCPAliasDirs(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	oldTime := now.Add(-48 * time.Hour)
	freshTime := now.Add(-2 * time.Hour)

	mkDir := func(name string, dirTime, fileTime time.Time) string {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(p, "instructions.md")
		if err := os.WriteFile(f, []byte("schema"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(f, fileTime, fileTime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, dirTime, dirTime); err != nil {
			t.Fatal(err)
		}
		return p
	}

	stalePersona := mkDir("persona_02dd8a54", oldTime, oldTime)
	staleA2A := mkDir("persona_a2a_c487b348", oldTime, oldTime)
	freshAlias := mkDir("persona_19d68ad7", oldTime, freshTime) // old dir mtime, fresh child file -> must keep
	canonical := mkDir("persona", oldTime, oldTime)
	canonicalA2A := mkDir("persona_a2a", oldTime, oldTime)
	desktop := mkDir("persona-desktop", oldTime, oldTime)
	other := mkDir("github_1234abcd", oldTime, oldTime)
	nonHex := mkDir("persona_nothexzz", oldTime, oldTime)

	// Symlink masquerading as a stale alias must never be removed.
	target := t.TempDir()
	symlinkAlias := filepath.Join(root, "persona_deadbeef")
	if err := os.Symlink(target, symlinkAlias); err != nil {
		t.Fatal(err)
	}

	var logged int
	removed := SweepStaleAgyMCPAliasDirs(root, 24*time.Hour, now, func(string, ...any) { logged++ })
	if removed != 2 || logged != 1 {
		t.Fatalf("removed = %d (logged=%d), want 2 (logged=1)", removed, logged)
	}
	for _, gone := range []string{stalePersona, staleA2A} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("expected stale alias %s to be removed, stat err = %v", gone, err)
		}
	}
	for _, kept := range []string{freshAlias, canonical, canonicalA2A, desktop, other, nonHex, symlinkAlias} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("expected %s to be preserved, lstat err = %v", kept, err)
		}
	}
}
