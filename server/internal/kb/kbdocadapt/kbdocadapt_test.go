package kbdocadapt

import (
	"bytes"
	"context"
	"testing"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/kb"
)

// newTestEngine builds a writable real *kb.Engine over a temp store, with the
// same minimal wiring the in-package golden engine uses. The adapter must work
// against the real use cases, not a stub.
func newTestEngine(t *testing.T) *kb.Engine {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("kb.NewStore: %v", err)
	}
	return &kb.Engine{Store: st, Logf: func(string, ...any) {}}
}

// TestAdapterKBDocFullChain drives all six adapter use cases through the
// adapter against a real engine: Commit creates the domain, ReadSnapshot reads
// it back, UpdateBook CAS-writes the photos book, PutAsset/GetAsset round-trip
// bytes and List surfaces the domain.
func TestAdapterKBDocFullChain(t *testing.T) {
	ctx := context.Background()
	store := New(newTestEngine(t))

	const domain = kbdoc.DomainID("b23a-adapter-chain")
	segments := []byte(`[{"start":0,"end":9,"text":"hello kbdoc"}]`)
	summary := []byte("# Summary\n\nThe adapter forwards every use case.")

	receipt, err := store.Commit(ctx, kbdoc.Commit{
		DomainID:       domain,
		BaseRevision:   0,
		IdempotencyKey: "adapter-create-1",
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocSegments, Content: segments},
			{Kind: kbdoc.DocSummary, Content: summary},
		},
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if !receipt.Created || receipt.Revision != 1 || receipt.DomainID != domain {
		t.Fatalf("unexpected create receipt: %+v", receipt)
	}

	snap, err := store.ReadSnapshot(ctx, domain, kbdoc.DocSegments, kbdoc.DocSummary)
	if err != nil {
		t.Fatalf("ReadSnapshot: %v", err)
	}
	if snap.DomainID != domain || snap.Revision != receipt.Revision {
		t.Fatalf("snapshot identity/revision = %+v", snap)
	}
	var sawSegments, sawSummary bool
	for _, p := range snap.Parts {
		switch p.Kind {
		case kbdoc.DocSegments:
			sawSegments = true
			if !bytes.Contains(p.Content, []byte("hello kbdoc")) {
				t.Errorf("segments content not round-tripped: %q", p.Content)
			}
		case kbdoc.DocSummary:
			sawSummary = true
			if !bytes.Contains(p.Content, []byte("forwards every use case")) {
				t.Errorf("summary content not round-tripped: %q", p.Content)
			}
		}
	}
	if !sawSegments || !sawSummary {
		t.Fatalf("ReadSnapshot parts missing segments=%v summary=%v: %+v", sawSegments, sawSummary, snap.Parts)
	}

	// A Commit-created domain has meta.json, so the photos book starts at rev 0
	// even though photos.json does not exist yet; the CAS patch creates it.
	bookRev, err := store.UpdateBook(ctx, domain, kbdoc.BookPatch{
		Book:     kbdoc.BookPhotos,
		Revision: 0,
		Data:     []byte(`{"next":1,"rev":0,"photos":[]}`),
	})
	if err != nil {
		t.Fatalf("UpdateBook photos: %v", err)
	}
	if bookRev != 1 {
		t.Fatalf("UpdateBook revision = %d, want 1", bookRev)
	}

	assetData := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a}, 4)
	ref, err := store.PutAsset(ctx, domain, kbdoc.AssetPut{
		ID:   "adapter-asset-1",
		Kind: kbdoc.AssetImage,
		MIME: "image/png",
		Data: assetData,
	})
	if err != nil {
		t.Fatalf("PutAsset: %v", err)
	}
	if ref.ID == "" {
		t.Fatal("PutAsset returned an empty asset ref")
	}

	chunk, err := store.GetAsset(ctx, domain, ref.ID, 0, 1<<20)
	if err != nil {
		t.Fatalf("GetAsset: %v", err)
	}
	if !bytes.Equal(chunk.Data, assetData) {
		t.Fatalf("GetAsset data = %d bytes, want %d", len(chunk.Data), len(assetData))
	}
	if chunk.HasMore {
		t.Fatal("a small asset read in one bounded chunk must not report more")
	}

	page, err := store.List(ctx, kbdoc.ListQuery{Limit: 50})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, item := range page.Items {
		if item.DomainID == domain {
			found = true
		}
	}
	if !found {
		t.Fatalf("List did not contain %s: %+v", domain, page.Items)
	}
}

