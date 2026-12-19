//go:build !windows

package node

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestZipSkipsFIFOWithoutHangingOrInflatingCounts(t *testing.T) {
	n, home := testNode(t)
	dir := filepath.Join(home, "pipedir")
	makeFile(t, filepath.Join(dir, "ok.txt"), "ok")
	fifo := filepath.Join(dir, "named.pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	out, err := makeCall(t, n, "file.zip", map[string]any{
		"paths":        []string{"~/pipedir"},
		"dir":          "~/pipedir",
		"name":         "Pipe.zip",
		"operation_id": "op-zip-fifo",
	})
	if err != nil {
		t.Fatalf("zip with FIFO: %v", err)
	}
	zipPath := filepath.Join(dir, out["name"].(string))
	names := zipNames(t, zipPath)
	if _, exists := names["pipedir/named.pipe"]; exists {
		t.Fatalf("FIFO was included in zip: %v", names)
	}
	if names["pipedir/ok.txt"] != "file:ok" {
		t.Fatalf("missing ok.txt in zip: %v", names)
	}
	if gotFiles, _ := out["files"].(float64); gotFiles != 2 {
		t.Fatalf("out[files] = %v, want 2 (pipedir/ + ok.txt)", out["files"])
	}
	op, ok := n.fileOps.get("op-zip-fifo")
	if !ok || op.FilesDone != 2 || op.FilesTotal != 2 || op.BytesDone != 2 || op.BytesTotal != 2 {
		t.Fatalf("progress with FIFO = %+v (ok=%v), want FilesDone=FilesTotal=2 BytesDone=BytesTotal=2", op, ok)
	}
	// Verify no temp files left behind.
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() != "ok.txt" && e.Name() != "named.pipe" && e.Name() != "Pipe.zip" {
			t.Fatalf("unexpected entry left in pipedir: %s", e.Name())
		}
	}
}
