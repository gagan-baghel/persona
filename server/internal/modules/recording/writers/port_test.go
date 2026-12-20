package writers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	recordingkbport "github.com/nwverse/persona/server/extensions/recording/kbport"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// fakeKBDocPort implements the coarse document port with canned selective
// responses and error; it records which selective method the readers call so
// the tests can prove single-part/book reads never fall back to ReadSnapshot.
type fakeKBDocPort struct {
	recordingkbport.Store
	part      kbdoc.DocPart
	partErr   error
	book      kbdoc.BookPatch
	bookErr   error
	snap      kbdoc.Snapshot
	err       error
	gotID     kbdoc.DomainID
	gotKinds  []kbdoc.DocKind
	gotPart   kbdoc.DocKind
	gotBook   kbdoc.BookName
	partCalls int
	bookCalls int
	snapCalls int

	assetChunks []kbdoc.AssetChunk
	assetErr    error
	assetCalls  []fakeAssetCall
}

type fakeAssetCall struct {
	id     kbdoc.DomainID
	asset  kbdoc.AssetID
	offset int64
	max    int64
}

func (f *fakeKBDocPort) GetAsset(_ context.Context, id kbdoc.DomainID, assetID kbdoc.AssetID, offset, max int64) (kbdoc.AssetChunk, error) {
	f.assetCalls = append(f.assetCalls, fakeAssetCall{id: id, asset: assetID, offset: offset, max: max})
	if f.assetErr != nil {
		return kbdoc.AssetChunk{}, f.assetErr
	}
	if len(f.assetChunks) == 0 {
		return kbdoc.AssetChunk{}, kbdocErr(kbdoc.CodeNotFound)
	}
	chunk := f.assetChunks[0]
	f.assetChunks = f.assetChunks[1:]
	return chunk, nil
}

func (f *fakeKBDocPort) ReadSnapshot(_ context.Context, id kbdoc.DomainID, kinds ...kbdoc.DocKind) (kbdoc.Snapshot, error) {
	f.snapCalls++
	f.gotID = id
	f.gotKinds = kinds
	if f.err != nil {
		return kbdoc.Snapshot{}, f.err
	}
	return f.snap, nil
}

func (f *fakeKBDocPort) ReadPart(_ context.Context, id kbdoc.DomainID, kind kbdoc.DocKind) (kbdoc.DocPart, error) {
	f.partCalls++
	f.gotID = id
	f.gotPart = kind
	if f.partErr != nil {
		return kbdoc.DocPart{}, f.partErr
	}
	return f.part, nil
}

func (f *fakeKBDocPort) ReadBook(_ context.Context, id kbdoc.DomainID, book kbdoc.BookName) (kbdoc.BookPatch, error) {
	f.bookCalls++
	f.gotID = id
	f.gotBook = book
	if f.bookErr != nil {
		return kbdoc.BookPatch{}, f.bookErr
	}
	return f.book, nil
}

func kbdocErr(code kbdoc.ErrorCode) error { return &kbdoc.Error{Code: code} }

type providerCore struct {
	recordingwire.Core
	previous recordingwire.Provider
}

func (c providerCore) Provider() recordingwire.Provider { return c.previous }

func TestProviderReusesStateOnlyForTheSameStore(t *testing.T) {
	first := New(providerCore{}, nil)
	second := New(providerCore{previous: first}, nil)
	if second == first || second.state != first.state {
		t.Fatal("replacing the provider lost its store state")
	}
	if fresh := New(providerCore{}, nil); fresh.state == nil || fresh.state == first.state {
		t.Fatal("writers of another store share the audio state")
	}
}

