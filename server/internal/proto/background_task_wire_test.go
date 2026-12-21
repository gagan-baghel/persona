package proto

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestBackgroundTaskKindValid(t *testing.T) {
	want := []BackgroundTaskKind{
		BackgroundTaskKindShell,
		BackgroundTaskKindAgent,
		BackgroundTaskKindMonitor,
		BackgroundTaskKindWorkflow,
	}
	if !reflect.DeepEqual(BackgroundTaskKinds, want) {
		t.Fatalf("BackgroundTaskKinds = %v, want %v", BackgroundTaskKinds, want)
	}
	wantStrings := []string{"shell", "agent", "monitor", "workflow"}
	for i, kind := range BackgroundTaskKinds {
		if string(kind) != wantStrings[i] {
			t.Errorf("BackgroundTaskKinds[%d] = %q, want %q", i, kind, wantStrings[i])
		}
		if !kind.Valid() {
			t.Errorf("known kind %q reported invalid", kind)
		}
	}
	for _, invalid := range []BackgroundTaskKind{"", "stop", "future_kind", "SHELL"} {
		if invalid.Valid() {
			t.Errorf("unknown kind %q reported valid", invalid)
		}
	}
}

func TestBackgroundTaskStatusValid(t *testing.T) {
	want := []BackgroundTaskStatus{
		BackgroundTaskStatusCompleted,
		BackgroundTaskStatusFailed,
		BackgroundTaskStatusStopped,
		BackgroundTaskStatusKilled,
		BackgroundTaskStatusEnded,
	}
	if !reflect.DeepEqual(BackgroundTaskStatuses, want) {
		t.Fatalf("BackgroundTaskStatuses = %v, want %v", BackgroundTaskStatuses, want)
	}
	wantStrings := []string{"completed", "failed", "stopped", "killed", "ended"}
	for i, status := range BackgroundTaskStatuses {
		if string(status) != wantStrings[i] {
			t.Errorf("BackgroundTaskStatuses[%d] = %q, want %q", i, status, wantStrings[i])
		}
		if !status.Valid() {
			t.Errorf("known status %q reported invalid", status)
		}
	}
	for _, invalid := range []BackgroundTaskStatus{"", "running", "timed_out", "COMPLETED"} {
		if invalid.Valid() {
			t.Errorf("unknown status %q reported valid", invalid)
		}
	}
}

func TestBackgroundTaskIDTypes(t *testing.T) {
	idType := reflect.TypeFor[BackgroundTaskID]()
	runType := reflect.TypeFor[WorkflowRunID]()
	if idType == reflect.TypeFor[string]() || runType == reflect.TypeFor[string]() || idType == runType {
		t.Fatalf("ID types must be distinct named string types: id=%v run=%v", idType, runType)
	}
	taskID := BackgroundTaskID("b85polnoj")
	runID := WorkflowRunID("wf_c1d9daf8")
	if taskID.String() != "b85polnoj" || runID.String() != "wf_c1d9daf8" {
		t.Fatalf("unexpected String(): id=%q run=%q", taskID.String(), runID.String())
	}
	idJSON, err := json.Marshal(taskID)
	if err != nil || string(idJSON) != `"b85polnoj"` {
		t.Fatalf("marshal BackgroundTaskID: %s, %v", idJSON, err)
	}
	runJSON, err := json.Marshal(runID)
	if err != nil || string(runJSON) != `"wf_c1d9daf8"` {
		t.Fatalf("marshal WorkflowRunID: %s, %v", runJSON, err)
	}
}

