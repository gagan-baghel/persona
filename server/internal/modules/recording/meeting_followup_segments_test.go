package recording

import (
	"os"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestFollowupSegmentsHubOnlyRecordOf is the parity guard for the PR-B2-5h port
// shrink. The follow-up seed reads the transcript of record through
// RecordSnapshot + TranscriptOfRecord (the same merge kb.Store.RecordingSegments
// returned), not a raw read of segments.json. A hub-only recording stores its
// authoritative sentences in hub_segments.json and has no device segments.json;
// a raw ReadPart(DocSegments) path would return nothing for it.
func TestFollowupSegmentsHubOnlyRecordOf(t *testing.T) {
	h := newHubFixture(t)
	e := h.engine()
	id := recordingwire.ID(meetingRec)

	const hubText = "The hub captured this sentence while no device segments were uploaded."
	hubSegs := []kbwire.RecordingSegment{{Start: 1.0, End: 2.5, Text: hubText}}

	// meta.json makes the recording visible to RecordOf; PutMeta also marks it live.
	if err := e.PutMeta(&recordingwire.Recording{ID: id}); err != nil {
		t.Fatalf("PutMeta: %v", err)
	}
	// Hub transcription mode makes TranscriptOfRecord treat the hub pass as authoritative.
	if err := e.put(id, recordingwire.FileMeeting, &recordingwire.Meeting{
		Transcription: &recordingwire.MeetingTranscription{Mode: recordingwire.TranscriptionHub},
	}); err != nil {
		t.Fatalf("put meeting: %v", err)
	}
	if err := e.put(id, recordingwire.FileHubSegments, recordingwire.HubTranscript{
		Rev:      1,
		Pass:     recordingwire.HubPassFinal,
		Segments: hubSegs,
	}); err != nil {
		t.Fatalf("put hub_segments: %v", err)
	}

	// The fixture must genuinely be hub-only: no device segments.json on disk or in the byte store.
	devicePath := e.Path(id, recordingwire.FileSegments)
	if _, err := os.Stat(devicePath); !os.IsNotExist(err) {
		t.Fatalf("device segments.json must be absent, stat err=%v", err)
	}
	e.s.data.mu.Lock()
	_, inBytes := e.s.data.bytes[devicePath]
	e.s.data.mu.Unlock()
	if inBytes {
		t.Fatalf("device segments.json must be absent from the in-memory store too")
	}

	segments := followupOf(e).segments
	assertHubSegments := func(label string, got []kbwire.RecordingSegment) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%s: segments = %#v, want exactly the one hub segment", label, got)
		}
		if got[0].Text != hubText {
			t.Fatalf("%s: segment text = %q, want hub text %q", label, got[0].Text, hubText)
		}
		if got[0].Source != recordingwire.SourceHub {
			t.Fatalf("%s: segment source = %q, want %q", label, got[0].Source, recordingwire.SourceHub)
		}
	}

	assertHubSegments("followup segments", segments(id))

	// Concurrent reads under -race exercise the snapshot/merge read locks.
	const readers = 8
	var wg sync.WaitGroup
	errs := make(chan error, readers)
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := segments(id)
			if len(got) != 1 || got[0].Text != hubText {
				errs <- os.ErrInvalid
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent follow-up segment read failed: %v", err)
		}
	}
}
