package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
)

// kbdocTestEngine builds a writable engine with retention disabled so fixed
// fixtures never land outside the retention window.
func kbdocTestEngine(t *testing.T) *Engine {
	t.Helper()
	e := goldenEngine(t, nil)
	e.RecordingDaysFunc = func() int { return 0 }
	return e
}

func kbdocSeed(t *testing.T, e *Engine, id string, at time.Time, texts ...string) {
	t.Helper()
	u := recUpload(1, at.Add(-time.Minute), true, texts...)
	if _, err := e.PutRecording(id, u, at); err != nil {
		t.Fatalf("seed %s: %v", id, err)
	}
}

func kbdocSegmentsJSON(texts ...string) []byte {
	segs := make([]RecordingSegment, 0, len(texts))
	for i, text := range texts {
		segs = append(segs, RecordingSegment{Start: float64(i * 10), End: float64(i*10 + 9), Text: text})
	}
	raw, err := json.Marshal(segs)
	if err != nil {
		panic(err)
	}
	return raw
}

func TestKBDocCommitDomainCreateCASAndConflict(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()

	// Create-only commit at base revision zero.
	receipt, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:       kbdoc.DomainID(recID),
		BaseRevision:   0,
		IdempotencyKey: "create-1",
		Docs: []kbdoc.DocPart{{
			Kind:    kbdoc.DocSegments,
			Content: kbdocSegmentsJSON("first line", "second line"),
		}},
	})
	if err != nil {
		t.Fatalf("create commit: %v", err)
	}
	if !receipt.Created || receipt.Revision != 1 || receipt.DomainID != kbdoc.DomainID(recID) {
		t.Fatalf("unexpected create receipt: %+v", receipt)
	}

	// A second create at base zero conflicts (the domain exists).
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{DomainID: kbdoc.DomainID(recID), BaseRevision: 0}); err == nil ||
		kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected create conflict, got %v", err)
	}

	// Update at the correct base revision with a new transcript bumps to 2;
	// an auxiliary summary part rides along in the same commit.
	receipt, err = k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(recID),
		BaseRevision: 1,
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON("revised line")},
			{Kind: kbdoc.DocSummary, Content: []byte("# Summary\n\nDone.")},
		},
	})
	if err != nil {
		t.Fatalf("update commit: %v", err)
	}
	if receipt.Revision != 2 || receipt.Created {
		t.Fatalf("unexpected update receipt: %+v", receipt)
	}

	// A stale base conflicts.
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{DomainID: kbdoc.DomainID(recID), BaseRevision: 1}); err == nil ||
		kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected stale-base conflict, got %v", err)
	}

	// Validation: illegal domain id and too many parts.
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{DomainID: "bad/id"}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("expected invalid domain, got %v", err)
	}
	big := kbdoc.Commit{DomainID: kbdoc.DomainID(recID), BaseRevision: 2}
	for i := 0; i < kbdoc.MaxDocParts+1; i++ {
		big.Docs = append(big.Docs, kbdoc.DocPart{Kind: kbdoc.DocSummary, Content: []byte("x")})
	}
	if _, err := k.CommitDomain(ctx, big); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("expected too-many-parts invalid, got %v", err)
	}
}

func TestKBDocUpdateBookPhotosCASSuccessAndConflict(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "meeting one")

	empty, _ := json.Marshal(photoBook{Next: 1, Rev: 0, Photos: []storedPhoto{}})
	rev, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 0, Data: empty,
	})
	if err != nil {
		t.Fatalf("photos CAS 0->1: %v", err)
	}
	if rev != 1 {
		t.Fatalf("want new rev 1, got %d", rev)
	}

	// Stale revision conflicts.
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 0, Data: empty,
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected photos conflict, got %v", err)
	}

	// Apply a real photo at base 1; the Core normalizes Next and writes photos.md.
	withPhoto, _ := json.Marshal(photoBook{Next: 2, Rev: 1, Photos: []storedPhoto{{
		N: 1, ID: "11111111-1111-4111-8111-111111111111", Mime: PhotoJPEG,
		Width: 10, Height: 10, Caption: "whiteboard", AddedAt: at,
	}}})
	rev, err = k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 1, Data: withPhoto,
	})
	if err != nil {
		t.Fatalf("photos CAS 1->2: %v", err)
	}
	if rev != 2 {
		t.Fatalf("want rev 2, got %d", rev)
	}
	b, err := e.Store.readPhotos(recID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Rev != 2 || b.Next < 2 || len(b.Photos) != 1 || b.Photos[0].Caption != "whiteboard" {
		t.Fatalf("book not persisted as expected: %+v", b)
	}

	// Unknown domain -> not found.
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID2), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 0, Data: empty,
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("expected not_found, got %v", err)
	}
}

func TestKBDocUpdateBookArtifactsAndMeetingCAS(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "meeting two")

	art, _ := json.Marshal(artifactBook{Next: 1, Rev: 0, Artifacts: []storedArtifact{}})
	rev, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookArtifacts, Revision: 0, Data: art,
	})
	if err != nil || rev != 1 {
		t.Fatalf("artifacts CAS: rev=%d err=%v", rev, err)
	}
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookArtifacts, Revision: 0, Data: art,
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected artifacts conflict, got %v", err)
	}

	// Meeting CAS starts at revision sum 0 and bumps the changed part.
	meeting := []byte(`{"room":{"state":"started","session_id":"s1"}}`)
	rev, err = k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: 0, Data: meeting,
	})
	if err != nil {
		t.Fatalf("meeting CAS 0: %v", err)
	}
	if rev <= 0 {
		t.Fatalf("meeting revision should advance, got %d", rev)
	}
	// Stale meeting base conflicts.
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: 0, Data: meeting,
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected meeting conflict, got %v", err)
	}
	// The current revision is accepted and an identical replacement is a no-op.
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: rev, Data: meeting,
	}); err != nil {
		t.Fatalf("meeting same revision replay: %v", err)
	}
}

