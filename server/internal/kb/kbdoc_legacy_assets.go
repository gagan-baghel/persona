package kb

// Legacy meeting media bridge for the coarse kbdoc asset use case (PR-B2-2,
// the first safe convergence before the recording extension port in B2-3).
//
// Existing meeting photos and shared artifacts live as attachments/p<n>.jpg|png
// and a<n>.* files indexed by photos.json / artifacts.json. They predate the
// kbdoc manifest and keep their historical numbers, so the coarse GetAsset
// entry addresses them through reserved deterministic ids ("photo-<n>",
// "artifact-<n>"). Those ids are Core-reserved: PutAsset rejects them, so a
// manifest asset can never shadow the legacy file the HTTP routes and the room
// feed have always read.
//
// The bridge reuses the exact book index, file name and missing-file rules of
// Engine.PhotoImage / Engine.ArtifactImage, and the same recFilesMu read lock.
// It only adds bounded chunking and a stable kbdoc reference. Failures carry
// both the kbdoc semantic code and the historical sentinel (via multi-unwrap),
// so existing errors.Is classifications — 410 gone, 404 recording/photo — stay
// byte-for-byte the same.

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/nwverse/persona/sdk/go/kbdoc"
)

const (
	kbdocLegacyPhotoKind    = "photo"
	kbdocLegacyArtifactKind = "artifact"
)

// LegacyPhotoAssetID is the reserved kbdoc id for meeting photo number n.
func LegacyPhotoAssetID(n int) kbdoc.AssetID {
	return kbdoc.AssetID(kbdocLegacyPhotoKind + "-" + strconv.Itoa(n))
}

// LegacyArtifactAssetID is the reserved kbdoc id for shared artifact number n.
func LegacyArtifactAssetID(n int) kbdoc.AssetID {
	return kbdoc.AssetID(kbdocLegacyArtifactKind + "-" + strconv.Itoa(n))
}

// parseLegacyAssetID reports whether id is a reserved legacy media id and which
// kind and number it names. The number is non-negative so n=0 (a malformed route
// value) reaches the book index and is reported missing, exactly as before.
func parseLegacyAssetID(id kbdoc.AssetID) (kind string, n int, ok bool) {
	s := string(id)
	for _, prefix := range []string{kbdocLegacyPhotoKind + "-", kbdocLegacyArtifactKind + "-"} {
		if !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := s[len(prefix):]
		if rest == "" {
			return "", 0, false
		}
		v, err := strconv.Atoi(rest)
		if err != nil || v < 0 {
			return "", 0, false
		}
		return strings.TrimSuffix(prefix, "-"), v, true
	}
	return "", 0, false
}

// isReservedLegacyAssetID reports whether a caller-chosen id collides with the
// reserved legacy media namespace.
func isReservedLegacyAssetID(id kbdoc.AssetID) bool {
	_, _, ok := parseLegacyAssetID(id)
	return ok
}

// kbdocLegacyError pairs a kbdoc semantic failure with the historical sentinel
// the Core media routes classify on. Unwrap exposes both so errors.As finds the
// *kbdoc.Error (and kbdoc.ErrorCodeOf) while errors.Is reaches the sentinel.
type kbdocLegacyError struct {
	ke       *kbdoc.Error
	sentinel error
}

func (e *kbdocLegacyError) Error() string { return e.ke.Error() }

func (e *kbdocLegacyError) Unwrap() []error { return []error{e.ke, e.sentinel} }

func kbdocLegacyFailure(sentinel error) error {
	field := "id"
	msg := "asset not found"
	switch {
	case errors.Is(sentinel, ErrRecordingDeleted):
		field, msg = "domain_id", "domain was deleted"
	case errors.Is(sentinel, ErrNotFound):
		field, msg = "domain_id", "no such domain"
	case errors.Is(sentinel, ErrPhotoNotFound):
		msg = "photo not found"
	case errors.Is(sentinel, ErrArtifactNotFound):
		msg = "artifact not found"
	}
	ke := &kbdoc.Error{Code: kbdoc.CodeNotFound, Field: field, Message: msg}
	return &kbdocLegacyError{ke: ke, sentinel: sentinel}
}