// readSegments reads segments.json through the selective ReadPart(DocSegments)
// path (never ReadSnapshot): a missing domain/part or invalid id yields nil,
// nil (the historical absent-segments case), while CodeUnavailable and any
// other real failure propagate fail-closed so day append never overwrites a
// day recording with an empty segment list.
func TestReadSegmentsViaReadPart(t *testing.T) {
	id := recordingwire.ID("rec-segments")
	raw := []byte(`[{"n":1,"text":"hello"}]`)
	port := &fakeKBDocPort{part: kbdoc.DocPart{Kind: kbdoc.DocSegments, Content: raw}}
	st := &store{kb: port}
	got, err := st.readSegments(string(id))
	if err != nil {
		t.Fatalf("readSegments: %v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("readSegments = %q, want %q", got, raw)
	}
	if port.gotID != kbdoc.DomainID(id) || port.gotPart != kbdoc.DocSegments || port.partCalls != 1 {
		t.Fatalf("ReadPart args id=%q kind=%q calls=%d", port.gotID, port.gotPart, port.partCalls)
	}
	if port.snapCalls != 0 {
		t.Fatalf("readSegments must not call ReadSnapshot, got %d", port.snapCalls)
	}

	for _, code := range []kbdoc.ErrorCode{kbdoc.CodeNotFound, kbdoc.CodeInvalidParams} {
		seg, err := (&store{kb: &fakeKBDocPort{partErr: kbdocErr(code)}}).readSegments(string(id))
		if err != nil || seg != nil {
			t.Fatalf("code %s: want nil bytes/nil error, got %q / %v", code, seg, err)
		}
	}

	unavailable := kbdocErr(kbdoc.CodeUnavailable)
	seg, err := (&store{kb: &fakeKBDocPort{partErr: unavailable}}).readSegments(string(id))
	if err == nil || seg != nil {
		t.Fatalf("unavailable must fail closed, got bytes=%q err=%v", seg, err)
	}
	if kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("unavailable code = %q, want %s", kbdoc.ErrorCodeOf(err), kbdoc.CodeUnavailable)
	}
}

// ReadMinutesDoc is the one minutes decoder the module shares. It reads through
// the selective ReadPart path (never ReadSnapshot), maps a missing domain/part
// and the coarse port's not-found/invalid codes to kbwire's ErrNotFound, passes
// unavailable through, and leaves corrupt JSON as a decode error (never
// ErrNotFound).
func TestReadMinutesDocMappingAndDecode(t *testing.T) {
	id := recordingwire.ID("rec-minutes")
	raw := []byte(`{"version":1,"title":"Design review"}`)
	port := &fakeKBDocPort{part: kbdoc.DocPart{Kind: kbdoc.DocMinutes, Content: raw}}
	m, err := ReadMinutesDoc(port, id)
	if err != nil {
		t.Fatalf("ReadMinutesDoc: %v", err)
	}
	if m.Version != 1 || m.Title != "Design review" {
		t.Fatalf("decoded minutes %+v", m)
	}
	if port.gotID != kbdoc.DomainID(id) || port.gotPart != kbdoc.DocMinutes || port.partCalls != 1 {
		t.Fatalf("ReadPart args id=%q kind=%q calls=%d", port.gotID, port.gotPart, port.partCalls)
	}
	if port.snapCalls != 0 {
		t.Fatalf("ReadMinutesDoc must not call ReadSnapshot, got %d", port.snapCalls)
	}

	if _, err := ReadMinutesDoc(&fakeKBDocPort{partErr: kbdocErr(kbdoc.CodeNotFound)}, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing part: err %v", err)
	}
	for _, code := range []kbdoc.ErrorCode{kbdoc.CodeNotFound, kbdoc.CodeInvalidParams} {
		if _, err := ReadMinutesDoc(&fakeKBDocPort{partErr: kbdocErr(code)}, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("code %s: expected ErrNotFound, got %v", code, err)
		}
	}
	unavailable := kbdocErr(kbdoc.CodeUnavailable)
	if _, err := ReadMinutesDoc(&fakeKBDocPort{partErr: unavailable}, id); errors.Is(err, ErrNotFound) ||
		kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("unavailable must propagate, got %v", err)
	}

	corrupt := &fakeKBDocPort{part: kbdoc.DocPart{Kind: kbdoc.DocMinutes, Content: []byte("{bad")}}
	if _, err := ReadMinutesDoc(corrupt, id); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt JSON must be a decode error, got %v", err)
	}
}