func TestKBDocPutGetAssetChunksAndBounds(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "asset meeting")

	payload := bytes.Repeat([]byte("abcdefghij"), 100) // 1000 bytes
	ref, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "img-1", Kind: kbdoc.AssetImage, MIME: "image/png", Data: payload,
	})
	if err != nil {
		t.Fatalf("put asset: %v", err)
	}
	if ref.Bytes != int64(len(payload)) || ref.SHA256 == "" || ref.ID != "img-1" {
		t.Fatalf("bad ref: %+v", ref)
	}

	// Idempotent same id + same content returns the same ref.
	ref2, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "img-1", Kind: kbdoc.AssetImage, MIME: "image/png", Data: payload,
	})
	if err != nil || ref2.SHA256 != ref.SHA256 {
		t.Fatalf("idempotent replay failed: %+v err=%v", ref2, err)
	}
	// Same id different content is a conflict.
	if _, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "img-1", Kind: kbdoc.AssetImage, MIME: "image/png", Data: []byte("different"),
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("expected asset conflict, got %v", err)
	}

	// Chunk through the whole payload with a 128-byte window.
	var got bytes.Buffer
	offset := int64(0)
	for {
		chunk, err := k.GetAsset(ctx, kbdoc.DomainID(recID), "img-1", offset, 128)
		if err != nil {
			t.Fatalf("get chunk at %d: %v", offset, err)
		}
		got.Write(chunk.Data)
		if !chunk.HasMore {
			if chunk.Next != 0 {
				t.Fatalf("final chunk Next should be 0, got %d", chunk.Next)
			}
			break
		}
		if chunk.Next <= offset {
			t.Fatalf("cursor did not advance: offset=%d next=%d", offset, chunk.Next)
		}
		offset = chunk.Next
	}
	if !bytes.Equal(got.Bytes(), payload) {
		t.Fatalf("reassembled payload mismatch: len %d want %d", got.Len(), len(payload))
	}

	// A final slice at the exact end is valid and empty.
	end, err := k.GetAsset(ctx, kbdoc.DomainID(recID), "img-1", int64(len(payload)), 128)
	if err != nil || len(end.Data) != 0 || end.HasMore {
		t.Fatalf("end slice: %+v err=%v", end, err)
	}

	// Bounds / rejection.
	for _, tc := range []struct {
		name   string
		offset int64
		max    int64
	}{
		{"negative offset", -1, 128},
		{"zero max", 0, 0},
		{"negative max", 0, -1},
		{"max over cap", 0, kbdocMaxChunkBytes + 1},
		{"offset beyond end", int64(len(payload)) + 1, 128},
	} {
		if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), "img-1", tc.offset, tc.max); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
			t.Errorf("%s: want invalid_params, got %v", tc.name, err)
		}
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), "nope", 0, 128); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing asset want not_found, got %v", err)
	}
	if _, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "big", Kind: kbdoc.AssetImage, MIME: "image/jpeg", Data: make([]byte, kbdoc.MaxAssetBytes+1),
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("oversize asset want invalid_params, got %v", err)
	}
	if _, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "../escape", Kind: kbdoc.AssetImage, MIME: "image/png", Data: []byte("x"),
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("path-like asset id want invalid_params, got %v", err)
	}
	if _, err := k.PutAsset(ctx, kbdoc.DomainID(recID2), kbdoc.AssetPut{
		ID: "x", Kind: kbdoc.AssetImage, MIME: "image/png", Data: []byte("x"),
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("asset on missing domain want not_found, got %v", err)
	}
}

func TestKBDocReadSnapshotAggregatesPartsBooksAssets(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "alpha", "beta")

	// Add minutes and a bounded asset through the use cases.
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(recID),
		BaseRevision: 1,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMinutes, Content: []byte(`{"markdown":"# Minutes\n\n- a decision"}`)}},
	}); err != nil {
		t.Fatalf("minutes commit: %v", err)
	}
	if _, err := k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: "pic-9", Kind: kbdoc.AssetImage, MIME: "image/jpeg", Data: []byte("jpeg-bytes"),
	}); err != nil {
		t.Fatal(err)
	}
	book, _ := json.Marshal(photoBook{Next: 1, Rev: 0})
	if _, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
		Book: kbdoc.BookPhotos, Revision: 0, Data: book,
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID),
		kbdoc.DocMeta, kbdoc.DocSegments, kbdoc.DocTranscript, kbdoc.DocMinutes)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[kbdoc.DocKind]bool{}
	for _, p := range snap.Parts {
		kinds[p.Kind] = true
		if len(p.Content) == 0 {
			t.Errorf("empty part %s", p.Kind)
		}
	}
	for _, want := range []kbdoc.DocKind{kbdoc.DocMeta, kbdoc.DocSegments, kbdoc.DocTranscript, kbdoc.DocMinutes} {
		if !kinds[want] {
			t.Errorf("snapshot missing part %s; have %+v", want, kinds)
		}
	}
	if len(snap.Books) != 1 { // only photos.json exists after the UpdateBook call
		t.Fatalf("want 1 book (photos), got %d: %+v", len(snap.Books), snap.Books)
	}
	if snap.Books[0].Book != kbdoc.BookPhotos || snap.Books[0].Revision != 1 {
		t.Fatalf("unexpected photo book patch: %+v", snap.Books[0])
	}
	if len(snap.Assets) != 1 || snap.Assets[0].ID != "pic-9" {
		t.Fatalf("want one asset ref pic-9, got %+v", snap.Assets)
	}
	if snap.Revision <= 0 || snap.UpdatedAt.IsZero() {
		t.Fatalf("snapshot missing revision/updated: %+v", snap)
	}

	// Unknown kind is rejected.
	if _, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID), kbdoc.DocKind("nope")); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("unknown kind want invalid, got %v", err)
	}
	// Missing domain.
	if _, err := k.ReadSnapshot(ctx, kbdoc.DomainID(recID2)); kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing snapshot want not_found, got %v", err)
	}
}

