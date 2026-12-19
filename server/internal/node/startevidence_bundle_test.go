package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A failed start preserves the self-deleting script and pane capture in a 0700 bundle with a parseable record
// (#21297). Reverting the saveStartEvidence call makes the bundle directory empty and this test red.
func TestSaveStartEvidenceWritesBundle(t *testing.T) {
	n, _ := testNode(t)
	n.dir = filepath.Join(t.TempDir(), ".persona")

	script := []byte("command rm -f -- /x/agent-start-1.sh\ncodex -- do thing\n")
	dir := n.saveStartEvidence(startEvidenceRecord{
		Engine: "Codex", Pane: "wRJ:p1", Workspace: "wRJ", Cwd: "/tmp/proj", Code: "agent_start_stalled",
		Error: "Codex exited during startup",
	}, "/x/agent-start-1.sh", script, "Trust this folder?")

	if dir == "" {
		t.Fatal("no evidence directory returned")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("bundle dir: %v %v", fi, err)
	} else if !permIs(fi, 0o700) {
		t.Fatalf("bundle dir perm = %o, want 0700", fi.Mode().Perm())
	}
	if b, err := os.ReadFile(filepath.Join(dir, "agent-start-1.sh")); err != nil || string(b) != string(script) {
		t.Fatalf("preserved script: %v %q", err, b)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "pane.txt")); err != nil || string(b) != "Trust this folder?" {
		t.Fatalf("preserved pane: %v %q", err, b)
	}
	rb, err := os.ReadFile(filepath.Join(dir, "record.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec startEvidenceRecord
	if err := json.Unmarshal(rb, &rec); err != nil {
		t.Fatalf("record json: %v\n%s", err, rb)
	}
	if rec.Engine != "Codex" || rec.Pane != "wRJ:p1" || rec.Code != "agent_start_stalled" || rec.ScriptKind != "file" {
		t.Fatalf("record lost fields: %+v", rec)
	}
}

// With no Node.dir the evidence helper is a safe no-op rather than panicking or writing to the cwd.
func TestSaveStartEvidenceWithoutDirIsNoop(t *testing.T) {
	var n *Node
	if got := n.saveStartEvidence(startEvidenceRecord{}, "a.sh", []byte("x"), "s"); got != "" {
		t.Fatalf("nil Node returned %q", got)
	}
	n = &Node{}
	if got := n.saveStartEvidence(startEvidenceRecord{}, "a.sh", []byte("x"), "s"); got != "" {
		t.Fatalf("empty dir returned %q", got)
	}
}

// Only the newest startEvidenceMaxBundles bundles survive pruning.
func TestPruneStartEvidenceCapsBundles(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-time.Hour)
	var names []string
	for i := range startEvidenceMaxBundles + 3 {
		d := filepath.Join(root, "b"+string(rune('a'+i%26))+string(rune('0'+i/26)))
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		when := old.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(d, when, when)
		names = append(names, d)
	}
	pruneStartEvidence(root, startEvidenceMaxBundles)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != startEvidenceMaxBundles {
		t.Fatalf("kept %d bundles, want %d", len(entries), startEvidenceMaxBundles)
	}
	// The three oldest (i=0,1,2) must be the ones removed.
	for _, d := range names[:3] {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("old bundle %s should have been pruned", filepath.Base(d))
		}
	}
	if _, err := os.Stat(names[len(names)-1]); err != nil {
		t.Fatalf("newest bundle must survive: %v", err)
	}
}

func TestSafeEvidenceToken(t *testing.T) {
	if got := safeEvidenceToken("wRJ:p1"); got != "wRJ_p1" {
		t.Fatalf("token = %q", got)
	}
	if got := safeEvidenceToken("///"); got != "pane" {
		t.Fatalf("empty token fallback = %q", got)
	}
}
