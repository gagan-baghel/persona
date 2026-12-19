//go:build !persona_without_recording && !persona_core_only

package all_test

// End-to-end regression for PR-B2-5a.5 (Tracking #34719), P1: when a book file
// exists but cannot be read (a directory placeholder triggers a stable EISDIR for
// every user, including root), the writers' read and read-modify-write entry
// points must fail closed with kbdoc.CodeUnavailable instead of treating the book
// as empty and overwriting the stored entries and high-water marks. The tests
// run the real KB engine and real writers over a temp store with -race.

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// snapshotDomainFiles reads every regular file under the domain directory into a
// relative-path -> bytes map. Directory placeholders are skipped.
func snapshotDomainFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = raw
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot domain files: %v", err)
	}
	return out
}

// replaceWithDir removes the regular file at path and creates a directory there so
// subsequent reads fail with EISDIR.
func replaceWithDir(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("mkdir placeholder %s: %v", path, err)
	}
}

func assertUnavailable(t *testing.T, op string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error for unreadable book, got nil", op)
	}
	if code := kbdoc.ErrorCodeOf(err); code != kbdoc.CodeUnavailable {
		t.Fatalf("%s: code = %q, want %s; err=%v", op, code, kbdoc.CodeUnavailable, err)
	}
}

func TestWritersUnreadablePhotosBookFailClosedAndProtectsState(t *testing.T) {
	e := goldenEngine(t, nil)
	start := time.Date(2026, 12, 18, 12, 0, 0, 0, goldenZone)
	photoMeeting(t, e, recID, start)
	addPhoto(t, e, recID, photoUpload(1, 1, "", "kept"), false)

	domainDir := e.Store.Path(recordingwire.KindRecording, recID)
	photosPath := filepath.Join(domainDir, "photos.json")

	// Fault state established after a successful book write; this is the
	// baseline the failed operations must leave untouched.
	replaceWithDir(t, photosPath)
	before := snapshotDomainFiles(t, domainDir)

	if _, _, err := e.Photos(recID); err == nil {
		t.Fatal("Photos with directory photos.json must error, not return an empty book")
	} else {
		assertUnavailable(t, "Photos", err)
	}

	// PhotoAdd must abort at the read before assigning a number or writing an
	// attachment/book.
	_, _, err := e.PhotoAdd(recID, photoUpload(2, 2, "", "new"), false)
	assertUnavailable(t, "PhotoAdd", err)

	// The fault placeholder survives and no file was created or changed.
	if info, err := os.Stat(photosPath); err != nil || !info.IsDir() {
		t.Fatalf("photos.json must remain a directory placeholder, info=%v err=%v", info, err)
	}
	after := snapshotDomainFiles(t, domainDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed PhotoAdd mutated domain files:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestWritersUnreadableArtifactsBookFailClosedAndProtectsState(t *testing.T) {
	e := goldenEngine(t, nil)
	start := time.Date(2026, 12, 18, 12, 0, 0, 0, goldenZone)
	photoMeeting(t, e, recID, start)
	valid := func(title string) recordingwire.ArtifactUpsert {
		return recordingwire.ArtifactUpsert{
			ID: "share:sh1", Kind: recordingwire.ArtifactDoc, Source: recordingwire.ArtifactSourceMagicShare,
			Title: title, URL: "https://docs.example.test/docx/spec", Sharer: "Alice",
		}
	}
	if _, _, err := e.ArtifactUpsert(recID, valid("Spec")); err != nil {
		t.Fatalf("seed artifact: %v", err)
	}

	domainDir := e.Store.Path(recordingwire.KindRecording, recID)
	artifactsPath := filepath.Join(domainDir, "artifacts.json")

	replaceWithDir(t, artifactsPath)
	before := snapshotDomainFiles(t, domainDir)

	if _, _, err := e.Artifacts(recID); err == nil {
		t.Fatal("Artifacts with directory artifacts.json must error, not return an empty book")
	} else {
		assertUnavailable(t, "Artifacts", err)
	}

	// ArtifactUpsert must abort at the read before any replace/write.
	_, _, err := e.ArtifactUpsert(recID, valid("Changed"))
	assertUnavailable(t, "ArtifactUpsert", err)

	if info, err := os.Stat(artifactsPath); err != nil || !info.IsDir() {
		t.Fatalf("artifacts.json must remain a directory placeholder, info=%v err=%v", info, err)
	}
	after := snapshotDomainFiles(t, domainDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed ArtifactUpsert mutated domain files:\nbefore=%v\nafter=%v", before, after)
	}
}

// A directory placeholder at segments.json (a stable EISDIR for every user,
// including root) must make a day append fail closed with CodeUnavailable via
// ReadPart(DocSegments), never collapse to an empty segment list and overwrite
// the day recording. The placeholder and every committed file stay untouched.
func TestWritersUnreadableSegmentsFailClosedAndProtectsDay(t *testing.T) {
	now := dayClock.Add(time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, dayUpload(1, "早上好", "开会了"), now)

	domainDir := e.Store.Path(recordingwire.KindRecording, dayID)
	segmentsPath := filepath.Join(domainDir, "segments.json")
	replaceWithDir(t, segmentsPath)
	before := snapshotDomainFiles(t, domainDir)

	if _, err := e.AppendRecording(dayID, dayAppend(1, 2, 2, seg(200, "新的一句"))); err == nil {
		t.Fatal("day append with directory segments.json must error, not overwrite the day")
	} else {
		assertUnavailable(t, "DayAppend", err)
	}

	if info, err := os.Stat(segmentsPath); err != nil || !info.IsDir() {
		t.Fatalf("segments.json must remain a directory placeholder, info=%v err=%v", info, err)
	}
	after := snapshotDomainFiles(t, domainDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed day append mutated domain files:\nbefore=%v\nafter=%v", before, after)
	}
}

// A hostile photos book must not block the selective minutes read the
// earlier-meetings path uses: ReadMinutesDoc goes through ReadPart only.
func TestWritersMinutesReadUnaffectedByUnreadablePhotosBook(t *testing.T) {
	e := goldenEngine(t, nil)
	start := time.Date(2026, 12, 18, 12, 0, 0, 0, goldenZone)
	photoMeeting(t, e, recID, start)
	minutes := []byte(`{"version":1,"title":"Quarterly Planning"}`)
	if err := os.WriteFile(e.Store.Path(recordingwire.KindRecording, recID, string(recordingwire.FileMinutes)), minutes, 0o600); err != nil {
		t.Fatal(err)
	}
	replaceWithDir(t, e.Store.Path(recordingwire.KindRecording, recID, "photos.json"))

	m, err := writers.ReadMinutesDoc(e.core.KBDoc(), recordingwire.ID(recID))
	if err != nil {
		t.Fatalf("ReadMinutes with unreadable photos book: %v", err)
	}
	if m.Title != "Quarterly Planning" {
		t.Fatalf("minutes title = %q", m.Title)
	}
}

// earlierMeetings calls Store.ReadMinutes once per candidate recording. That read
// must use ReadPart: a directory-placeholder photos.json on an earlier meeting
// must not drop that meeting from the material. If the read still went through
// ReadSnapshot, fail-closed snapshot errors would make earlierMeetings skip it.
func TestWritersEarlierMeetingsUseSelectiveMinutesRead(t *testing.T) {
	e := goldenEngine(t, nil)
	start := time.Date(2026, 12, 18, 12, 0, 0, 0, goldenZone)
	photoMeeting(t, e, recID, start)

	earlier := "11111111-1111-4111-8111-111111111111"
	eu := meetingUpload(1, start.Add(-7*24*time.Hour), "earlier transcript")
	putRecording(t, e, earlier, eu, start)
	putMeetingMinutes(t, e, earlier, recordingwire.Minutes{Version: 1, Title: "Earlier Planning"})
	markPrivate(t, e, earlier, false)
	addPhoto(t, e, earlier, photoUpload(1, 1, "", "kept"), false)
	replaceWithDir(t, filepath.Join(e.Store.Path(recordingwire.KindRecording, earlier), "photos.json"))

	e.EarlierMeetingsInAnswers = true
	got, err := e.EarlierMaterial(recID, "planning")
	if err != nil {
		t.Fatalf("EarlierMaterial with unreadable earlier photos book: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("earlier meetings = %+v, want the one unreadable-book meeting kept", got)
	}
	if got[0].ID != earlier || got[0].Name != "Earlier Planning" {
		t.Fatalf("earlier meeting = %+v, want %s / Earlier Planning", got[0], earlier)
	}
}
