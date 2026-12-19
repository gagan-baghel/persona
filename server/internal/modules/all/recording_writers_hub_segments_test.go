//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// HubTranscriptPut stores the hub's sentences and renders transcript.md from the transcript of record; detail.segments
// carry their source, chars count the record, search finds the hub's text (never in hub_segments.json itself); a
// later upload renders it from both again; a live pass never replaces a final one; refused when the recording is not
// transcribed on the hub, deleted or trimmed.
func TestHubTranscriptPut(t *testing.T) {
	now := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	start := now.Add(-time.Hour)
	e, _ := hubEngine(t, nil)
	if _, err := e.HubTranscriptPut(recID, recordingwire.HubPassLive, nil); !errors.Is(err, kbwire.ErrNotFound) {
		t.Fatalf("no upload: %v", err)
	}
	putRecording(t, e, recID, hubUpload(1, start, false, nil, "手机一", "手机二", "手机三"), now)
	if _, err := e.HubTranscriptPut(recID, "replay", nil); !errors.Is(err, recordingwire.ErrBadRecording) {
		t.Fatalf("bad pass: %v", err)
	}
	if h, err := e.HubTranscript(recID); err != nil || h.Rev != 0 || h.Segments == nil || len(h.Segments) != 0 {
		t.Fatalf("none yet %+v %v", h, err)
	}
	rev, err := e.HubTranscriptPut(recID, recordingwire.HubPassLive, []kbwire.RecordingSegment{
		hseg(20.5, 29, "zebrapricing 下周 revisit"), hseg(0, 4, "我们先把\nexport cap   保持在 4 MB。"), hseg(4.5, 9, "Bo owns it."), hseg(12, 12, "  "),
		{Start: 13, End: 14, Text: "x", Source: recordingwire.SourceDevice},
	})
	if err != nil || rev != 1 {
		t.Fatalf("put %d %v", rev, err)
	}
	h, _ := e.HubTranscript(recID)
	if h.Pass != recordingwire.HubPassLive || len(h.Segments) != 4 || h.Segments[0].Text != "我们先把 export cap 保持在 4 MB。" || h.Segments[3].Source != recordingwire.SourceHub {
		t.Fatalf("stored %+v", h)
	}
	md := readFile(t, e, recID, "transcript.md")
	for _, want := range []string{"我们先把 export cap 保持在 4 MB。", "Bo owns it.", "手机二", "zebrapricing"} {
		if !strings.Contains(md, want) {
			t.Errorf("transcript.md lacks %q:\n%s", want, md)
		}
	}
	for _, gone := range []string{"手机一", "手机三"} {
		if strings.Contains(md, gone) {
			t.Errorf("transcript.md says %q twice:\n%s", gone, md)
		}
	}
	d, err := e.Get(recordingwire.KindRecording, recID, 20000)
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, sg := range d.Segments {
		sources = append(sources, sg.Source)
	}
	if !slices.Equal(sources, []string{recordingwire.SourceHub, recordingwire.SourceHub, recordingwire.SourceDevice, recordingwire.SourceHub, recordingwire.SourceHub}) || !strings.Contains(d.Recent, "zebrapricing") {
		t.Fatalf("detail segments %+v", d.Segments)
	}
	raw, _ := json.Marshal(d.Segments[0])
	if !strings.Contains(string(raw), `"source":"hub"`) {
		t.Fatalf("wire %s", raw)
	}
	record := kb.TranscriptOfRecord(true, []kbwire.RecordingSegment{hseg(0, 9, "手机一"), hseg(10, 19, "手机二"), hseg(20, 29, "手机三")}, h.Segments)
	if r := recordingNow(t, e, recID); r.Chars != recordingwire.RecordChars(record) || r.Segments != 3 {
		t.Fatalf("chars %d segments %d, want %d", r.Chars, r.Segments, recordingwire.RecordChars(record))
	}
	if got, err := e.RecordOf(recID); err != nil || !slices.Equal(got, d.Segments) {
		t.Fatalf("record of %+v %v", got, err)
	}
	if got := e.Store.RecordingSegments(recID); !slices.Equal(got, d.Segments) {
		t.Fatalf("follow-up seed %+v", got)
	}
	// Searched in transcript.md, never in hub_segments.json.
	hits := e.Search("zebrapricing", true, 40)
	if len(hits) != 1 || hits[0].Path != "recordings/"+recID+"/transcript.md" {
		t.Fatalf("search %+v", hits)
	}
	if found := e.Find("zebrapricing", 10); len(found) != 1 || found[0].Hits[0].Path != "recordings/"+recID+"/transcript.md" {
		t.Fatalf("find %+v", found)
	}

	// A later upload renders from both again: the phone's new line where the hub has none.
	putRecording(t, e, recID, hubUpload(2, start, false, nil, "手机一", "手机二", "手机三", "手机四"), now)
	if md := readFile(t, e, recID, "transcript.md"); !strings.Contains(md, "手机四") || !strings.Contains(md, "zebrapricing") || strings.Contains(md, "手机一") {
		t.Fatalf("after the upload:\n%s", md)
	}
	if h, _ := e.HubTranscript(recID); h.Rev != 1 {
		t.Fatalf("the upload changed the hub's transcript: %+v", h)
	}

	// The final pass replaces it; a late live flush never replaces the final one.
	if rev, err := e.HubTranscriptPut(recID, recordingwire.HubPassFinal, []kbwire.RecordingSegment{hseg(0, 30, "final words")}); err != nil || rev != 2 {
		t.Fatalf("final %d %v", rev, err)
	}
	if _, err := e.HubTranscriptPut(recID, recordingwire.HubPassLive, []kbwire.RecordingSegment{hseg(0, 1, "late")}); !errors.Is(err, recordingwire.ErrTranscriptionFinal) {
		t.Fatalf("live after final: %v", err)
	}
	if md := readFile(t, e, recID, "transcript.md"); !strings.Contains(md, "final words") || strings.Contains(md, "zebrapricing") || !strings.Contains(md, "手机四") {
		t.Fatalf("final transcript.md:\n%s", md)
	}

	// Device mode, a delete, the trim.
	const dev, trimmed = "5b6c3f4a-1d2e-4f80-9a1b-2c3d4e5f6a7b", "6c7d4e5b-2e3f-4a91-8b2c-3d4e5f6a7b8c"
	u := meetingUpload(1, start, "一句")
	u.SetTranscription(recordingwire.TranscriptionDevice, nil)
	putRecording(t, e, dev, u, now)
	if _, err := e.HubTranscriptPut(dev, recordingwire.HubPassLive, []kbwire.RecordingSegment{hseg(0, 1, "x")}); !errors.Is(err, recordingwire.ErrNotHub) {
		t.Fatalf("device: %v", err)
	}
	putRecording(t, e, trimmed, hubUpload(1, start, true, nil, "一句"), now)
	putMeetingMinutes(t, e, trimmed, recordingwire.Minutes{Version: 1, Title: "Design review", When: "w"})
	trimRecording(t, e, trimmed, now)
	if _, err := e.HubTranscriptPut(trimmed, recordingwire.HubPassFinal, []kbwire.RecordingSegment{hseg(0, 1, "x")}); !errors.Is(err, kbwire.ErrNotFound) {
		t.Fatalf("trimmed: %v", err)
	}
	if _, err := e.DeleteRecording(recID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.HubTranscriptPut(recID, recordingwire.HubPassFinal, []kbwire.RecordingSegment{hseg(0, 1, "x")}); !errors.Is(err, kbwire.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if _, err := e.HubTranscript(recID); !errors.Is(err, recordingwire.ErrRecordingDeleted) {
		t.Fatalf("read deleted: %v", err)
	}
}

// The hub's sentences alone count as text: a meeting whose phone wrote nothing gets chars, so minutes are planned
// (G4 "has text"); the trim takes hub_segments.json with the transcript.
func TestHubTranscriptCountsAsText(t *testing.T) {
	now := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	e, _ := hubEngine(t, nil)
	putRecording(t, e, recID, hubUpload(1, now.Add(-time.Hour), true, nil), now)
	if r := recordingNow(t, e, recID); r.Chars != 0 || r.MinutesState != "" {
		t.Fatalf("no text yet %+v", r)
	}
	if _, err := e.HubTranscriptPut(recID, recordingwire.HubPassLive, []kbwire.RecordingSegment{hseg(0, 4, "Bo owns the vendor follow-up.")}); err != nil {
		t.Fatal(err)
	}
	if r := recordingNow(t, e, recID); r.Chars != len("Bo owns the vendor follow-up.") || r.MinutesState != recordingwire.MinutesPending {
		t.Fatalf("hub text %+v", r)
	}
	// The next upload (the phone still has nothing) keeps counting the hub's.
	putRecording(t, e, recID, hubUpload(2, now.Add(-time.Hour), true, nil), now)
	if r := recordingNow(t, e, recID); r.Chars == 0 {
		t.Fatal("an upload forgot the hub's text")
	}
	putMeetingMinutes(t, e, recID, recordingwire.Minutes{Version: 1, Title: "Design review", When: "w"})
	trimRecording(t, e, recID, now)
	if names := recordingFileNames(t, e, recID); slices.Contains(names, hubSegmentsFile) {
		t.Fatalf("the trim kept %v", names)
	}
}

// A crash between hub_segments.json and transcript.md (or meta.json) leaves the transcript behind: the next retention
// pass renders it again and counts its characters.
func TestHubTranscriptRepairedByRetention(t *testing.T) {
	now := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	e, _ := hubEngine(t, nil)
	putRecording(t, e, recID, hubUpload(1, now.Add(-time.Hour), false, nil, "手机一"), now)
	raw, _ := json.Marshal(recordingwire.HubTranscript{Rev: 1, Pass: recordingwire.HubPassLive, Segments: []kbwire.RecordingSegment{{Start: 0, End: 9, Text: "quokkaword spoken", Source: recordingwire.SourceHub}}})
	if err := e.core.WriteDurable(e.Store.Path(recordingwire.KindRecording, recID, hubSegmentsFile), raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, e, recID, "transcript.md"), "quokkaword") {
		t.Fatal("set-up")
	}
	e.PruneRecordings(now)
	if md := readFile(t, e, recID, "transcript.md"); !strings.Contains(md, "quokkaword") || strings.Contains(md, "手机一") {
		t.Fatalf("not mended:\n%s", md)
	}
	if r := recordingNow(t, e, recID); r.Chars != len([]rune("quokkaword spoken")) {
		t.Fatalf("chars %d", r.Chars)
	}
	if hits := e.Search("quokkaword", true, 10); len(hits) != 1 {
		t.Fatalf("search %+v", hits)
	}
}

func hseg(start, end float64, text string) kbwire.RecordingSegment {
	return kbwire.RecordingSegment{Start: start, End: end, Text: text}
}