func TestReadRecapDocMappingAndDecode(t *testing.T) {
	id := recordingwire.ID("rec-recap")
	raw := []byte(`{"version":2,"day":"2026-12-18","summary":"done"}`)
	port := &fakeKBDocPort{part: kbdoc.DocPart{Kind: kbdoc.DocRecap, Content: raw}}
	m, err := ReadRecapDoc(port, id)
	if err != nil {
		t.Fatalf("ReadRecapDoc: %v", err)
	}
	if m.Version != 2 || m.Day != "2026-12-18" || m.Summary != "done" {
		t.Fatalf("decoded recap %+v", m)
	}
	if port.gotPart != kbdoc.DocRecap || port.snapCalls != 0 {
		t.Fatalf("recap must use ReadPart(DocRecap), got kind=%q snaps=%d", port.gotPart, port.snapCalls)
	}
	if _, err := ReadRecapDoc(&fakeKBDocPort{partErr: kbdocErr(kbdoc.CodeNotFound)}, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not-found recap: err %v", err)
	}
}

// A missing photo/artifact book is an empty book with Next=1, never an error;
// the read-side high-water normalization must still apply to hand-written bytes.
// A real I/O failure (CodeUnavailable) is wrapped with the book prefix and
// propagated, never collapsed to an empty book.
func TestReadBooksDocEmptyAndNormalized(t *testing.T) {
	id := recordingwire.ID("rec-books")

	b, err := readPhotosDoc(&fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeNotFound)}, id)
	if err != nil || b.Next != 1 || len(b.Photos) != 0 {
		t.Fatalf("empty photos book: %+v err=%v", b, err)
	}
	raw := []byte(`{"next":1,"photos":[{"n":5}],"deleted":[{"n":3}]}`)
	port := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: raw}}
	b, err = readPhotosDoc(port, id)
	if err != nil {
		t.Fatalf("readPhotosDoc: %v", err)
	}
	if b.Next != 6 {
		t.Fatalf("photos Next high-water = %d, want 6", b.Next)
	}
	if port.gotBook != kbdoc.BookPhotos || port.bookCalls != 1 || port.snapCalls != 0 {
		t.Fatalf("photos must use ReadBook(photos), got book=%q calls=%d snaps=%d", port.gotBook, port.bookCalls, port.snapCalls)
	}

	if _, err := readPhotosDoc(&fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte("{bad")}}, id); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt photos book must fail decode, got %v", err)
	}
	// An unreadable photos book must be wrapped with its historical prefix and
	// keep the unavailable code through errors.As.
	photosIO := &fakeKBDocPort{bookErr: &kbdoc.Error{Code: kbdoc.CodeUnavailable, Message: "is a directory"}}
	if _, err := readPhotosDoc(photosIO, id); err == nil ||
		kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable ||
		!strings.Contains(err.Error(), "photos of "+string(id)) {
		t.Fatalf("unreadable photos must wrap and propagate, got %v", err)
	}

	a, err := readArtifactsDoc(&fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeNotFound)}, id)
	if err != nil || a.Next != 1 {
		t.Fatalf("empty artifacts book: %+v err=%v", a, err)
	}
	rawA := []byte(`{"next":1,"artifacts":[{"n":4}]}`)
	a, err = readArtifactsDoc(&fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookArtifacts, Data: rawA}}, id)
	if err != nil {
		t.Fatalf("readArtifactsDoc: %v", err)
	}
	if a.Next != 5 {
		t.Fatalf("artifacts Next high-water = %d, want 5", a.Next)
	}
	artIO := &fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeUnavailable)}
	if _, err := readArtifactsDoc(artIO, id); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable ||
		!strings.Contains(err.Error(), "artifacts of "+string(id)) {
		t.Fatalf("unavailable artifacts must wrap and propagate, got %v", err)
	}
}

// Concurrent decodes share no mutable decoder state; the race detector verifies
// the shared helpers are safe to call from the recording workers.
func TestReadMinutesDocConcurrentRace(t *testing.T) {
	done := make(chan struct{})
	for range 16 {
		go func() {
			defer func() { done <- struct{}{} }()
			port := &fakeKBDocPort{part: kbdoc.DocPart{Kind: kbdoc.DocMinutes, Content: []byte(`{"version":1}`)}}
			for range 100 {
				if _, err := ReadMinutesDoc(port, "rec-race"); err != nil {
					t.Errorf("concurrent read: %v", err)
					return
				}
			}
		}()
	}
	for range 16 {
		<-done
	}
}

