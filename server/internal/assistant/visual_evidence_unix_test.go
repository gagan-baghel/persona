//go:build unix && (!assistant_shard || assistant_repo_pr)

package assistant

import (
	"path/filepath"
	"syscall"
	"testing"
)

// TestVisualEvidenceLocalFIFONeverBlocks verifies that a named pipe (FIFO) placed inside
// visualEvidenceRoot with a .png extension is rejected immediately without blocking open/read.
func TestVisualEvidenceLocalFIFONeverBlocks(t *testing.T) {
	root := t.TempDir()
	fifoPath := filepath.Join(root, "hang-pipe.png")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	_, _, code, err := readContainedLocalImage(root, "hang-pipe.png")
	if err == nil || code != "invalid_path" {
		t.Fatalf("readContainedLocalImage(FIFO) = (code=%q, err=%v), want (invalid_path, non-nil)", code, err)
	}
}
