package kb

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestKBDocLegacyMediaBridge covers the PR-B2-2 first safe convergence: the
// coarse GetAsset entry reads the pre-existing photos.json/artifacts.json
// attachments through reserved ids, with chunking and the exact historical
// sentinel classification the HTTP routes and room feed rely on.
func TestKBDocLegacyMediaBridge(t *testing.T) {
	e := kbdocTestEngine(t)
	k := e.KBDoc()
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	kbdocSeed(t, e, recID, at, "meeting legacy bridge")
	st := e.Store

	photoBytes := bytes.Repeat([]byte("P"), 10)
	artifactBytes := []byte("\x89PNG\r\n\x1a\nlegacy-artifact")

	photo := storedPhoto{
		N: 1, ID: "11111111-1111-4111-8111-111111111111", Mime: PhotoJPEG,
		Width: 2, Height: 2, AddedAt: at,
	}
	artifactImg := storedArtifact{
		N: 1, ID: "chat_img:om1:img1", Kind: recordingwire.ArtifactImage, Source: recordingwire.ArtifactSourceChat,
		HasImage: true, Mime: PhotoPNG, Width: 3, Height: 3, AddedAt: at,
	}
	artifactDoc := storedArtifact{
		N: 2, ID: "share:sh_doc", Kind: recordingwire.ArtifactDoc, Source: recordingwire.ArtifactSourceMagicShare,
		Title: "A document without an image", AddedAt: at,
	}

	st.recFilesMu.Lock()
	if err := st.putPhotosLocked(recID, &photoBook{Next: 2, Rev: 1, Photos: []storedPhoto{photo}}, at, st.Zone()); err != nil {
		st.recFilesMu.Unlock()
		t.Fatalf("put photo book: %v", err)
	}
	if err := st.putArtifactsLocked(recID, &artifactBook{Next: 3, Rev: 1, Artifacts: []storedArtifact{artifactImg, artifactDoc}}, at, st.Zone()); err != nil {
		st.recFilesMu.Unlock()
		t.Fatalf("put artifact book: %v", err)
	}
	photoPath := st.path(KindRecording, recID, photosDir, photo.FileName())
	artifactPath := st.path(KindRecording, recID, photosDir, artifactImg.FileName())
	for _, p := range []string{photoPath, artifactPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			st.recFilesMu.Unlock()
			t.Fatal(err)
		}
	}
	if err := writeRecordingFile(photoPath, photoBytes); err != nil {
		st.recFilesMu.Unlock()
		t.Fatal(err)
	}
	if err := writeRecordingFile(artifactPath, artifactBytes); err != nil {
		st.recFilesMu.Unlock()
		t.Fatal(err)
	}
	st.recFilesMu.Unlock()

	// The legacy MeetingStore methods and the coarse entry return identical bytes.
	mime, data, err := e.PhotoImage(recID, 1)
	if err != nil || mime != PhotoJPEG || !bytes.Equal(data, photoBytes) {
		t.Fatalf("PhotoImage = %q %d bytes err=%v", mime, len(data), err)
	}
	chunk, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), 0, kbdocMaxChunkBytes)
	if err != nil {
		t.Fatalf("GetAsset photo: %v", err)
	}
	if chunk.Ref.MIME != PhotoJPEG || !bytes.Equal(chunk.Data, photoBytes) ||
		chunk.Ref.Bytes != int64(len(photoBytes)) || chunk.Ref.SHA256 == "" ||
		chunk.Ref.ID != LegacyPhotoAssetID(1) || chunk.HasMore {
		t.Fatalf("photo chunk mismatch: %+v data=%q", chunk.Ref, chunk.Data)
	}

	amime, adata, err := e.ArtifactImage(recID, 1)
	if err != nil || amime != PhotoPNG || !bytes.Equal(adata, artifactBytes) {
		t.Fatalf("ArtifactImage = %q %d bytes err=%v", amime, len(adata), err)
	}
	achunk, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyArtifactAssetID(1), 0, kbdocMaxChunkBytes)
	if err != nil || achunk.Ref.MIME != PhotoPNG || !bytes.Equal(achunk.Data, artifactBytes) {
		t.Fatalf("GetAsset artifact: chunk=%+v err=%v", achunk.Ref, err)
	}

	// Bounded paging reassembles the full bytes through the legacy id.
	var got []byte
	var offset int64
	for {
		page, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), offset, 4)
		if err != nil {
			t.Fatalf("paged GetAsset offset %d: %v", offset, err)
		}
		got = append(got, page.Data...)
		if !page.HasMore {
			break
		}
		if page.Next <= offset {
			t.Fatalf("cursor did not advance: offset=%d next=%d", offset, page.Next)
		}
		offset = page.Next
	}
	if !bytes.Equal(got, photoBytes) {
		t.Fatalf("paged reassembly = %q, want %q", got, photoBytes)
	}

	// Bounds rejection matches the generic contract. offset==size is a valid
	// empty final slice; anything beyond the end is invalid.
	endChunk, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), 10, 4)
	if err != nil || len(endChunk.Data) != 0 || endChunk.HasMore {
		t.Fatalf("offset==size should return an empty final chunk: %+v err=%v", endChunk, err)
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), 11, 4); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("offset beyond end: code=%v err=%v", kbdoc.ErrorCodeOf(err), err)
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), 0, 0); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("max 0: %v", err)
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(1), 0, kbdocMaxChunkBytes+1); kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("max over cap: %v", err)
	}

	// Missing numbers keep the historical sentinels while carrying kbdoc not_found.
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(9), 0, 16); !errors.Is(err, ErrPhotoNotFound) || kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing photo: err=%v", err)
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyArtifactAssetID(9), 0, 16); !errors.Is(err, ErrArtifactNotFound) || kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("missing artifact: err=%v", err)
	}
	// A document artifact with no image is not an image asset.
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyArtifactAssetID(2), 0, 16); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("non-image artifact: err=%v", err)
	}
	// n=0 (a malformed route value) is reported missing, matching Index(0).
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID), LegacyPhotoAssetID(0), 0, 16); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatalf("photo n=0: err=%v", err)
	}

	// Unknown domain: historical ErrNotFound plus kbdoc not_found.
	missing := "00000000-0000-4000-8000-000000000001"
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(missing), LegacyPhotoAssetID(1), 0, 16); !errors.Is(err, ErrNotFound) || kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("unknown domain: err=%v", err)
	}

	// A deleted domain is classified gone through the same sentinel as the HTTP 410.
	kbdocSeed(t, e, recID2, at, "to delete")
	if _, err := e.DeleteRecording(recID2, at); err != nil {
		t.Fatalf("delete seed: %v", err)
	}
	if _, err := k.GetAsset(ctx, kbdoc.DomainID(recID2), LegacyPhotoAssetID(1), 0, 16); !errors.Is(err, ErrRecordingDeleted) || kbdoc.ErrorCodeOf(err) != kbdoc.CodeNotFound {
		t.Fatalf("deleted domain: err=%v", err)
	}

	// Reserved legacy ids cannot be written as ordinary assets (no shadowing).
	_, err = k.PutAsset(ctx, kbdoc.DomainID(recID), kbdoc.AssetPut{
		ID: LegacyPhotoAssetID(7), Kind: kbdoc.AssetImage, MIME: PhotoJPEG, Data: []byte("x"),
	})
	if kbdoc.ErrorCodeOf(err) != kbdoc.CodeInvalidParams {
		t.Fatalf("reserved id PutAsset: code=%v err=%v", kbdoc.ErrorCodeOf(err), err)
	}
}

func TestKBDocParseLegacyAssetID(t *testing.T) {
	cases := []struct {
		id   kbdoc.AssetID
		kind string
		n    int
		ok   bool
	}{
		{LegacyPhotoAssetID(3), "photo", 3, true},
		{LegacyArtifactAssetID(12), "artifact", 12, true},
		{kbdoc.AssetID("photo-0"), "photo", 0, true},
		{kbdoc.AssetID("photo"), "", 0, false},
		{kbdoc.AssetID("photo-"), "", 0, false},
		{kbdoc.AssetID("photo-x"), "", 0, false},
		{kbdoc.AssetID("photo--1"), "", 0, false},
		{kbdoc.AssetID("img-1"), "", 0, false},
		{kbdoc.AssetID("artifact-"), "", 0, false},
	}
	for _, tc := range cases {
		kind, n, ok := parseLegacyAssetID(tc.id)
		if ok != tc.ok || kind != tc.kind || n != tc.n {
			t.Errorf("parseLegacyAssetID(%q) = (%q,%d,%v), want (%q,%d,%v)", tc.id, kind, n, ok, tc.kind, tc.n, tc.ok)
		}
	}
}