// ReadAssetDoc pages every chunk of one legacy media asset, concatenates the
// bytes, keeps the first chunk's MIME type, and asks for MaxAssetBytes per
// slice at the reported Next offset.
func TestReadAssetDocPaging(t *testing.T) {
	id := recordingwire.ID("123e4567-e89b-12d3-a456-426614174000")
	port := &fakeKBDocPort{assetChunks: []kbdoc.AssetChunk{
		{Ref: kbdoc.AssetRef{MIME: "image/jpeg"}, Data: []byte("ab"), Next: 2, HasMore: true},
		{Ref: kbdoc.AssetRef{MIME: "image/jpeg"}, Data: []byte("cd"), HasMore: false},
	}}
	mime, data, err := ReadAssetDoc(context.Background(), port, id, "photo-1")
	if err != nil {
		t.Fatalf("ReadAssetDoc: %v", err)
	}
	if mime != "image/jpeg" || string(data) != "abcd" {
		t.Fatalf("asset = %q / %q, want image/jpeg / abcd", mime, data)
	}
	wantCalls := []fakeAssetCall{
		{id: kbdoc.DomainID(id), asset: "photo-1", offset: 0, max: kbdoc.MaxAssetBytes},
		{id: kbdoc.DomainID(id), asset: "photo-1", offset: 2, max: kbdoc.MaxAssetBytes},
	}
	if len(port.assetCalls) != len(wantCalls) {
		t.Fatalf("GetAsset calls = %+v, want %+v", port.assetCalls, wantCalls)
	}
	for i := range wantCalls {
		if port.assetCalls[i] != wantCalls[i] {
			t.Fatalf("call %d = %+v, want %+v", i, port.assetCalls[i], wantCalls[i])
		}
	}
}

// A single-chunk asset returns directly; the common case must not issue a
// second paging call.
func TestReadAssetDocSingleChunk(t *testing.T) {
	port := &fakeKBDocPort{assetChunks: []kbdoc.AssetChunk{
		{Ref: kbdoc.AssetRef{MIME: "image/png"}, Data: []byte("png")},
	}}
	mime, data, err := ReadAssetDoc(context.Background(), port, "rec", "artifact-2")
	if err != nil {
		t.Fatalf("ReadAssetDoc: %v", err)
	}
	if mime != "image/png" || string(data) != "png" || len(port.assetCalls) != 1 {
		t.Fatalf("mime=%q data=%q calls=%d", mime, data, len(port.assetCalls))
	}
}

// GetAsset errors propagate untouched so the Core's legacy bridge keeps its
// kbdoc not-found code and historical deleted sentinel (possibly multi-wrapped)
// visible to the recording routes.
func TestReadAssetDocErrors(t *testing.T) {
	id := recordingwire.ID("123e4567-e89b-12d3-a456-426614174000")
	if _, _, err := ReadAssetDoc(context.Background(), &fakeKBDocPort{assetErr: kbdocErr(kbdoc.CodeNotFound)}, id, "photo-9"); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("not-found: err=%v code=%q", err, kbdoc.ErrorCodeOf(err))
	}
	deleted := &fakeKBDocPort{assetErr: recordingwire.ErrRecordingDeleted}
	if _, _, err := ReadAssetDoc(context.Background(), deleted, id, "photo-1"); !errors.Is(err, recordingwire.ErrRecordingDeleted) {
		t.Fatalf("deleted: err=%v does not wrap ErrRecordingDeleted", err)
	}
}

// A broken store stub that reports HasMore while Next does not advance must be
// rejected rather than paging forever.
func TestReadAssetDocNoAdvanceGuard(t *testing.T) {
	port := &fakeKBDocPort{assetChunks: []kbdoc.AssetChunk{
		{Ref: kbdoc.AssetRef{MIME: "image/jpeg"}, Data: []byte("ab"), Next: 0, HasMore: true},
	}}
	_, _, err := ReadAssetDoc(context.Background(), port, "rec", "photo-1")
	if err == nil || !strings.Contains(err.Error(), "did not advance") {
		t.Fatalf("want no-advance error, got %v", err)
	}
	if len(port.assetCalls) != 1 {
		t.Fatalf("guard must stop after the first chunk, calls=%d", len(port.assetCalls))
	}
}

