package rexcli

import (
	"context"
	"slices"
	"testing"
)

func TestProgramStatuses(t *testing.T) {
	wantArgs := []string{"--autostart=false", "block", "call", "-s", "session:1", "-b", "block:1", "program_status"}
	c := NewWith(func() string { return "rex" }, func(_ context.Context, _ string, _ []byte, args ...string) ([]byte, error) {
		if !slices.Equal(args, wantArgs) {
			t.Errorf("args = %q, want %q", args, wantArgs)
		}
		// The preview.13 response shape, with fixture process information.
		return []byte(`{"records":[
			{"state":"blocked","kind":"permission","app":"codex","effective_app":"codex","msg":"Approve?","updated_at":"2026-01-01T00:00:00Z","owner":{"pid":42,"name":"codex"}},
			{"id":"task","state":"working","progress":25,"effective_app":"codex","title":"Task","owner":{"pid":42,"name":"codex"}},
			{"id":"future","state":"future","kind":"future","owner":null},
			{"id":"error","state":"error"}
		]}`), nil
	})
	records, err := c.ProgramStatuses(t.Context(), "session:1", "block:1")
	if err != nil || len(records) != 4 {
		t.Fatalf("ProgramStatuses = %v, %v", records, err)
	}
	root, child, future, failed := records[0], records[1], records[2], records[3]
	if root.App() != "codex" || !root.State().Blocked() || root.Kind().String() != "permission" || root.Message() != "Approve?" {
		t.Errorf("root = %+v", root)
	}
	if child.App() != "codex" || !child.State().Working() {
		t.Errorf("child = %+v", child)
	}
	if future.State() != (ProgramState{}) || future.Kind() != (BlockedKind{}) || failed.State().value != stateError {
		t.Errorf("future = %+v, failed = %+v", future, failed)
	}
	for _, p := range []*Proc{nil, {pid: 41, name: "codex"}, {pid: 42, name: "bash"}} {
		if root.OwnedBy(p) {
			t.Errorf("mismatched foreground %v owns root", p)
		}
	}
	p := &Proc{pid: 42, name: "codex"}
	if !root.OwnedBy(p) || future.OwnedBy(p) {
		t.Error("root must match its live owner and a record without an owner must not match")
	}
}

func TestParseProgramStatusEvents(t *testing.T) {
	changed, ok := parseEvent([]byte(`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","creator_name":"com.superlogical.terminal","name":"program_status_changed","payload":{"id":"","record":{"state":"blocked","app":"codex","kind":"permission"},"reason":"report"}}}}}`))
	if !ok || changed.SessionID() != "session:1" || changed.BlockID() != "block:1" {
		t.Fatalf("changed = %+v, %v", changed, ok)
	}
	if id, state, ok := changed.ProgramStatusChange(); !ok || id != (StatusRecordID{}) || !state.Blocked() {
		t.Fatalf("change = %v, %v, %v", id, state, ok)
	}
	removed, ok := parseEvent([]byte(`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","creator_name":"com.superlogical.terminal","name":"program_status_removed","payload":{"ids":["","task"],"reason":"clear"}}}}}`))
	if !ok || !slices.Equal(removed.RemovedProgramStatuses(), []StatusRecordID{{}, {value: "task"}}) {
		t.Fatalf("removed = %+v, %v", removed, ok)
	}
	malformed, _ := parseEvent([]byte(`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","name":"program_status_changed","payload":{"record":{"state":"working"}}}}}}`))
	if _, _, ok := malformed.ProgramStatusChange(); ok {
		t.Fatal("absent ID treated as root")
	}
}