func TestKBDocListPaginationCursor(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	ids := []string{recID, recID2, "33333333-3333-4333-8333-333333333333"}
	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	for i, id := range ids {
		at := base.Add(time.Duration(i+1) * time.Hour)
		kbdocSeed(t, e, id, at, fmt.Sprintf("meeting %d", i))
	}

	page, err := k.List(ctx, kbdoc.ListQuery{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || !page.More || page.Next == "" {
		t.Fatalf("page1 bad: %+v", page)
	}
	// Newest first: ids[2], ids[1].
	if page.Items[0].DomainID != kbdoc.DomainID(ids[2]) || page.Items[1].DomainID != kbdoc.DomainID(ids[1]) {
		t.Fatalf("page1 order wrong: %s, %s", page.Items[0].DomainID, page.Items[1].DomainID)
	}
	if len(page.Items[0].Parts) != 0 || len(page.Items[0].Assets) != 0 {
		t.Fatalf("list items must be metadata-only: %+v", page.Items[0])
	}

	page2, err := k.List(ctx, kbdoc.ListQuery{Limit: 2, Cursor: page.Next})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Items) != 1 || page2.More || page2.Next != "" {
		t.Fatalf("page2 bad: %+v", page2)
	}
	if page2.Items[0].DomainID != kbdoc.DomainID(ids[0]) {
		t.Fatalf("page2 should hold oldest %s, got %s", ids[0], page2.Items[0].DomainID)
	}

	// Default limit and clamping do not error on a small store.
	if _, err := k.List(ctx, kbdoc.ListQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.List(ctx, kbdoc.ListQuery{Limit: -1}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("negative limit want invalid, got %v", err)
	}
	if _, err := k.List(ctx, kbdoc.ListQuery{Cursor: "not-base64!!"}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("bad cursor want invalid, got %v", err)
	}
}

// TestKBDocConcurrentRace exercises the coarse entries under -race: many
// goroutines commit distinct domains and CAS the same book/assets. CAS
// conflicts are expected and must surface as kbdoc conflict errors, never as a
// data race or a panic.
func TestKBDocConcurrentRace(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)

	const n = 16
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("%08x-0000-4000-8000-%012x", i, i)
			_, _ = k.CommitDomain(ctx, kbdoc.Commit{
				DomainID:     kbdoc.DomainID(id),
				BaseRevision: 0,
				Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON(fmt.Sprintf("line %d", i))}},
			})
			_, _ = k.PutAsset(ctx, kbdoc.DomainID(id), kbdoc.AssetPut{
				ID: "a", Kind: kbdoc.AssetFile, MIME: "application/octet-stream", Data: []byte("payload"),
			})
			_, _ = k.GetAsset(ctx, kbdoc.DomainID(id), "a", 0, 8)
			_, _ = k.ReadSnapshot(ctx, kbdoc.DomainID(id), kbdoc.DocMeta)
		}(i)
	}
	wg.Wait()

	// Concurrent CAS on one photos book: exactly one writer wins each revision.
	kbdocSeed(t, e, recID, at, "race meeting")
	book, _ := json.Marshal(photoBook{Next: 1, Rev: 0})
	var casWG sync.WaitGroup
	var wins int64
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		casWG.Add(1)
		go func() {
			defer casWG.Done()
			rev, err := k.UpdateBook(ctx, kbdoc.DomainID(recID), kbdoc.BookPatch{
				Book: kbdoc.BookPhotos, Revision: 0, Data: book,
			})
			if err == nil && rev == 1 {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	casWG.Wait()
	if wins != 1 {
		t.Fatalf("exactly one CAS writer should win, got %d", wins)
	}
}

func TestKBDocErrorCodeMappingHelpers(t *testing.T) {
	err := kbdocConflict("revision", "x")
	if kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("code mapping: %v", err)
	}
	if kbdoc.ErrorCodeOf(errors.New("plain")) != "" {
		t.Fatal("plain error should carry no kbdoc code")
	}
}

func TestKBDocCommitDomainCreateWithoutMetaStillPersists(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID2)

	// A create-only commit (base revision zero) that carries only an asset and
	// no meta/segments part must still write meta.json: the store recognizes a
	// domain by that file, so skipping commitRecording here would leave the
	// asset in an unreachable ghost directory.
	payload := []byte("asset-only-create-bytes")
	receipt, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		Assets: []kbdoc.AssetPut{{
			ID: "a-only", Kind: kbdoc.AssetImage, MIME: "image/png", Data: payload,
		}},
	})
	if err != nil {
		t.Fatalf("asset-only create commit: %v", err)
	}
	if !receipt.Created || receipt.Revision != 1 || receipt.Unchanged {
		t.Fatalf("unexpected create receipt: %+v", receipt)
	}

	// The domain is now resolvable and listed.
	if _, _, err := k.requireDomain(id); err != nil {
		t.Fatalf("domain not persisted after asset-only create: %v", err)
	}
	page, err := k.List(ctx, kbdoc.ListQuery{Limit: 50})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, item := range page.Items {
		if item.DomainID == id {
			found = true
		}
	}
	if !found {
		t.Fatalf("asset-only-created domain missing from list: %+v", page.Items)
	}

	// Its asset is reachable through the manifest path.
	chunk, err := k.GetAsset(ctx, id, "a-only", 0, kbdoc.MaxAssetBytes)
	if err != nil {
		t.Fatalf("get asset after create: %v", err)
	}
	if !bytes.Equal(chunk.Data, payload) || chunk.HasMore {
		t.Fatalf("asset payload mismatch: hasMore=%v len=%d", chunk.HasMore, len(chunk.Data))
	}
}

