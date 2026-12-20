package materialalgo

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"
	"time"

	sdktextfmt "github.com/nwverse/persona/sdk/go/textfmt"
)

// CheckArtifact validates and normalizes one shared artifact upsert: ids and
// closed vocabularies, clipped text fields, the canonical cleaned URL and the
// decoded image dimensions/MIME. It returns the normalized value and an
// ErrBadArtifact-wrapped error with the identical reasons the writers emitted.
// Ported verbatim from writers.checkArtifact.
func CheckArtifact(in ArtifactUpsert) (ArtifactUpsert, error) {
	bad := func(f string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrBadArtifact, fmt.Sprintf(f, a...))
	}
	in.ID = ArtifactID(strings.TrimSpace(string(in.ID)))
	if in.ID == "" {
		return in, bad("id is required")
	}
	if !in.Kind.Valid() {
		return in, bad("unknown kind %q", in.Kind)
	}
	if !in.Source.Valid() {
		return in, bad("unknown source %q", in.Source)
	}
	in.Sharer = clipOneLine(strings.Join(strings.Fields(in.Sharer), " "), MaxArtifactSharer)
	in.Title = clipOneLine(strings.Join(strings.Fields(in.Title), " "), MaxArtifactTitle)
	in.URL = CleanArtifactURL(in.URL)
	in.Caption = clipOneLine(strings.TrimSpace(in.Caption), MaxArtifactCaption)
	in.Note = clipOneLine(strings.TrimSpace(in.Note), MaxArtifactNote)
	in.Content = clipOneLine(strings.TrimSpace(in.Content), MaxArtifactContent)
	in.UnreadableReason = clipOneLine(strings.Join(strings.Fields(in.UnreadableReason), " "), MaxArtifactReason)
	in.ShareID = ArtifactShareID(strings.TrimSpace(string(in.ShareID)))
	in.MessageID = ArtifactMessageID(strings.TrimSpace(string(in.MessageID)))
	in.ResourceKey = ArtifactResourceKey(strings.TrimSpace(string(in.ResourceKey)))
	if len(in.ImageData) > 0 {
		if len(in.ImageData) > MaxArtifactImageBytes {
			return in, bad("image exceeds %d bytes", MaxArtifactImageBytes)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(in.ImageData))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return in, bad("invalid image data")
		}
		mime := MIME("image/" + format)
		if mime != MIMEJPEG && mime != MIMEPNG {
			return in, bad("image mime must be %s or %s", MIMEJPEG, MIMEPNG)
		}
		if max(cfg.Width, cfg.Height) > MaxArtifactImageSide {
			return in, bad("image side exceeds %d pixels", MaxArtifactImageSide)
		}
		if _, _, err := image.Decode(bytes.NewReader(in.ImageData)); err != nil {
			return in, bad("truncated or corrupt image data")
		}
		in.Mime = mime
		in.Width = cfg.Width
		in.Height = cfg.Height
	} else {
		in.Mime, in.Width, in.Height = "", 0, 0
	}
	return in, nil
}

// clipOneLine is the writers' clip on the already-field-collapsed text: the SDK
// rune clip with an ellipsis, identical to textfmt.Clip.
func clipOneLine(s string, n int) string { return sdktextfmt.Clip(s, n) }

// CleanArtifactURL trims and validates a URL, keeping only http/https with a
// host, clipped to MaxArtifactURL. Ported verbatim from
// writers.cleanArtifactURL.
func CleanArtifactURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return sdktextfmt.Clip(u.String(), MaxArtifactURL)
}

// CanonicalArtifactURL normalizes scheme, host, fragment and trailing slash for
// matching captured artifact URLs. Ported verbatim from
// recordingwire.CanonicalArtifactURL.
func CanonicalArtifactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

// SameArtifactURL reports whether two non-empty artifact URLs normalize to the
// same canonical URL.
func SameArtifactURL(a, b string) bool {
	ca, cb := CanonicalArtifactURL(a), CanonicalArtifactURL(b)
	return ca != "" && ca == cb
}

// FindExistingArtifact returns the index of the artifact matching in by ID,
// then ShareID, then canonical URL, or -1 when none matches. Ported verbatim
// from writers.findExistingArtifact.
func FindExistingArtifact(list []StoredArtifact, in ArtifactUpsert) int {
	for i, a := range list {
		if a.ID == in.ID {
			return i
		}
	}
	if in.ShareID != "" {
		for i, a := range list {
			if a.ShareID == in.ShareID {
				return i
			}
		}
	}
	if in.URL != "" {
		for i, a := range list {
			if a.URL != "" && SameArtifactURL(a.URL, in.URL) {
				return i
			}
		}
	}
	return -1
}

// ArtifactCitedChanged reports whether a listed artifact of b is cited by one
// of before and after and not the other. Ported verbatim from
// writers.artifactCitedChanged.
func ArtifactCitedChanged(b ArtifactBook, before, after map[int]bool) bool {
	for _, a := range b.Artifacts {
		if before[a.N] != after[a.N] {
			return true
		}
	}
	return false
}

// ArtifactOf is a as the apps read it, with Cited reflecting the current
// minutes.
func ArtifactOf(a StoredArtifact, cited map[int]bool) Artifact {
	return Artifact{
		N:                a.N,
		ID:               a.ID,
		Kind:             a.Kind,
		Source:           a.Source,
		At:               a.At,
		SharedAt:         a.SharedAt,
		EndedAt:          a.EndedAt,
		Sharer:           a.Sharer,
		ShareID:          a.ShareID,
		Title:            a.Title,
		URL:              a.URL,
		Content:          a.Content,
		Caption:          a.Caption,
		Note:             a.Note,
		UnreadableReason: a.UnreadableReason,
		HasImage:         a.HasImage,
		Mime:             a.Mime,
		Width:            a.Width,
		Height:           a.Height,
		Cited:            cited[a.N],
		AddedAt:          a.AddedAt,
		OwnerShared:      a.OwnerShared,
	}
}

// RoomArtifacts is the pure mapping behind ArtifactsForRoom: the artifacts
// queued for delivery whose latest Version has not yet been delivered, oldest
// first, with the coalesce not-before cap. window is the host's current
// ArtifactRoomCoalesceWindow (zero disables coalescing). Ported verbatim from
// writers.ArtifactsForRoom.
func RoomArtifacts(b ArtifactBook, cited map[int]bool, window time.Duration) []RoomArtifact {
	var out []RoomArtifact
	for _, a := range b.Artifacts {
		ver := max(a.Version, 1)
		if !a.RoomQueued || a.RoomSentVersion >= ver {
			continue
		}
		var notBefore time.Time
		if window > 0 && !a.RoomNotBefore.IsZero() {
			notBefore = a.RoomNotBefore
			if !a.LastRoomQueuedAt.IsZero() {
				if capAt := a.LastRoomQueuedAt.Add(window).UTC(); capAt.Before(notBefore) {
					notBefore = capAt
				}
			}
		}
		out = append(out, RoomArtifact{
			Artifact:  ArtifactOf(a, cited),
			Version:   ver,
			Updated:   a.RoomSentVersion > 0,
			NotBefore: notBefore,
		})
	}
	return out
}
