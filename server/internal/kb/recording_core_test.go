package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The storage port tells the recording module's rounds which model errors put the work off (the module cannot name
// the model client's errors): a paused connection, no model set up, a run that ended; any other error fails the call.
func TestRecordingCoreDefersAPausedModel(t *testing.T) {
	core := RecordingCore(goldenEngine(t, nil))
	ctx := context.Background()
	paused := &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonBusy, Until: time.Now().Add(time.Minute)}}
	if !core.Deferred(ctx, paused) {
		t.Error("a paused connection fails the call")
	}
	if core.Deferred(ctx, errors.New("an answer that is not JSON")) {
		t.Error("any error puts the work off")
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if !core.Deferred(ended, errors.New("an answer that is not JSON")) {
		t.Error("a run that ended fails the call")
	}
}

// The port's closed sets name what the knowledge base's own code names: a file, a change and a meeting part the
// writers pass are the store's.
func TestRecordingPortSetsAreTheStores(t *testing.T) {
	for f, name := range map[recordingwire.File]string{recordingwire.FileHubSegments: hubSegmentsFile,
		recordingwire.FileSpeakerTurns: speakerTurnsFile,
		recordingwire.DirAttachments:   photosDir, recordingwire.FileTranscript: "transcript.md"} {
		if string(f) != name || !f.Known() {
			t.Errorf("file %q: the store's is %q (known %v)", f, name, f.Known())
		}
	}
	for _, p := range []string{PartRoom, PartAsks, PartPrivate, PartFollowup, PartPhotos, PartArtifacts, PartLines, PartTopics, PartHighlights,
		PartTranscription, PartInterim, PartSpeakers} {
		if !recordingwire.MeetingPart(p).Known() {
			t.Errorf("meeting part %q is not one the port knows", p)
		}
	}
	if recordingwire.MeetingPart("x").Known() || recordingwire.File("photos.json").Known() || recordingwire.Change("x").Known() ||
		!recordingwire.ChangeMessages.Known() || !recordingwire.PurposeTitle.Known() {
		t.Error("a closed set of the port is open, or misses a value")
	}
}

// An engine with no store yet can be hooked (the manager's tests do; SetRecordingProvider allows it): the port answers
// that it had no writers before.
func TestRecordingCoreOfAnEngineWithoutAStore(t *testing.T) {
	if _, none := RecordingCore(&Engine{}).Provider().(recordingwire.NoProvider); !none {
		t.Fatal("an engine without a store had writers")
	}
}

func kbdocPartBytes(t *testing.T, snap kbdoc.Snapshot, kind kbdoc.DocKind) []byte {
	t.Helper()
	for _, p := range snap.Parts {
		if p.Kind == kind {
			return p.Content
		}
	}
	t.Fatalf("part %q absent from snapshot", kind)
	return nil
}

func kbdocBookBytes(t *testing.T, snap kbdoc.Snapshot, book kbdoc.BookName) []byte {
	t.Helper()
	for _, b := range snap.Books {
		if b.Book == book {
			return b.Data
		}
	}
	t.Fatalf("book %q absent from snapshot", book)
	return nil
}