// TestKBDocCommitDomainPreflightFailuresLeaveNoDomain closes P2-1: a create
// commit (base_revision 0) whose auxiliary payload is invalid or whose CAS
// base is stale must fail before any disk write, so the domain does not exist
// and the unchanged base_revision 0 retry succeeds.
func TestKBDocCommitDomainPreflightFailuresLeaveNoDomain(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()

	validPhotos, _ := json.Marshal(photoBook{Next: 1, Rev: 0, Photos: []storedPhoto{}})
	cases := []struct {
		name     string
		commit   kbdoc.Commit
		wantCode kbdoc.ErrorCode
	}{
		{
			name: "invalid minutes JSON",
			commit: kbdoc.Commit{Docs: []kbdoc.DocPart{
				{Kind: kbdoc.DocMinutes, Content: []byte("{not-json")},
			}},
			wantCode: kbdoc.CodeInvalidParams,
		},
		{
			name: "invalid meeting JSON",
			commit: kbdoc.Commit{Docs: []kbdoc.DocPart{
				{Kind: kbdoc.DocMeeting, Content: []byte("{not-json")},
			}},
			wantCode: kbdoc.CodeInvalidParams,
		},
		{
			name: "invalid book JSON",
			commit: kbdoc.Commit{ReplaceBooks: []kbdoc.BookPatch{
				{Book: kbdoc.BookPhotos, Revision: 0, Data: []byte("{not-json")},
			}},
			wantCode: kbdoc.CodeInvalidParams,
		},
		{
			name: "stale photos book revision on create",
			commit: kbdoc.Commit{ReplaceBooks: []kbdoc.BookPatch{
				{Book: kbdoc.BookPhotos, Revision: 7, Data: validPhotos},
			}},
			wantCode: kbdoc.CodeConflict,
		},
		{
			name: "stale meeting book revision on create",
			commit: kbdoc.Commit{ReplaceBooks: []kbdoc.BookPatch{
				{Book: kbdoc.BookMeeting, Revision: 3, Data: []byte(`{"room":{"state":"started"}}`)},
			}},
			wantCode: kbdoc.CodeConflict,
		},
		{
			name: "meeting doc part with meeting book patch",
			commit: kbdoc.Commit{
				Docs: []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: []byte(`{"room":{"state":"started"}}`)}},
				ReplaceBooks: []kbdoc.BookPatch{
					{Book: kbdoc.BookMeeting, Revision: 0, Data: []byte(`{"room":{"state":"started"}}`)},
				},
			},
			wantCode: kbdoc.CodeConflict,
		},
		{
			name: "reserved legacy asset id",
			commit: kbdoc.Commit{Assets: []kbdoc.AssetPut{{
				ID: "photo-1", Kind: kbdoc.AssetImage, MIME: "image/png", Data: []byte("bytes"),
			}}},
			wantCode: kbdoc.CodeInvalidParams,
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := kbdoc.DomainID(fmt.Sprintf("b0000000-0000-4000-8000-%012x", i+1))
			tc.commit.DomainID = id
			tc.commit.BaseRevision = 0

			if _, err := k.CommitDomain(ctx, tc.commit); kbdoc.ErrorCodeOf(err) != tc.wantCode {
				t.Fatalf("want %s, got %v", tc.wantCode, err)
			}
			if _, ok := e.Store.Recording(string(id)); ok {
				t.Fatalf("failed preflight must not create domain %s", id)
			}

			// The corrected create with the same base_revision 0 must succeed.
			receipt, err := k.CommitDomain(ctx, kbdoc.Commit{
				DomainID:     id,
				BaseRevision: 0,
				Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON("retry line")}},
			})
			if err != nil {
				t.Fatalf("base_revision 0 retry after preflight failure: %v", err)
			}
			if !receipt.Created || receipt.Revision != 1 {
				t.Fatalf("unexpected retry receipt: %+v", receipt)
			}
		})
	}
}

// meetingCASRevision reads the meeting book's scalar CAS token from a snapshot.
func meetingCASRevision(t *testing.T, snap kbdoc.Snapshot) int64 {
	t.Helper()
	for _, b := range snap.Books {
		if b.Book == kbdoc.BookMeeting {
			return b.Revision
		}
	}
	return 0
}

func storedMeetingSession(t *testing.T, e *Engine, rid string) string {
	t.Helper()
	r, ok := e.Store.Recording(rid)
	if !ok || r.Conv == nil || r.Conv.Room == nil {
		return ""
	}
	return r.Conv.Room.SessionID
}

// TestKBDocCommitDomainMeetingCASConflict closes P2-2: a pure DocMeeting
// commit enforces the meeting book CAS. A stale revision conflicts without
// overwriting the newer write; reading the new revision and retrying succeeds.
func TestKBDocCommitDomainMeetingCASConflict(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID)

	created, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON("meeting cas")}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	recordRev := created.Revision

	meetingA := []byte(`{"room":{"state":"started","session_id":"sess-a"}}`)
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: recordRev,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: meetingA}},
	}); err != nil {
		t.Fatalf("first meeting commit at rev 0: %v", err)
	}
	if got := storedMeetingSession(t, e, recID); got != "sess-a" {
		t.Fatalf("first meeting not persisted, session=%q", got)
	}

	snap, err := k.ReadSnapshot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	revA := meetingCASRevision(t, snap)
	if revA <= 0 {
		t.Fatalf("meeting revision should advance after first write, got %d", revA)
	}

	// A second commit still based on the old revision 0 must conflict and
	// must not overwrite session A.
	meetingB := []byte(`{"room":{"state":"started","session_id":"sess-b"}}`)
	_, err = k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: recordRev, // meeting-only commits do not advance the record rev
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: meetingB}},
	})
	var ke *kbdoc.Error
	if !errors.As(err, &ke) || ke.Code != kbdoc.CodeConflict || ke.Field != "revision" {
		t.Fatalf("want revision conflict, got %v", err)
	}
	if got := storedMeetingSession(t, e, recID); got != "sess-a" {
		t.Fatalf("stale meeting commit overwrote session: %q", got)
	}

	// Re-reading the current meeting revision and retrying succeeds.
	snap, err = k.ReadSnapshot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: recordRev,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: meetingCASRevision(t, snap), Content: meetingB}},
	}); err != nil {
		t.Fatalf("meeting commit at fresh revision: %v", err)
	}
	if got := storedMeetingSession(t, e, recID); got != "sess-b" {
		t.Fatalf("retry did not persist session B, got %q", got)
	}
}