func TestBackgroundTaskJSONRoundTripAndOmitEmpty(t *testing.T) {
	started := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	expires := started.Add(30 * time.Minute)
	ended := started.Add(2 * time.Minute)
	exitZero := 0

	t.Run("minimal running task omits optional fields", func(t *testing.T) {
		task := BackgroundTask{
			ID:        BackgroundTaskID("b1"),
			Kind:      BackgroundTaskKindShell,
			StartedAt: started,
		}
		raw, err := json.Marshal(task)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for _, omitted := range []string{
			"description", "command", "output_file", "expires_at",
			"run_id", "status", "ended_at", "exit_code", "moved_from_foreground", "daemon",
		} {
			if _, ok := fields[omitted]; ok {
				t.Errorf("optional field %q should be omitted: %s", omitted, raw)
			}
		}
		var decoded BackgroundTask
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded, task) {
			t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", decoded, task)
		}
	})

	t.Run("full running and ended tasks round-trip through Session wire encoder", func(t *testing.T) {
		running := BackgroundTask{
			ID:                  BackgroundTaskID("w1"),
			Kind:                BackgroundTaskKindWorkflow,
			Description:         "Run checks",
			Command:             "go test ./...",
			OutputFile:          "/tmp/tasks/w1.output",
			StartedAt:           started,
			ExpiresAt:           &expires,
			RunID:               WorkflowRunID("wf_abc123"),
			MovedFromForeground: true,
		}
		done := BackgroundTask{
			ID:        BackgroundTaskID("b2"),
			Kind:      BackgroundTaskKindShell,
			StartedAt: started,
			Status:    BackgroundTaskStatusCompleted,
			EndedAt:   &ended,
			ExitCode:  &exitZero,
		}
		var sess Session
		sess.SessionID = "s1"
		sess.Background = []BackgroundTask{running, {ID: "service", Kind: BackgroundTaskKindShell, Daemon: true, StartedAt: started}}
		sess.SetBackgroundEnded([]BackgroundTask{done})

		wireBytes, ok := appendSession(nil, &sess)
		if !ok {
			t.Fatal("appendSession fell back to reflect encoder")
		}
		if !backgroundWireCurrent {
			t.Fatal("backgroundWireCurrent is false; update backgroundWireLayout in session_wire.go")
		}
		if bytes.Count(wireBytes, []byte(`"daemon":`)) != 1 || !bytes.Contains(wireBytes, []byte(`"daemon":true`)) {
			t.Fatalf("only the service should carry the daemon flag: %s", wireBytes)
		}
		var decoded Session
		if err := json.Unmarshal(wireBytes, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded.Background, sess.Background) {
			t.Fatalf("Background mismatch:\n got %+v\nwant %+v", decoded.Background, sess.Background)
		}
		if !reflect.DeepEqual(decoded.BackgroundEnded(), sess.BackgroundEnded()) {
			t.Fatalf("BackgroundEnded mismatch:\n got %+v\nwant %+v", decoded.BackgroundEnded(), sess.BackgroundEnded())
		}
	})

	t.Run("unknown enum values round-trip losslessly", func(t *testing.T) {
		raw := `{"id":"u1","kind":"future_kind","started_at":"2026-11-30T12:00:00Z","run_id":"wf_future","status":"timed_out"}`
		var decoded BackgroundTask
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("unmarshal unknown enums failed: %v", err)
		}
		if decoded.ID != BackgroundTaskID("u1") || decoded.RunID != WorkflowRunID("wf_future") {
			t.Fatalf("unexpected IDs: id=%q run=%q", decoded.ID, decoded.RunID)
		}
		if decoded.Kind != BackgroundTaskKind("future_kind") || decoded.Kind.Valid() {
			t.Fatalf("unknown kind: %q valid=%v", decoded.Kind, decoded.Kind.Valid())
		}
		if decoded.Status != BackgroundTaskStatus("timed_out") || decoded.Status.Valid() {
			t.Fatalf("unknown status: %q valid=%v", decoded.Status, decoded.Status.Valid())
		}
		reencoded, err := json.Marshal(decoded)
		if err != nil {
			t.Fatal(err)
		}
		if string(reencoded) != raw {
			t.Fatalf("unknown enum round-trip changed wire bytes:\n got %s\nwant %s", reencoded, raw)
		}

		var sess Session
		sess.SessionID = "s-unknown"
		sess.Background = []BackgroundTask{decoded}
		wireBytes, ok := appendSession(nil, &sess)
		if !ok {
			t.Fatal("appendSession fell back for unknown enum values")
		}
		if !bytes.Contains(wireBytes, []byte(`"kind":"future_kind"`)) || !bytes.Contains(wireBytes, []byte(`"status":"timed_out"`)) {
			t.Fatalf("session wire lost unknown enum values: %s", wireBytes)
		}
	})

	t.Run("non-nil zero EndedAt and ExpiresAt pointers preserve pointer semantics", func(t *testing.T) {
		zero := time.Time{}
		task := BackgroundTask{
			ID:        BackgroundTaskID("z1"),
			Kind:      BackgroundTaskKindMonitor,
			StartedAt: started,
			ExpiresAt: &zero,
			Status:    BackgroundTaskStatusEnded,
			EndedAt:   &zero,
		}
		raw, err := json.Marshal(task)
		if err != nil {
			t.Fatal(err)
		}
		var decoded BackgroundTask
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.ExpiresAt == nil || !decoded.ExpiresAt.IsZero() || decoded.EndedAt == nil || !decoded.EndedAt.IsZero() {
			t.Fatalf("pointer time semantics changed: expires=%v ended=%v", decoded.ExpiresAt, decoded.EndedAt)
		}
	})
}
