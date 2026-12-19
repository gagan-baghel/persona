//go:build !windows

package node

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCopyRejectsTopLevelFIFOBeforeTrashingReplaceTarget(t *testing.T) {
	n, home := testNode(t)
	if err := os.MkdirAll(filepath.Join(home, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "dest"), 0o755); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(home, "proj", "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	existing := filepath.Join(home, "dest", "pipe")
	makeFile(t, existing, "keep-me")
	_, err := makeCall(t, n, "file.copy", map[string]any{
		"paths":    []string{"~/proj/pipe"},
		"dir":      "~/dest",
		"conflict": "replace",
	})
	if err == nil {
		t.Fatal("expected top-level FIFO copy to fail")
	}
	if got, rerr := os.ReadFile(existing); rerr != nil || string(got) != "keep-me" {
		t.Fatalf("top-level FIFO rejection disturbed existing destination: got=%q err=%v", string(got), rerr)
	}
}