// RecordingCore.KBDoc is the thin forwarder the recording module's reads go
// through. It must return the engine's real snapshot bytes for minutes, recap and
// the three books, surface the missing-domain code, and never decode bytes
// itself (corrupt JSON is the caller's parse error).
func TestRecordingCoreKBDocReadSnapshot(t *testing.T) {
	e := kbdocTestEngine(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, now, "hello", "world")
	core := RecordingCore(e)
	doc := core.KBDoc()

	minutesRaw := []byte(`{"version":1,"title":"Design review"}`)
	recapRaw := []byte(`{"day":"2026-12-18","title":"Daily recap"}`)
	photosRaw := []byte(`{"next":2,"rev":3,"photos":[{"n":1}]}`)
	artifactsRaw := []byte(`{"next":1,"rev":1}`)
	writeRaw := func(f recordingwire.File, raw []byte) {
		t.Helper()
		if err := core.WriteDurable(e.Store.Path(KindRecording, recID, string(f)), raw); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	writeRaw(recordingwire.FileMinutes, minutesRaw)
	writeRaw(recordingwire.FileRecap, recapRaw)
	writeRaw(recordingwire.File("photos.json"), photosRaw)
	writeRaw(recordingwire.File("artifacts.json"), artifactsRaw)

	snap, err := doc.ReadSnapshot(ctx, kbdoc.DomainID(recID), kbdoc.DocMinutes, kbdoc.DocRecap)
	if err != nil {
		t.Fatalf("ReadSnapshot: %v", err)
	}
	if got := kbdocPartBytes(t, snap, kbdoc.DocMinutes); !bytes.Equal(got, minutesRaw) {
		t.Errorf("minutes bytes changed: %s", got)
	}
	if got := kbdocPartBytes(t, snap, kbdoc.DocRecap); !bytes.Equal(got, recapRaw) {
		t.Errorf("recap bytes changed: %s", got)
	}
	if got := kbdocBookBytes(t, snap, kbdoc.BookPhotos); !bytes.Equal(got, photosRaw) {
		t.Errorf("photos book bytes changed: %s", got)
	}
	if got := kbdocBookBytes(t, snap, kbdoc.BookArtifacts); !bytes.Equal(got, artifactsRaw) {
		t.Errorf("artifacts book bytes changed: %s", got)
	}

	// Corrupt minutes stay raw: the forwarder does not parse.
	corrupt := []byte(`{not json`)
	writeRaw(recordingwire.FileMinutes, corrupt)
	snap, err = doc.ReadSnapshot(ctx, kbdoc.DomainID(recID), kbdoc.DocMinutes)
	if err != nil {
		t.Fatalf("corrupt minutes must still snapshot: %v", err)
	}
	if got := kbdocPartBytes(t, snap, kbdoc.DocMinutes); !bytes.Equal(got, corrupt) {
		t.Errorf("corrupt bytes were transformed: %s", got)
	}

	// A domain that never existed is not found.
	if _, err := doc.ReadSnapshot(ctx, kbdoc.DomainID("no-such-domain")); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing domain: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}

	// A deleted (tombstoned) domain reads as not found.
	gone := "11111111-1111-4111-8111-111111111111"
	kbdocSeed(t, e, gone, now, "gone")
	if ok, err := e.DeleteRecording(gone, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("delete %s: ok=%v err=%v", gone, ok, err)
	}
	if _, err := doc.ReadSnapshot(ctx, kbdoc.DomainID(gone)); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("tombstoned domain: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
}

// A nil engine fails every coarse method closed with kb_unavailable, matching
// kbdocadapt.Adapter on an engine without a store.
func TestRecordingCoreKBDocNilEngineUnavailable(t *testing.T) {
	doc := RecordingCore(nil).KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID)
	cases := map[string]func() error{
		"Commit": func() error { _, err := doc.Commit(ctx, kbdoc.Commit{DomainID: id}); return err },
		"UpdateBook": func() error {
			_, err := doc.UpdateBook(ctx, id, kbdoc.BookPatch{Book: kbdoc.BookPhotos})
			return err
		},
		"PutAsset": func() error { _, err := doc.PutAsset(ctx, id, kbdoc.AssetPut{}); return err },
		"GetAsset": func() error {
			_, err := doc.GetAsset(ctx, id, "photo-1", 0, 10)
			return err
		},
		"ReadSnapshot": func() error { _, err := doc.ReadSnapshot(ctx, id); return err },
		"ReadPart":     func() error { _, err := doc.ReadPart(ctx, id, kbdoc.DocMinutes); return err },
		"ReadBook":     func() error { _, err := doc.ReadBook(ctx, id, kbdoc.BookPhotos); return err },
		"List":         func() error { _, err := doc.List(ctx, kbdoc.ListQuery{}); return err },
	}
	for name, call := range cases {
		if err := call(); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
			t.Errorf("%s: code %q err %v", name, kbdoc.ErrorCodeOf(err), err)
		}
	}
}

// Concurrent snapshots and book updates exercise the read/write lock order the
// recording reads rely on; the race detector makes a regression fail.
func TestRecordingCoreKBDocConcurrentSnapshotRace(t *testing.T) {
	e := kbdocTestEngine(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, now, "hello", "world")
	doc := RecordingCore(e).KBDoc()
	empty, err := json.Marshal(photoBook{Next: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.KBDoc().UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Data: empty,
	}); err != nil {
		t.Fatalf("seed photos book: %v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if _, err := doc.ReadSnapshot(ctx, kbdoc.DomainID(recID), kbdoc.DocMinutes); err != nil {
					t.Errorf("concurrent snapshot: %v", err)
					return
				}
			}
		}()
	}
	for g := range 4 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 50 {
				raw, _ := json.Marshal(photoBook{Next: i + 2, Rev: int64(g*50 + i)})
				_, _ = e.KBDoc().UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
					Book: kbdoc.BookPhotos, Revision: int64(g*50 + i), Data: raw,
				})
			}
		}(g)
	}
	wg.Wait()
}
