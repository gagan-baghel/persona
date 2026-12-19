//go:build windows

package node

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgyPresenceWindowsNeedsProcessEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), agyTestID+".lock")
	if got := agyPresenceLockState(path); got != agyLockMissing {
		t.Fatalf("missing lock: got %d, want missing", got)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := agyPresenceLockState(path); got != agyLockUnprobed {
		t.Fatalf("presence file: got %d, want process evidence", got)
	}
	if got := agyPresenceLockState(path + "\x00"); got != agyLockUnknown {
		t.Fatalf("failed stat: got %d, want unknown", got)
	}
}