// readLegacyMediaLocked resolves one legacy media number to its mime, full bytes
// and book revision. The caller holds st.recFilesMu for reading. It returns the
// bare historical sentinels; callers that speak the old MeetingStore contract
// can return them directly.
func readLegacyMediaLocked(st *Store, rid, kind string, n int) (mime string, data []byte, rev int64, err error) {
	switch kind {
	case kbdocLegacyPhotoKind:
		b, _, err := st.readPhotosLocked(rid)
		if err != nil {
			return "", nil, 0, err
		}
		i := b.Index(n)
		if i < 0 {
			return "", nil, 0, ErrPhotoNotFound
		}
		p := b.Photos[i]
		raw, err := os.ReadFile(st.path(KindRecording, rid, photosDir, p.FileName()))
		if os.IsNotExist(err) {
			return "", nil, 0, ErrPhotoNotFound
		}
		if err != nil {
			return "", nil, 0, err
		}
		return p.Mime, raw, b.Rev, nil
	case kbdocLegacyArtifactKind:
		b, _, err := st.readArtifactsLocked(rid)
		if err != nil {
			return "", nil, 0, err
		}
		i := b.Index(n)
		if i < 0 {
			return "", nil, 0, ErrArtifactNotFound
		}
		a := b.Artifacts[i]
		name := a.FileName()
		if name == "" {
			return "", nil, 0, ErrArtifactNotFound
		}
		raw, err := os.ReadFile(st.path(KindRecording, rid, photosDir, name))
		if os.IsNotExist(err) {
			return "", nil, 0, ErrArtifactNotFound
		}
		if err != nil {
			return "", nil, 0, err
		}
		return a.Mime, raw, b.Rev, nil
	default:
		return "", nil, 0, ErrNotFound
	}
}

// getLegacyMediaAsset serves a bounded chunk of one reserved legacy media id.
// Domain resolution goes through photosRecording exactly like the historical
// image methods so deleted/unknown domains keep their sentinel classification
// (including UUID normalization).
func (k *KBDoc) getLegacyMediaAsset(ctx context.Context, domain kbdoc.DomainID, kind string, n int, offset, max int64) (kbdoc.AssetChunk, error) {
	if err := ctx.Err(); err != nil {
		return kbdoc.AssetChunk{}, err
	}
	if offset < 0 {
		return kbdoc.AssetChunk{}, kbdocInvalid("offset", "must not be negative")
	}
	if max <= 0 {
		return kbdoc.AssetChunk{}, kbdocInvalid("max", "must be positive")
	}
	if max > kbdocMaxChunkBytes {
		return kbdoc.AssetChunk{}, kbdocInvalid("max", "exceeds the 4 MiB chunk limit")
	}

	st := k.e.Store
	r, err := st.photosRecording(string(domain))
	if err != nil {
		return kbdoc.AssetChunk{}, kbdocLegacyFailure(err)
	}
	rid := string(r.ID)

	st.recFilesMu.RLock()
	mime, data, rev, err := readLegacyMediaLocked(st, rid, kind, n)
	st.recFilesMu.RUnlock()
	if err != nil {
		if errors.Is(err, ErrPhotoNotFound) || errors.Is(err, ErrArtifactNotFound) {
			return kbdoc.AssetChunk{}, kbdocLegacyFailure(err)
		}
		// A malformed book or an IO failure is returned unchanged, as the old
		// image methods did; it maps to a 500 rather than a semantic 4xx.
		return kbdoc.AssetChunk{}, err
	}
	if offset > int64(len(data)) {
		return kbdoc.AssetChunk{}, kbdocInvalid("offset", "is beyond the end of the asset")
	}

	end := offset + max
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	digest, _ := kbdocDigest(data)
	ref := kbdoc.AssetRef{
		ID:       kbdoc.AssetID(legacyAssetID(kind, n)),
		Kind:     kbdoc.AssetImage,
		MIME:     mime,
		Bytes:    int64(len(data)),
		SHA256:   digest,
		Revision: rev,
	}
	out := kbdoc.AssetChunk{Ref: ref, Data: data[offset:end]}
	if end < int64(len(data)) {
		out.Next = end
		out.HasMore = true
	}
	return out, nil
}

func legacyAssetID(kind string, n int) kbdoc.AssetID {
	if kind == kbdocLegacyArtifactKind {
		return LegacyArtifactAssetID(n)
	}
	return LegacyPhotoAssetID(n)
}