// ReadRecapDoc's remaining error mapping: invalid params maps to ErrNotFound,
// unavailable propagates with its code, and corrupt JSON is a decode error.
func TestReadRecapDocFailureMapping(t *testing.T) {
	id := recordingwire.ID("rec-recap")
	if _, err := ReadRecapDoc(&fakeKBDocPort{partErr: kbdocErr(kbdoc.CodeInvalidParams)}, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid params: want ErrNotFound, got %v", err)
	}
	unavailable := &fakeKBDocPort{partErr: kbdocErr(kbdoc.CodeUnavailable)}
	if _, err := ReadRecapDoc(unavailable, id); errors.Is(err, ErrNotFound) || kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Fatalf("unavailable must propagate, got %v", err)
	}
	if _, err := ReadRecapDoc(&fakeKBDocPort{part: kbdoc.DocPart{Content: []byte("{bad")}}, id); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt recap must be a decode error, got %v", err)
	}
}

// PhotoTexts projects the photos book into one PhotoText per listed photo,
// oldest-first, carrying caption/text/note. The historical contract returns nil
// for an unparseable id, a missing/unreadable book, and an empty photo list.
func TestEnginePhotoTextsFromBook(t *testing.T) {
	const id = "123e4567-e89b-12d3-a456-426614174000"
	raw := []byte(`{"next":3,"photos":[
		{"n":1,"at":1.0,"caption":"C1","text":"T1","note":"N1"},
		{"n":2,"at":2.5,"caption":"","text":"T2"}
	]}`)
	port := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: raw}}
	e := &engine{Store: &store{kb: port}}
	got := e.PhotoTexts(id)
	if len(got) != 2 {
		t.Fatalf("PhotoTexts len = %d, want 2: %+v", len(got), got)
	}
	if got[0] != (PhotoText{N: 1, At: 1.0, Caption: "C1", Text: "T1", Note: "N1"}) {
		t.Fatalf("first text %+v", got[0])
	}
	if got[1] != (PhotoText{N: 2, At: 2.5, Text: "T2"}) {
		t.Fatalf("second text %+v", got[1])
	}
	if port.gotBook != kbdoc.BookPhotos || port.bookCalls != 1 {
		t.Fatalf("PhotoTexts must read BookPhotos once, got %q calls=%d", port.gotBook, port.bookCalls)
	}

	if got := e.PhotoTexts("not-a-uuid"); got != nil {
		t.Fatalf("invalid id must yield nil, got %+v", got)
	}
	if got := (&engine{Store: &store{kb: &fakeKBDocPort{bookErr: kbdocErr(kbdoc.CodeUnavailable)}}}).PhotoTexts(id); got != nil {
		t.Fatalf("unreadable book must yield nil (historical contract), got %+v", got)
	}
	empty := &engine{Store: &store{kb: &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte(`{"next":1}`)}}}}
	if got := empty.PhotoTexts(id); got != nil {
		t.Fatalf("no photos must yield nil, got %+v", got)
	}
}

// The exported Writers facade is the one the module layer calls; it must reach
// the same engine projection over the core's KBDoc store.
type photoTextsCore struct {
	recordingwire.Core
	kb recordingwire.KBDocStore
}

func (c photoTextsCore) KBDoc() recordingwire.KBDocStore  { return c.kb }
func (c photoTextsCore) Provider() recordingwire.Provider { return nil }
func (c photoTextsCore) Locks() recordingwire.Locks       { return recordingwire.Locks{} }
func (c photoTextsCore) ReadOnly() bool                   { return false }
func (c photoTextsCore) Zone() *time.Location             { return time.UTC }
func (c photoTextsCore) TranscriptionReady() bool         { return false }
func (c photoTextsCore) EarlierMeetings() bool            { return false }
func (c photoTextsCore) HasModel() bool                   { return false }
func (c photoTextsCore) DayRecapClock() (recordingwire.Clock, bool) {
	return recordingwire.Clock{}, false
}

func TestWritersPhotoTextsFacade(t *testing.T) {
	const id = "123e4567-e89b-12d3-a456-426614174000"
	port := &fakeKBDocPort{book: kbdoc.BookPatch{Book: kbdoc.BookPhotos, Data: []byte(`{"photos":[{"n":7,"text":"seven"}]}`)}}
	w := New(photoTextsCore{kb: port}, nil)
	got := w.PhotoTexts(id)
	if len(got) != 1 || got[0].N != 7 || got[0].Text != "seven" {
		t.Fatalf("Writers.PhotoTexts = %+v", got)
	}
}
