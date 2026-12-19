//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Seed both files of an existing recording, including older versions for repair and retention tests.
func putMeetingMinutes(t *testing.T, e *testEngine, id string, m recordingwire.Minutes) {
	t.Helper()
	recordingNow(t, e, id)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.core.WriteFile(e.core.Path(recordingwire.ID(id), recordingwire.FileMinutes), append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := e.core.WriteFile(e.core.Path(recordingwire.ID(id), recordingwire.FileMinutesMarkdown), []byte(strings.TrimSpace(m.Markdown)+"\n")); err != nil {
		t.Fatal(err)
	}
}

// changeRecording rewrites recording id's meta.json with fn applied.
func changeRecording(t *testing.T, e *testEngine, id string, fn func(r *recordingwire.Recording)) {
	t.Helper()
	changeRecordingMeta(t, e, id, fn)
}

// markPrivate sets recording id's private mark.
func markPrivate(t *testing.T, e *testEngine, id string, private bool) {
	t.Helper()
	if _, err := e.SetPrivate(id, private); err != nil {
		t.Fatalf("mark %s: %v", id, err)
	}
}

func changeRecordingMeta(t *testing.T, e *testEngine, id string, fn func(r *recordingwire.Recording)) {
	t.Helper()
	r := recordingNow(t, e, id)
	fn(r)
	if err := e.core.PutMeta(r); err != nil {
		t.Fatal(err)
	}
}
