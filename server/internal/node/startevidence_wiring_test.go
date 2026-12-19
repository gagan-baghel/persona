package node

import (
	"os"
	"path/filepath"
	"testing"
)

// End-to-end wiring: a Codex start that fails must leave a start-evidence bundle under Node.dir carrying the pane and
// record, so the self-deleting agent-start script is not the only trace (#21297). Removing the saveStartEvidence call
// from startCodex leaves the directory empty and fails this test.
func TestCodexFailedStartWritesEvidenceBundle(t *testing.T) {
	n, _ := stalledCodexNode(t)

	_, err := request(t, n, "session.start", map[string]any{"cwd": "~/proj", "launcher": "codex", "prompt": "do the task"})
	if err == nil {
		t.Fatal("expected the stalled fixture start to fail")
	}

	root := filepath.Join(n.dir, startEvidenceDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("start-evidence dir was not created at %s: %v", root, err)
	}
	if len(entries) == 0 {
		t.Fatal("failed Codex start wrote no evidence bundle")
	}
	bundle := filepath.Join(root, entries[0].Name())
	if b, err := os.ReadFile(filepath.Join(bundle, "record.json")); err != nil || len(b) == 0 {
		t.Fatalf("bundle record.json missing: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(bundle, "pane.txt")); err != nil {
		t.Fatalf("bundle pane.txt missing: %v", err)
	}
}