// TestKBDocCommitDomainChainedBookPatches verifies that several replacements
// of the same book in one commit chain through the simulated revisions and the
// locked apply produces the same result.
func TestKBDocCommitDomainChainedBookPatches(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID)
	empty, _ := json.Marshal(photoBook{Next: 1, Rev: 0, Photos: []storedPhoto{}})

	// A stale second patch inside the same create must fail before the domain
	// exists (the first patch would have advanced the book to revision 1).
	_, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		ReplaceBooks: []kbdoc.BookPatch{
			{Book: kbdoc.BookPhotos, Revision: 0, Data: empty},
			{Book: kbdoc.BookPhotos, Revision: 0, Data: empty},
		},
	})
	if kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("want chained conflict, got %v", err)
	}
	if _, ok := e.Store.Recording(recID); ok {
		t.Fatal("chained-CAS failure must leave no domain")
	}

	// Correctly chained bases 0 then 1 both apply.
	receipt, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		ReplaceBooks: []kbdoc.BookPatch{
			{Book: kbdoc.BookPhotos, Revision: 0, Data: empty},
			{Book: kbdoc.BookPhotos, Revision: 1, Data: empty},
		},
	})
	if err != nil {
		t.Fatalf("chained book patches: %v", err)
	}
	if !receipt.Created {
		t.Fatalf("want created receipt: %+v", receipt)
	}
	b, err := e.Store.readPhotos(recID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Rev != 2 {
		t.Fatalf("want final photos rev 2, got %d", b.Rev)
	}
}

// TestKBDocCommitDomainMeetingCASConcurrent runs the stale meeting CAS under
// -race: N pure DocMeeting commits all base on revision zero; exactly one wins
// and the rest conflict, with no data race or silent overwrite.
func TestKBDocCommitDomainMeetingCASConcurrent(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID2)

	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON("race meeting")}},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	var wins, conflicts int
	var winnerSession string
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			session := fmt.Sprintf("race-sess-%d", i)
			content := []byte(fmt.Sprintf(`{"room":{"state":"started","session_id":"%s"}}`, session))
			_, err := k.CommitDomain(ctx, kbdoc.Commit{
				DomainID:     id,
				BaseRevision: 1,
				Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: content}},
			})
			mu.Lock()
			defer mu.Unlock()
			switch kbdoc.ErrorCodeOf(err) {
			case "":
				wins++
				winnerSession = session
			case kbdoc.CodeConflict:
				conflicts++
			default:
				t.Errorf("unexpected meeting commit error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if wins != 1 || conflicts != n-1 {
		t.Fatalf("want exactly 1 win and %d conflicts, got wins=%d conflicts=%d", n-1, wins, conflicts)
	}
	if got := storedMeetingSession(t, e, string(id)); got != winnerSession {
		t.Fatalf("stored session %q does not match winner %q", got, winnerSession)
	}
}

// kbdocHandoffOnlyMeetingJSON builds a whole meeting replacement that changes
// only Handoffs, a field meetingParts does not enumerate.
func kbdocHandoffOnlyMeetingJSON(handoffID string) []byte {
	return []byte(fmt.Sprintf(
		`{"handoffs":[{"id":%q,"at":"2026-12-18T10:00:00Z","state":"sent"}]}`,
		handoffID,
	))
}

// storedMeetingConv reads the persisted meeting.json through the store, which
// re-reads and decodes the file on every call.
func storedMeetingConv(t *testing.T, e *Engine, rid string) Meeting {
	t.Helper()
	r, ok := e.Store.Recording(rid)
	if !ok {
		t.Fatalf("domain %s missing", rid)
	}
	if r.Conv == nil {
		return Meeting{}
	}
	return r.Conv.Clone()
}

// coreRevisionOf reads the persisted core meta revision.
func coreRevisionOf(st *Store, rid string) int64 {
	r, ok := st.Recording(rid)
	if !ok {
		return -1
	}
	return r.Revision
}

func storedHandoffIDs(m Meeting) []string {
	out := make([]string, 0, len(m.Handoffs))
	for _, h := range m.Handoffs {
		out = append(out, string(h.ID))
	}
	return out
}

