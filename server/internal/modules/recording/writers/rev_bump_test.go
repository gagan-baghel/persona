package writers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// revBumpCore is the narrow Writer side bumpPhotosRev/bumpArtifactsRev reach:
// the zone, the tombstone/path presence check and the book write. The book read
// is served by fakeKBDocPort below, exactly as the store reads it.
type revBumpCore struct {
	recordingwire.Core
	dir       string
	tombstone bool

	photos    *recordingwire.PhotoBook
	artifacts *recordingwire.ArtifactBook
}

func (c *revBumpCore) Zone() *time.Location { return time.UTC }
func (c *revBumpCore) Tombstoned(recordingwire.ID) bool {
	return c.tombstone
}
func (c *revBumpCore) Path(id recordingwire.ID, f recordingwire.File) string {
	return filepath.Join(c.dir, string(id), string(f))
}

// PutPhotoBook persists the book the way the Core does, so the test can read the
// revision back from disk rather than only inspecting the call argument.
func (c *revBumpCore) PutPhotoBook(id recordingwire.ID, b *recordingwire.PhotoBook, _ time.Time, _ *time.Location) error {
	c.photos = b
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.dir, string(id), "photos.json"), append(raw, '\n'), 0o600)
}

func (c *revBumpCore) PutArtifactBook(id recordingwire.ID, b *recordingwire.ArtifactBook, _ time.Time, _ *time.Location) error {
	c.artifacts = b
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.dir, string(id), "artifacts.json"), append(raw, '\n'), 0o600)
}

func newRevBumpStore(t *testing.T, core *revBumpCore, book *fakeKBDocPort) *store {
	t.Helper()
	var files sync.RWMutex
	return &store{
		core:       core,
		kb:         book,
		recFilesMu: filesLock{Locker: &files, read: files.RLocker()},
	}
}

func seedRecordingMeta(t *testing.T, core *revBumpCore, id string) {
	t.Helper()
	dir := filepath.Join(core.dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(`{"id":"`+id+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBumpPhotosRevBoundaries pins the writers-owned revision bump to the old
// Core semantics: a present recording's revision increments and is persisted; a
// missing or tombstoned recording is a silent no-op (never revived); a corrupt
// book fails closed instead of being overwritten.
func TestBumpPhotosRevBoundaries(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("increments and persists", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte(`{"next":4,"rev":3}`)}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpPhotosRev(id, start); err != nil {
			t.Fatalf("bump: %v", err)
		}
		if core.photos == nil || core.photos.Rev != 4 {
			t.Fatalf("put book rev = %+v, want 4", core.photos)
		}
		raw, err := os.ReadFile(filepath.Join(core.dir, id, "photos.json"))
		if err != nil {
			t.Fatalf("persisted photos.json: %v", err)
		}
		var got recordingwire.PhotoBook
		if err := json.Unmarshal(raw, &got); err != nil || got.Rev != 4 {
			t.Fatalf("persisted rev = %d err=%v raw=%s", got.Rev, err, raw)
		}
		if book.bookCalls != 1 || book.gotBook != kbdoc.BookPhotos {
			t.Fatalf("ReadBook calls=%d book=%q", book.bookCalls, book.gotBook)
		}
	})

	t.Run("missing recording is nil", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()} // no meta.json
		book := &fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeNotFound)}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpPhotosRev(id, start); err != nil {
			t.Fatalf("missing recording must be a silent no-op, got %v", err)
		}
		if core.photos != nil {
			t.Fatalf("must not write a book for a missing recording: %+v", core.photos)
		}
	})

	t.Run("tombstoned recording is nil", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir(), tombstone: true}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte(`{"next":1,"rev":9}`)}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpPhotosRev(id, start); err != nil {
			t.Fatalf("tombstoned recording must be a silent no-op, got %v", err)
		}
		if core.photos != nil {
			t.Fatalf("must not revive a tombstoned recording: %+v", core.photos)
		}
	})

	t.Run("corrupt book fails closed", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte("{not json")}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpPhotosRev(id, start); err == nil {
			t.Fatal("corrupt photos book must fail closed, got nil")
		}
		if core.photos != nil {
			t.Fatalf("corrupt book must not be overwritten: %+v", core.photos)
		}
	})

	t.Run("unreadable book fails closed", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeUnavailable)}
		st := newRevBumpStore(t, core, book)

		err := st.bumpPhotosRev(id, start)
		if err == nil || kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
			t.Fatalf("want CodeUnavailable, got %v", err)
		}
		if core.photos != nil {
			t.Fatalf("unreadable book must not be overwritten: %+v", core.photos)
		}
	})
}

// TestBumpArtifactsRevBoundaries mirrors the photos boundary contract for the
// shared artifacts book.
func TestBumpArtifactsRevBoundaries(t *testing.T) {
	const id = "1a2b3c4d-0000-4000-8000-000000000002"
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("increments and persists", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookArtifacts, Data: []byte(`{"next":2,"rev":7}`)}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpArtifactsRev(id, start); err != nil {
			t.Fatalf("bump: %v", err)
		}
		if core.artifacts == nil || core.artifacts.Rev != 8 {
			t.Fatalf("put book rev = %+v, want 8", core.artifacts)
		}
		raw, err := os.ReadFile(filepath.Join(core.dir, id, "artifacts.json"))
		if err != nil {
			t.Fatalf("persisted artifacts.json: %v", err)
		}
		var got recordingwire.ArtifactBook
		if err := json.Unmarshal(raw, &got); err != nil || got.Rev != 8 {
			t.Fatalf("persisted rev = %d err=%v raw=%s", got.Rev, err, raw)
		}
	})

	t.Run("missing recording is nil", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		book := &fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeNotFound)}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpArtifactsRev(id, start); err != nil {
			t.Fatalf("missing recording must be a silent no-op, got %v", err)
		}
		if core.artifacts != nil {
			t.Fatalf("must not write a book for a missing recording: %+v", core.artifacts)
		}
	})

	t.Run("tombstoned recording is nil", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir(), tombstone: true}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookArtifacts, Data: []byte(`{"next":1,"rev":2}`)}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpArtifactsRev(id, start); err != nil {
			t.Fatalf("tombstoned recording must be a silent no-op, got %v", err)
		}
		if core.artifacts != nil {
			t.Fatalf("must not revive a tombstoned recording: %+v", core.artifacts)
		}
	})

	t.Run("corrupt book fails closed", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		book := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookArtifacts, Data: []byte(`[`)}}
		st := newRevBumpStore(t, core, book)

		if err := st.bumpArtifactsRev(id, start); err == nil {
			t.Fatal("corrupt artifacts book must fail closed, got nil")
		}
		if core.artifacts != nil {
			t.Fatalf("corrupt book must not be overwritten: %+v", core.artifacts)
		}
	})
}
