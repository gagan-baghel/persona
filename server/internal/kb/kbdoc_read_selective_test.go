package kb

// Regression tests for PR-B2-5a.5 (Tracking #34719):
//   - P1: an unreadable existing book or asset manifest must fail closed with
//     kbdoc.CodeUnavailable instead of being silently dropped into an empty
//     book/set that a later read-modify-write could overwrite.
//   - P2: ReadPart/ReadBook touch only the single requested file, so an
//     unreadable unrelated book cannot block a selective read and a single-part
//     read never aggregates the other books or the asset manifest.
//
// Fault injection uses a directory placed at the book/manifest path, which makes
// os.ReadFile fail with EISDIR for every user including root (chmod 0o000 is
// ineffective under root), so the tests are stable in CI and on dev machines.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
)

// makeDirPlaceholder turns name inside the domain directory into a directory so
// reads fail with EISDIR. It must not already exist as a regular file.
func makeDirPlaceholder(t *testing.T, e *Engine, id, name string) {
	t.Helper()
	p := e.Store.path(KindRecording, id, name)
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatalf("mkdir placeholder %s: %v", name, err)
	}
}

func writeRawPart(t *testing.T, e *Engine, id, name string, raw []byte) {
	t.Helper()
	p := e.Store.path(KindRecording, id, name)
	if err := os.MkdirAll(e.Store.path(KindRecording, id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// An unreadable photos book (EISDIR) makes both ReadSnapshot and ReadBook fail
// closed with CodeUnavailable; it is never silently omitted.
func TestKBDocUnreadableBooksFailClosed(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")

	makeDirPlaceholder(t, e, recID, photosFile)

	if _, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID)); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadSnapshot with directory photos.json: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	bookErr := func() error {
		_, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPhotos)
		return err
	}()
	if kbdoc.ErrorCodeOf(bookErr) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadBook(photos) with directory: code %q err %v", kbdoc.ErrorCodeOf(bookErr), bookErr)
	}
}

// An unreadable artifacts book fails closed for the snapshot and ReadBook too.
func TestKBDocUnreadableArtifactsBookFailClosed(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")

	makeDirPlaceholder(t, e, recID, artifactsFile)

	if _, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID)); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadSnapshot with directory artifacts.json: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookArtifacts); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadBook(artifacts) with directory: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
}

// A corrupt asset manifest is a decode error, not an absent manifest: the
// snapshot must fail closed rather than report an empty asset set.
func TestKBDocCorruptAssetManifestFailsClosed(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")
	writeRawPart(t, e, recID, kbdocAssetManifestName, []byte("{not valid json"))

	if _, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID)); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadSnapshot with corrupt manifest: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
}

// ReadPart reads only the requested part: with both books replaced by
// directories it still returns minutes and recap bytes. This directly proves it
// never calls the book aggregation.
func TestKBDocReadPartSkipsBooksAndAssets(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")
	minutes := []byte(`{"version":1,"title":"Design review"}`)
	recap := []byte(`{"day":"2026-12-18","summary":"done"}`)
	writeRawPart(t, e, recID, "minutes.json", minutes)
	writeRawPart(t, e, recID, "recap.json", recap)

	// Both books and the manifest path are hostile directories; a selective
	// part read must never open them.
	makeDirPlaceholder(t, e, recID, photosFile)
	makeDirPlaceholder(t, e, recID, artifactsFile)
	makeDirPlaceholder(t, e, recID, kbdocAssetManifestName)

	got, err := k.ReadPart(ctx, kbdoc.DomainID(recID), kbdoc.DocMinutes)
	if err != nil {
		t.Fatalf("ReadPart(minutes) with hostile books/manifest: %v", err)
	}
	if string(got.Content) != string(minutes) || got.Kind != kbdoc.DocMinutes {
		t.Fatalf("minutes part = %+v", got)
	}
	gotRecap, err := k.ReadPart(ctx, kbdoc.DomainID(recID), kbdoc.DocRecap)
	if err != nil {
		t.Fatalf("ReadPart(recap) with hostile books/manifest: %v", err)
	}
	if string(gotRecap.Content) != string(recap) {
		t.Fatalf("recap part = %q", gotRecap.Content)
	}

	// A genuinely missing part is not-found, distinct from a read failure.
	if _, err := k.ReadPart(ctx, kbdoc.DomainID(recID), kbdoc.DocSummary); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing part: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := k.ReadPart(ctx, kbdoc.DomainID(recID), kbdoc.DocKind("nope")); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("unknown kind: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
}

// ReadBook opens only the requested book: an unreadable artifacts book does not
// block reading photos, and vice versa.
func TestKBDocReadBookSelectiveIsolation(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")
	photosRaw := []byte(`{"next":2,"rev":3,"photos":[{"n":1}]}`)
	artifactsRaw := []byte(`{"next":1,"rev":1}`)
	writeRawPart(t, e, recID, photosFile, photosRaw)
	writeRawPart(t, e, recID, artifactsFile, artifactsRaw)

	// Artifacts is a directory; photos must still read.
	mustRemove(t, e.Store.path(KindRecording, recID, artifactsFile))
	makeDirPlaceholder(t, e, recID, artifactsFile)
	photos, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPhotos)
	if err != nil {
		t.Fatalf("ReadBook(photos) while artifacts unreadable: %v", err)
	}
	if string(photos.Data) != string(photosRaw) || photos.Revision != 3 {
		t.Fatalf("photos patch = %+v", photos)
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookArtifacts); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadBook(artifacts) dir: code %q", kbdoc.ErrorCodeOf(err))
	}

	// Swap the fault: restore artifacts to a regular file and make photos a
	// directory; artifacts must still read while photos fails closed.
	mustRemove(t, e.Store.path(KindRecording, recID, artifactsFile))
	writeRawPart(t, e, recID, artifactsFile, artifactsRaw)
	mustRemove(t, e.Store.path(KindRecording, recID, photosFile))
	makeDirPlaceholder(t, e, recID, photosFile)
	artifacts, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookArtifacts)
	if err != nil {
		t.Fatalf("ReadBook(artifacts) while photos unreadable: %v", err)
	}
	if string(artifacts.Data) != string(artifactsRaw) {
		t.Fatalf("artifacts patch = %q", artifacts.Data)
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("ReadBook(photos) dir: code %q", kbdoc.ErrorCodeOf(err))
	}
}

// A missing book is CodeNotFound; an unknown book name is invalid params.
func TestKBDocReadBookNotFoundAndInvalid(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha")

	if _, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing book: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID(recID), kbdoc.BookName("nope")); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("unknown book: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID("no-such-domain"), kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing domain book: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
}

// ReadPart/ReadBook on a tombstoned domain stay not-found, matching
// requireDomain's deletion behaviour.
func TestKBDocSelectiveReadsTombstonedDomain(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	gone := "11111111-1111-4111-8111-111111111111"
	kbdocSeed(t, e, gone, now, "gone")
	if ok, err := e.DeleteRecording(gone, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("delete: ok=%v err=%v", ok, err)
	}
	if _, err := k.ReadPart(ctx, kbdoc.DomainID(gone), kbdoc.DocMinutes); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("tombstoned ReadPart: code %q", kbdoc.ErrorCodeOf(err))
	}
	if _, err := k.ReadBook(ctx, kbdoc.DomainID(gone), kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("tombstoned ReadBook: code %q", kbdoc.ErrorCodeOf(err))
	}
}

func mustRemove(t *testing.T, p string) {
	t.Helper()
	if err := os.RemoveAll(p); err != nil {
		t.Fatalf("remove %s: %v", p, err)
	}
}