// TestKBDocMeetingUntrackedChangePersistsAndBumpsCAS closes P1 + P2-1: a
// meeting change confined to Handoffs (which meetingParts does not diff) must
// still be persisted and must advance the scalar meeting revision by one, both
// through CommitDomain(DocMeeting) and UpdateBook(BookMeeting). A caller holding
// the old revision must then conflict and must not overwrite the newer handoff.
func TestKBDocMeetingUntrackedChangePersistsAndBumpsCAS(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	// --- CommitDomain(DocMeeting), handoffs-only ---------------------------
	id := kbdoc.DomainID(recID)
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 0,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocSegments, Content: kbdocSegmentsJSON("handoff meeting")}},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := meetingBookRevision(storedMeetingConv(t, e, recID)); got != 0 {
		t.Fatalf("fresh meeting revision want 0, got %d", got)
	}

	first := kbdocHandoffOnlyMeetingJSON("handoff-1")
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 1,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: first}},
	}); err != nil {
		t.Fatalf("handoff-only DocMeeting commit: %v", err)
	}
	got := storedMeetingConv(t, e, recID)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "handoff-1" {
		t.Fatalf("handoff change was silently dropped: %+v", got.Handoffs)
	}
	rev1 := meetingBookRevision(got)
	if rev1 != 1 {
		t.Fatalf("handoff-only write must advance the CAS token to 1, got %d (revs=%v)", rev1, got.Revs)
	}

	// The old revision 0 conflicts and must not overwrite handoff-1.
	stale := kbdocHandoffOnlyMeetingJSON("handoff-stale")
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 1,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: stale}},
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("stale handoff commit want conflict, got %v", err)
	}
	got = storedMeetingConv(t, e, recID)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "handoff-1" {
		t.Fatalf("stale commit overwrote the persisted handoff: %+v", got.Handoffs)
	}

	// A second handoffs-only write at the fresh token advances exactly once.
	second := kbdocHandoffOnlyMeetingJSON("handoff-2")
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 1,
		Docs:         []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: rev1, Content: second}},
	}); err != nil {
		t.Fatalf("second handoff DocMeeting commit: %v", err)
	}
	got = storedMeetingConv(t, e, recID)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "handoff-2" {
		t.Fatalf("second handoff write wrong: %+v", got.Handoffs)
	}
	if rev2 := meetingBookRevision(got); rev2 != rev1+1 {
		t.Fatalf("second handoff write want revision %d, got %d", rev1+1, rev2)
	}

	// --- UpdateBook(BookMeeting), handoffs-only ---------------------------
	bookID := kbdoc.DomainID(recID2)
	kbdocSeed(t, e, recID2, at, "handoff book meeting")
	bookFirst := kbdocHandoffOnlyMeetingJSON("book-handoff-1")
	bookRev, err := k.UpdateBook(ctx, bookID, kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: 0, Data: bookFirst,
	})
	if err != nil {
		t.Fatalf("handoff-only BookMeeting update: %v", err)
	}
	if bookRev != 1 {
		t.Fatalf("BookMeeting handoff update want rev 1, got %d", bookRev)
	}
	got = storedMeetingConv(t, e, recID2)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "book-handoff-1" {
		t.Fatalf("book handoff change was dropped: %+v", got.Handoffs)
	}

	// Stale token conflicts and does not overwrite.
	if _, err := k.UpdateBook(ctx, bookID, kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: 0, Data: kbdocHandoffOnlyMeetingJSON("book-stale"),
	}); kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("stale BookMeeting want conflict, got %v", err)
	}
	got = storedMeetingConv(t, e, recID2)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "book-handoff-1" {
		t.Fatalf("stale BookMeeting overwrote handoff: %+v", got.Handoffs)
	}

	// Fresh token succeeds and advances.
	bookRev2, err := k.UpdateBook(ctx, bookID, kbdoc.BookPatch{
		Book: kbdoc.BookMeeting, Revision: bookRev, Data: kbdocHandoffOnlyMeetingJSON("book-handoff-2"),
	})
	if err != nil {
		t.Fatalf("fresh BookMeeting handoff update: %v", err)
	}
	if bookRev2 != bookRev+1 {
		t.Fatalf("BookMeeting want rev %d, got %d", bookRev+1, bookRev2)
	}
}

// TestKBDocCommitDomainMeetingBookPatchUntrackedChange covers the
// ReplaceBooks(BookMeeting) path inside CommitDomain with a handoffs-only
// change: the locked apply must persist it and move the CAS token.
func TestKBDocCommitDomainMeetingBookPatchUntrackedChange(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID)
	kbdocSeed(t, e, recID, time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC), "book patch meeting")

	_, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     id,
		BaseRevision: 1,
		ReplaceBooks: []kbdoc.BookPatch{{
			Book: kbdoc.BookMeeting, Revision: 0, Data: kbdocHandoffOnlyMeetingJSON("commit-book-handoff"),
		}},
	})
	if err != nil {
		t.Fatalf("BookMeeting handoff commit: %v", err)
	}
	got := storedMeetingConv(t, e, recID)
	if ids := storedHandoffIDs(got); len(ids) != 1 || ids[0] != "commit-book-handoff" {
		t.Fatalf("CommitDomain BookMeeting handoff not persisted: %+v", got.Handoffs)
	}
	if meetingBookRevision(got) != 1 {
		t.Fatalf("want meeting revision 1, got %d revs=%v", meetingBookRevision(got), got.Revs)
	}
}

// TestKBDocReadSnapshotMeetingRevision closes P2-2: after a pure meeting write
// diverges from the core record revision, ReadSnapshot's DocMeeting part must
// carry meetingBookRevision (the same token readBooks exposes), and that token
// must drive a successful next CommitDomain(DocMeeting).
func TestKBDocReadSnapshotMeetingRevision(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	id := kbdoc.DomainID(recID)
	kbdocSeed(t, e, recID, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), "snapshot revision meeting")

	// Two pure meeting updates move the scalar token 0 -> 1 -> 2 while the
	// core record revision stays at the seed value 1.
	first := []byte(`{"room":{"state":"started","session_id":"snap-1"}}`)
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID: id, BaseRevision: 1,
		Docs: []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: 0, Content: first}},
	}); err != nil {
		t.Fatalf("meeting update 1: %v", err)
	}
	rev1 := meetingBookRevision(storedMeetingConv(t, e, recID))
	second := []byte(`{"room":{"state":"started","session_id":"snap-2"}}`)
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID: id, BaseRevision: 1,
		Docs: []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: rev1, Content: second}},
	}); err != nil {
		t.Fatalf("meeting update 2: %v", err)
	}
	meetingRev := meetingBookRevision(storedMeetingConv(t, e, recID))
	coreRev := coreRevisionOf(e.Store, recID)
	if meetingRev == coreRev {
		t.Fatalf("test setup must diverge meeting rev (%d) from core rev (%d)", meetingRev, coreRev)
	}

	snap, err := k.ReadSnapshot(ctx, id, kbdoc.DocMeta, kbdoc.DocMeeting)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var meetingPart *kbdoc.DocPart
	for i := range snap.Parts {
		if snap.Parts[i].Kind == kbdoc.DocMeeting {
			meetingPart = &snap.Parts[i]
		}
	}
	if meetingPart == nil {
		t.Fatal("snapshot missing DocMeeting part")
	}
	if meetingPart.Revision != meetingRev {
		t.Fatalf("DocMeeting revision = %d, want meetingBookRevision %d", meetingPart.Revision, meetingRev)
	}
	if meetingPart.Revision != meetingCASRevision(t, snap) {
		t.Fatalf("DocMeeting revision %d disagrees with BookMeeting revision %d",
			meetingPart.Revision, meetingCASRevision(t, snap))
	}
	if meetingPart.Revision == snap.Revision {
		t.Fatalf("DocMeeting revision must not equal the core revision %d after a meeting-only write", snap.Revision)
	}

	// The snapshot token closes the read -> commit loop.
	third := []byte(`{"room":{"state":"started","session_id":"snap-3"}}`)
	if _, err := k.CommitDomain(ctx, kbdoc.Commit{
		DomainID: id, BaseRevision: snap.Revision,
		Docs: []kbdoc.DocPart{{Kind: kbdoc.DocMeeting, Revision: meetingPart.Revision, Content: third}},
	}); err != nil {
		t.Fatalf("commit using ReadSnapshot DocMeeting revision: %v", err)
	}
	if got := storedMeetingSession(t, e, recID); got != "snap-3" {
		t.Fatalf("RMW commit did not persist snap-3, got %q", got)
	}
}

