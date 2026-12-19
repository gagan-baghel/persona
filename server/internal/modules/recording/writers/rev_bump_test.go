package writers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// revBumpCore is the narrow Writer side bumpPhotosRev/bumpArtifactsRev reach:
// the zone, the tombstone/path presence check and the book write. The book read
// is the lock-held direct file read (readPhotosBookLocked), so the test seeds the
// real book file the way the Core store has it on disk.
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
	return os.WriteFile(filepath.Join(c.dir, string(id), photosBookName), append(raw, '\n'), 0o600)
}

func (c *revBumpCore) PutArtifactBook(id recordingwire.ID, b *recordingwire.ArtifactBook, _ time.Time, _ *time.Location) error {
	c.artifacts = b
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.dir, string(id), artifactsBookName), append(raw, '\n'), 0o600)
}

func newRevBumpStore(t *testing.T, core *revBumpCore) *store {
	t.Helper()
	var files sync.RWMutex
	return &store{
		core:       core,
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

func seedBookFile(t *testing.T, core *revBumpCore, id, name, raw string) {
	t.Helper()
	dir := filepath.Join(core.dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBumpPhotosRevBoundaries pins the writers-owned revision bump to the old
// Core semantics: a present recording's revision increments and is persisted
// from a read taken under the files write lock; a missing or tombstoned
// recording is a silent no-op (never revived); a corrupt or unreadable book
// fails closed instead of being overwritten.
func TestBumpPhotosRevBoundaries(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("increments and persists", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		seedBookFile(t, core, id, photosBookName, `{"next":4,"rev":3}`)
		st := newRevBumpStore(t, core)

		if err := st.bumpPhotosRev(id, start); err != nil {
			t.Fatalf("bump: %v", err)
		}
		if core.photos == nil || core.photos.Rev != 4 {
			t.Fatalf("put book rev = %+v, want 4", core.photos)
		}
		raw, err := os.ReadFile(filepath.Join(core.dir, id, photosBookName))
		if err != nil {
			t.Fatalf("persisted photos.json: %v", err)
		}
		var got recordingwire.PhotoBook
		if err := json.Unmarshal(raw, &got); err != nil || got.Rev != 4 {
			t.Fatalf("persisted rev = %d err=%v raw=%s", got.Rev, err, raw)
		}
	})

	t.Run("missing recording is nil", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()} // no meta.json
		st := newRevBumpStore(t, core)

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
		seedBookFile(t, core, id, photosBookName, `{"next":1,"rev":9}`)
		st := newRevBumpStore(t, core)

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
		seedBookFile(t, core, id, photosBookName, "{not json")
		st := newRevBumpStore(t, core)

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
		// A directory where photos.json should be makes the read a real I/O
		// error (EISDIR) on every user, rather than a permission-dependent one.
		if err := os.MkdirAll(filepath.Join(core.dir, id, photosBookName), 0o700); err != nil {
			t.Fatal(err)
		}
		st := newRevBumpStore(t, core)

		if err := st.bumpPhotosRev(id, start); err == nil {
			t.Fatal("an unreadable photos book must fail closed, got nil")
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

	t.Run("increments and persists under the write lock", func(t *testing.T) {
		core := &revBumpCore{dir: t.TempDir()}
		seedRecordingMeta(t, core, id)
		seedBookFile(t, core, id, artifactsBookName, `{"next":2,"rev":7}`)
		st := newRevBumpStore(t, core)

		if err := st.bumpArtifactsRev(id, start); err != nil {
			t.Fatalf("bump: %v", err)
		}
		if core.artifacts == nil || core.artifacts.Rev != 8 {
			t.Fatalf("put book rev = %+v, want 8", core.artifacts)
		}
		raw, err := os.ReadFile(filepath.Join(core.dir, id, artifactsBookName))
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
		st := newRevBumpStore(t, core)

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
		seedBookFile(t, core, id, artifactsBookName, `{"next":1,"rev":2}`)
		st := newRevBumpStore(t, core)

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
		seedBookFile(t, core, id, artifactsBookName, `[`)
		st := newRevBumpStore(t, core)

		if err := st.bumpArtifactsRev(id, start); err == nil {
			t.Fatal("corrupt artifacts book must fail closed, got nil")
		}
		if core.artifacts != nil {
			t.Fatalf("corrupt book must not be overwritten: %+v", core.artifacts)
		}
	})
}

// TestBumpPhotosRevSerializesWithConcurrentBookUpdate is the ma-review P1
// regression: the bump's read-modify-write must share the files write lock with
// a KBDoc.UpdateBook-style commit (which takes the same lock and reads under it).
// Run under -race; every increment must survive, so the final revision is the
// initial one plus one per operation with no lost update.
func TestBumpPhotosRevSerializesWithConcurrentBookUpdate(t *testing.T) {
	const id = "c4d1e2f0-1111-4aaa-9bbb-222233334444"
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	var files sync.RWMutex
	core := &revBumpCore{dir: t.TempDir()}
	seedRecordingMeta(t, core, id)
	seedBookFile(t, core, id, photosBookName, `{"next":1,"rev":0}`)
	st := &store{core: core, recFilesMu: filesLock{Locker: &files, read: files.RLocker()}}

	const bumps, updates = 24, 24
	var wg sync.WaitGroup
	errs := make(chan error, bumps+updates)
	for range bumps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.bumpPhotosRev(id, start); err != nil {
				errs <- err
			}
		}()
	}
	for range updates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Mirror KBDoc.applyPhotosBook: hold the same files write lock across
			// the read, revision check and whole-book write.
			files.Lock()
			defer files.Unlock()
			p := filepath.Join(core.dir, id, photosBookName)
			raw, err := os.ReadFile(p)
			if err != nil {
				errs <- err
				return
			}
			var b recordingwire.PhotoBook
			if err := json.Unmarshal(raw, &b); err != nil {
				errs <- err
				return
			}
			b.Rev++
			out, err := json.Marshal(b)
			if err != nil {
				errs <- err
				return
			}
			if err := os.WriteFile(p, append(out, '\n'), 0o600); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent operation: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(core.dir, id, photosBookName))
	if err != nil {
		t.Fatal(err)
	}
	var got recordingwire.PhotoBook
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if want := int64(bumps + updates); got.Rev != want {
		t.Fatalf("final rev = %d, want %d: a concurrent book update was lost", got.Rev, want)
	}
}