// TestAdapterNilEngineFailClosed guarantees a nil engine never panics and every
// method answers with the domain-neutral unavailable error.
func TestAdapterNilEngineFailClosed(t *testing.T) {
	ctx := context.Background()
	a := New(nil)
	if a == nil {
		t.Fatal("New(nil) must return a non-nil fail-closed adapter")
	}
	id := kbdoc.DomainID("unused")

	if _, err := a.Commit(ctx, kbdoc.Commit{DomainID: id}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("Commit nil engine: code = %v, want %s", kbdoc.ErrorCodeOf(err), kbdoc.CodeUnavailable)
	}
	if _, err := a.UpdateBook(ctx, id, kbdoc.BookPatch{}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("UpdateBook nil engine: code = %v", kbdoc.ErrorCodeOf(err))
	}
	if _, err := a.PutAsset(ctx, id, kbdoc.AssetPut{}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("PutAsset nil engine: code = %v", kbdoc.ErrorCodeOf(err))
	}
	if _, err := a.GetAsset(ctx, id, "x", 0, 10); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("GetAsset nil engine: code = %v", kbdoc.ErrorCodeOf(err))
	}
	if _, err := a.ReadSnapshot(ctx, id); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("ReadSnapshot nil engine: code = %v", kbdoc.ErrorCodeOf(err))
	}
	if _, err := a.ReadPart(ctx, id, kbdoc.DocMinutes); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("ReadPart nil engine: code = %v, want %s", kbdoc.ErrorCodeOf(err), kbdoc.CodeUnavailable)
	}
	if _, err := a.ReadBook(ctx, id, kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("ReadBook nil engine: code = %v, want %s", kbdoc.ErrorCodeOf(err), kbdoc.CodeUnavailable)
	}
	if _, err := a.List(ctx, kbdoc.ListQuery{}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeUnavailable {
		t.Errorf("List nil engine: code = %v", kbdoc.ErrorCodeOf(err))
	}
}

// TestAdapterReadPartReadBookForward verifies the selective methods forward to
// the real Core use cases and preserve the not-found code.
func TestAdapterReadPartReadBookForward(t *testing.T) {
	ctx := context.Background()
	a := New(newTestEngine(t))
	domain := kbdoc.DomainID("b25a5-adapter-selective")

	if _, err := a.ReadPart(ctx, domain, kbdoc.DocMinutes); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("ReadPart missing domain: %v", err)
	}
	if _, err := a.ReadBook(ctx, domain, kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("ReadBook missing domain: %v", err)
	}

	if _, err := a.Commit(ctx, kbdoc.Commit{
		DomainID:     domain,
		BaseRevision: 0,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMinutes, Content: []byte(`{"version":1,"title":"Selective"}`)}},
	}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	part, err := a.ReadPart(ctx, domain, kbdoc.DocMinutes)
	if err != nil {
		t.Fatalf("ReadPart: %v", err)
	}
	if part.Kind != kbdoc.DocMinutes || !bytes.Contains(part.Content, []byte("Selective")) {
		t.Fatalf("unexpected part: %+v", part)
	}

	if _, err := a.ReadBook(ctx, domain, kbdoc.BookPhotos); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("ReadBook absent book: code %q err %v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := a.UpdateBook(ctx, domain, kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 0, Data: []byte(`{"next":1,"rev":0,"photos":[]}`),
	}); err != nil {
		t.Fatalf("UpdateBook: %v", err)
	}
	book, err := a.ReadBook(ctx, domain, kbdoc.BookPhotos)
	if err != nil {
		t.Fatalf("ReadBook: %v", err)
	}
	if book.Book != kbdoc.BookPhotos || book.Revision != 1 {
		t.Fatalf("unexpected book: %+v", book)
	}
}
