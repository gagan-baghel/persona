package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/osproc"
)

func TestSpoolKeepsOrderBoundsAndPersists(t *testing.T) {
	defer func(n, b int) { spoolMost, spoolBytesMost = n, b }(spoolMost, spoolBytesMost)
	spoolMost = 3
	path := filepath.Join(t.TempDir(), SpoolFile)
	sp := OpenSpool(path)
	for i := range 5 {
		dropped, err := sp.Add(spoolEntry{ID: string(rune('a' + i)), At: time.Now(), Kind: "hook"})
		if want := min(1, max(0, i-2)); err != nil || dropped != want {
			t.Fatalf("add %d: dropped %d %v", i, dropped, err)
		}
	}
	var ids []string
	for _, e := range OpenSpool(path).Load() { // a new process reads what the last one kept
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, "") != "cde" {
		t.Fatalf("kept %v, want the 3 newest in order", ids)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("spool file: %v %v", fi, err)
	}
	spoolBytesMost = 400
	big := nodeclient.Request{Kind: "hook", Input: json.RawMessage(`"` + strings.Repeat("x", 150) + `"`)}
	_, _ = sp.Add(spoolEntry{ID: "f", Kind: "hook", Request: big})
	_, _ = sp.Add(spoolEntry{ID: "g", Kind: "hook", Request: big})
	if got := sp.Load(); len(got) == 0 || got[len(got)-1].ID != "g" {
		t.Fatalf("by size: %+v", got)
	}
	for _, e := range sp.Load() {
		_ = sp.remove(e.ID)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("an empty spool leaves no file: %v", err)
	}
}

// A torn last line (a crash in an append) makes the next add rewrite the file, which leaves the torn line out.
func TestSpoolAddAfterATornLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), SpoolFile)
	sp := OpenSpool(path)
	if _, err := sp.Add(spoolEntry{ID: "a", Kind: "hook"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"id":"b","ki`)
	_ = f.Close()
	if _, err := sp.Add(spoolEntry{ID: "c", Kind: "hook"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"); len(lines) != 2 || !strings.Contains(lines[0], `"a"`) || !strings.Contains(lines[1], `"c"`) {
		t.Fatalf("spool file %q, want the entries a and c, one per line", b)
	}
}

func TestSpoolFaults(t *testing.T) {
	// 1. Truncated lines and invalid JSON
	dir := t.TempDir()
	path := filepath.Join(dir, SpoolFile)
	corruptContent := strings.Join([]string{
		`{"id":"e1","kind":"notify"}`,
		`{"id":"e2", truncated`,
		`not-even-json`,
		`{"id":"e3","kind":"notify"}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(corruptContent), 0o600); err != nil {
		t.Fatal(err)
	}

	var logs []string
	sp := OpenSpool(path)
	sp.logf = func(format string, args ...any) {
		logs = append(logs, strings.TrimSpace(format))
	}
	entries, _, err := sp.loadLocked()
	if err != nil {
		t.Fatalf("loadLocked: %v", err)
	}
	if len(entries) != 2 || entries[0].ID != "e1" || entries[1].ID != "e3" {
		t.Fatalf("entries = %+v, want e1 and e3", entries)
	}
	if len(logs) == 0 {
		t.Fatal("expected bad lines to be logged")
	}

	// 2. Unreadable / permission denied file
	if osproc.PosixFileMode && os.Getuid() != 0 { // root reads a 0o000 file; so does Windows, where it is only read-only
		unreadable := filepath.Join(dir, "unreadable.jsonl")
		if err := os.WriteFile(unreadable, []byte(`{"id":"e1"}`), 0o000); err != nil {
			t.Fatal(err)
		}
		if _, _, err := OpenSpool(unreadable).loadLocked(); err == nil {
			t.Fatal("expected permission error on unreadable file, got nil")
		}
	}
}

// Standby appends to the spool, and a replay takes what it handed over out of the file SpoolRemoveEvery entries at a
// time and once at the end: neither rewrites the whole file for every entry.
func TestSpoolWritesInBatches(t *testing.T) {
	sp := OpenSpool(filepath.Join(t.TempDir(), SpoolFile))
	const kept = 150
	for i := range kept {
		if _, err := sp.Add(spoolEntry{ID: strconv.Itoa(i), At: time.Now(), Kind: "hook", Request: nodeclient.Request{Input: json.RawMessage(`{}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	if sp.rewrites != 1 {
		t.Fatalf("filling the spool rewrote it %d times, want 1 (the first add makes the file, the rest append)", sp.rewrites)
	}
	sp.rewrites = 0
	ready := make(chan struct{})
	close(ready)
	count := 0
	replay := Replay{ahead: &ReplayAhead{}, ownPane: func(s string) string { return s }, observe: func(nodeclient.Request, hookwire.Input, time.Time) (string, bool) { return "", true }, send: func(event) error { count++; return nil }, logf: t.Logf}
	replay.Run(context.Background(), sp, make(chan struct{}), ready, nil)
	if want := (kept + SpoolRemoveEvery - 1) / SpoolRemoveEvery; sp.rewrites != want {
		t.Fatalf("the replay rewrote the spool %d times, want %d", sp.rewrites, want)
	}
	if left := sp.Load(); len(left) != 0 {
		t.Fatalf("%d left in the spool", len(left))
	}
	if count != kept {
		t.Fatalf("sent %d", count)
	}
}

func TestReplayOnlyObservesEachPermissionOnce(t *testing.T) {
	sp := OpenSpool(filepath.Join(t.TempDir(), SpoolFile))
	in := hookwire.Input{SessionID: decidedSession, HookEventName: "PermissionRequest", ToolName: "Bash", ToolInput: hookwire.Payload(`{"command":"private"}`)}
	raw, _ := json.Marshal(in)
	entry := NewEntry("once", time.Now(), "hook", nodeclient.Request{Kind: "hook", Input: raw, Attempt: "live", WriteBoundary: true})
	for range 2 {
		if _, err := sp.Add(entry); err != nil {
			t.Fatal(err)
		}
	}
	var seen []event
	r := Replay{questions: &Questions{}, ahead: &ReplayAhead{}, ownPane: func(s string) string { return s }, observe: func(nodeclient.Request, hookwire.Input, time.Time) (string, bool) { return "", true }, send: func(e event) error { seen = append(seen, e); return nil }, logf: t.Logf}
	ready := make(chan struct{})
	close(ready)
	r.Run(t.Context(), sp, make(chan struct{}), ready, nil)
	if len(seen) != 1 || seen[0].SpoolID != "once" || len(sp.Load()) != 0 {
		t.Fatalf("observations: %+v", seen)
	}
	data, _ := json.Marshal(seen[0])
	if bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte("allow")) {
		t.Fatalf("authorization leaked into replay: %s", data)
	}
}