// TestKBDocMixedMeetingCommitHoldsMeetMuAcrossCoreWrite deterministically closes
// P2-3's window: the store's recordingWrite seam runs inside commitRecording
// while CommitDomain must still hold meetMu. A non-reentrant TryLock must fail
// on this goroutine; if the lock had been released before the core write (the
// old preflight/apply gap), TryLock would succeed.
func TestKBDocMixedMeetingCommitHoldsMeetMuAcrossCoreWrite(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	st := e.Store
	id := recID
	kbdocSeed(t, e, id, time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC), "lock hold meeting")

	baseCoreRev := coreRevisionOf(st, id)
	metaRaw, err := st.recordingRead(id, "meta.json")
	if err != nil || len(metaRaw) == 0 {
		t.Fatalf("read seed meta: %v", err)
	}

	var meetFreeDuringCoreWrite atomic.Bool
	st.recordingWrite = func(path string, data []byte) error {
		if st.meetMu.TryLock() {
			// The core write ran without CommitDomain holding meetMu.
			st.meetMu.Unlock()
			meetFreeDuringCoreWrite.Store(true)
		}
		return writeRecordingFile(path, data)
	}
	defer func() { st.recordingWrite = nil }()

	meeting := []byte(`{"room":{"state":"started","session_id":"lock-hold"},"private":true}`)
	_, err = k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(id),
		BaseRevision: baseCoreRev,
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocMeta, Content: metaRaw},
			{Kind: kbdoc.DocMeeting, Revision: 0, Content: meeting},
		},
	})
	if err != nil {
		t.Fatalf("mixed meta+meeting commit: %v", err)
	}
	if meetFreeDuringCoreWrite.Load() {
		t.Fatal("meetMu was not held across commitRecording; the P2-3 preflight/apply window is open")
	}
	if got := coreRevisionOf(st, id); got != baseCoreRev+1 {
		t.Fatalf("core revision want %d, got %d", baseCoreRev+1, got)
	}
}

// TestKBDocMixedMeetingCommitRace closes P2-3 under -race: mixed
// DocMeta+DocMeeting commits race a plain meetMu-only meetingUpdateLocked
// writer on fresh domains. The invariant is the serial lock-order outcome:
// either the mixed commit conflicts in preflight and the core revision never
// advanced (no half commit), or it wins and both the core and its meeting
// field are durable while the later meeting writer applies on top. There must
// be no data race and no deadlock.
func TestKBDocMixedMeetingCommitRace(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	st := e.Store

	const rounds = 48
	var (
		countMu       sync.Mutex
		mixedOK       int
		mixedConflict int
		halfCommits   int
		unexpected    int
	)

	for i := 0; i < rounds; i++ {
		rid := fmt.Sprintf("%08x-0000-4000-8000-%012x", i+1, 0x2000+i)
		kbdocSeed(t, e, rid, time.Date(2026, 12, 18, 14, 0, 0, i%60, time.UTC), fmt.Sprintf("race %d", i))
		baseCoreRev := coreRevisionOf(st, rid)
		baseMeetingRev := meetingBookRevision(storedMeetingConv(t, e, rid))
		metaRaw, err := st.recordingRead(rid, "meta.json")
		if err != nil {
			t.Fatalf("round %d read meta: %v", i, err)
		}

		start := make(chan struct{})
		var roundWG sync.WaitGroup
		roundWG.Add(2)

		var mixedErr error
		go func() {
			defer roundWG.Done()
			<-start
			meeting := []byte(fmt.Sprintf(
				`{"room":{"state":"started","session_id":"mixed-%d"},"private":true}`, i))
			_, mixedErr = k.CommitDomain(ctx, kbdoc.Commit{
				DomainID:     kbdoc.DomainID(rid),
				BaseRevision: baseCoreRev,
				Docs: []kbdoc.DocPart{
					{Kind: kbdoc.DocMeta, Content: metaRaw},
					{Kind: kbdoc.DocMeeting, Revision: baseMeetingRev, Content: meeting},
				},
			})
		}()

		var compErr error
		go func() {
			defer roundWG.Done()
			<-start
			st.meetMu.Lock()
			defer st.meetMu.Unlock()
			_, _, compErr = e.meetingUpdateLocked(rid, func(m *Meeting, _ Recording) error {
				if m.Room == nil {
					m.Room = &MeetingRoom{}
				}
				m.Room.State = "started"
				m.Room.SessionID = fmt.Sprintf("comp-%d", i)
				return nil
			})
		}()

		close(start)
		roundWG.Wait()

		if compErr != nil {
			t.Fatalf("round %d competitor meeting update: %v", i, compErr)
		}
		coreRev := coreRevisionOf(st, rid)
		meeting := storedMeetingConv(t, e, rid)

		countMu.Lock()
		switch {
		case mixedErr == nil:
			mixedOK++
			if coreRev != baseCoreRev+1 {
				halfCommits++
				t.Errorf("round %d: mixed commit succeeded but core rev %d != %d", i, coreRev, baseCoreRev+1)
			}
			// The competitor serializes after the winning mixed commit and only
			// touches Room, so the mixed private mark must survive.
			if meeting.Private == nil || !*meeting.Private {
				t.Errorf("round %d: successful mixed meeting did not persist private mark: %+v", i, meeting.Private)
			}
			if meeting.Room == nil || meeting.Room.SessionID != fmt.Sprintf("comp-%d", i) {
				t.Errorf("round %d: competitor write not applied on top: %+v", i, meeting.Room)
			}
		case kbdoc.ErrorCodeOf(mixedErr) == kbdoc.CodeConflict:
			mixedConflict++
			// The meeting CAS conflict must be raised in preflight before the
			// core record is written: the core revision must be unchanged.
			if coreRev != baseCoreRev {
				halfCommits++
				t.Errorf("round %d: HALF COMMIT: mixed conflict %v but core rev advanced %d -> %d",
					i, mixedErr, baseCoreRev, coreRev)
			}
			if meeting.Private != nil {
				t.Errorf("round %d: conflicted mixed commit leaked its meeting field", i)
			}
			if meeting.Room == nil || meeting.Room.SessionID != fmt.Sprintf("comp-%d", i) {
				t.Errorf("round %d: competitor write missing after conflict: %+v", i, meeting.Room)
			}
		default:
			unexpected++
			t.Errorf("round %d: unexpected mixed commit error: %v", i, mixedErr)
		}
		countMu.Unlock()
	}

	t.Logf("mixed/competitor race rounds: ok=%d conflict=%d halfCommits=%d unexpected=%d",
		mixedOK, mixedConflict, halfCommits, unexpected)
	if halfCommits != 0 || unexpected != 0 {
		t.Fatalf("P2-3 invariant violated: halfCommits=%d unexpected=%d", halfCommits, unexpected)
	}
}

// TestKBDocMixedMeetingCommitSerialOrders deterministically covers both serial
// outcomes of the P2-3 lock ordering: a meeting writer that lands first makes
// the mixed commit conflict in preflight with the core untouched; a mixed commit
// that lands first is fully durable and a later meeting writer applies on top.
func TestKBDocMixedMeetingCommitSerialOrders(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	st := e.Store

	// Order A: the meetMu-only writer goes first and advances the meeting token.
	first := recID
	kbdocSeed(t, e, first, time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), "order a")
	baseCore := coreRevisionOf(st, first)
	metaA, err := st.recordingRead(first, "meta.json")
	if err != nil {
		t.Fatal(err)
	}
	st.meetMu.Lock()
	_, _, err = e.meetingUpdateLocked(first, func(m *Meeting, _ Recording) error {
		m.Room = &MeetingRoom{State: "started", SessionID: "comp-first"}
		return nil
	})
	st.meetMu.Unlock()
	if err != nil {
		t.Fatalf("competitor update: %v", err)
	}
	meetingRevAfterComp := meetingBookRevision(storedMeetingConv(t, e, first))
	if meetingRevAfterComp == 0 {
		t.Fatal("tracked room change must advance the meeting revision")
	}

	_, err = k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(first),
		BaseRevision: baseCore,
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocMeta, Content: metaA},
			{Kind: kbdoc.DocMeeting, Revision: 0, Content: []byte(`{"room":{"state":"started","session_id":"mixed-a"},"private":true}`)},
		},
	})
	if kbdoc.ErrorCodeOf(err) != kbdoc.CodeConflict {
		t.Fatalf("want preflight meeting conflict, got %v", err)
	}
	if got := coreRevisionOf(st, first); got != baseCore {
		t.Fatalf("conflicted mixed commit advanced core %d -> %d (half commit)", baseCore, got)
	}
	m := storedMeetingConv(t, e, first)
	if m.Private != nil {
		t.Fatal("conflicted mixed commit must not persist its meeting field")
	}
	if m.Room == nil || m.Room.SessionID != "comp-first" {
		t.Fatalf("first writer's meeting change lost: %+v", m.Room)
	}

	// Order B: the mixed commit goes first; the meeting writer then applies on
	// top and preserves the mixed private mark.
	second := recID2
	kbdocSeed(t, e, second, time.Date(2026, 12, 18, 15, 1, 0, 0, time.UTC), "order b")
	baseCoreB := coreRevisionOf(st, second)
	metaB, err := st.recordingRead(second, "meta.json")
	if err != nil {
		t.Fatal(err)
	}
	_, err = k.CommitDomain(ctx, kbdoc.Commit{
		DomainID:     kbdoc.DomainID(second),
		BaseRevision: baseCoreB,
		Docs: []kbdoc.DocPart{
			{Kind: kbdoc.DocMeta, Content: metaB},
			{Kind: kbdoc.DocMeeting, Revision: 0, Content: []byte(`{"room":{"state":"started","session_id":"mixed-b"},"private":true}`)},
		},
	})
	if err != nil {
		t.Fatalf("mixed commit first: %v", err)
	}
	if got := coreRevisionOf(st, second); got != baseCoreB+1 {
		t.Fatalf("mixed commit did not advance core: %d -> %d", baseCoreB, got)
	}
	st.meetMu.Lock()
	_, _, err = e.meetingUpdateLocked(second, func(m *Meeting, _ Recording) error {
		m.Room.SessionID = "comp-second"
		return nil
	})
	st.meetMu.Unlock()
	if err != nil {
		t.Fatalf("post-mixed competitor update: %v", err)
	}
	m = storedMeetingConv(t, e, second)
	if m.Private == nil || !*m.Private {
		t.Fatalf("mixed private mark lost under later RMW: %+v", m.Private)
	}
	if m.Room == nil || m.Room.SessionID != "comp-second" {
		t.Fatalf("later competitor room change missing: %+v", m.Room)
	}
}
