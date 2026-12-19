package materialalgo

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// RefIndex is the position of photo n in refs, -1 when it is not there.
// Ported verbatim from writers.refIndex.
func RefIndex(refs []PhotoRef, n int) int {
	return slices.IndexFunc(refs, func(r PhotoRef) bool { return r.N == n })
}

// PhotoAt clamps at into recording r: from its start to its ended_at, or to
// now while it records. endedAt is nil while the recording is open. Ported
// verbatim from writers.photoAt.
func PhotoAt(startedAt time.Time, endedAt *time.Time, at float64, now time.Time) float64 {
	end := now
	if endedAt != nil {
		end = *endedAt
	}
	span := max(end.Sub(startedAt).Seconds(), 0)
	if math.IsNaN(at) || at < 0 {
		return 0
	}
	return min(at, span)
}

// validPhotoID reports whether s is exactly the lowercase UUID the writers'
// uuidRe accepted: recordingwire.RecordingID normalizes (lowercase/trim) and
// the matcher required the normalized form to equal the original, so uppercase
// letters and surrounding whitespace are refused.
func validPhotoID(s string) bool {
	id := strings.ToLower(strings.TrimSpace(s))
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return id == s
}

// CheckPhoto refuses what the HTTP layer should have: a photo PhotoAdd cannot
// store as it is. The error reasons and sentinel wrapping are byte-identical to
// writers.checkPhoto.
func CheckPhoto(u PhotoUpload) error {
	bad := func(f string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrBadPhoto, fmt.Sprintf(f, a...))
	}
	switch {
	case !validPhotoID(string(u.ID)):
		return bad("id must be a lowercase UUID")
	case u.Mime != MIMEJPEG && u.Mime != MIMEPNG:
		return bad("mime must be %s or %s", MIMEJPEG, MIMEPNG)
	case len(u.Data) == 0 || u.Width <= 0 || u.Height <= 0:
		return bad("no image")
	case utf8.RuneCountInString(u.Text) > MaxPhotoText || utf8.RuneCountInString(u.Caption) > MaxPhotoCaption:
		return bad("text is at most %d characters, caption at most %d", MaxPhotoText, MaxPhotoCaption)
	case u.Digest == "":
		return bad("no digest")
	}
	return nil
}

// CleanNote trims a room note and checks it is 1 to MaxPhotoNote characters.
// The message is byte-identical to writers.PhotoNote's validation.
func CleanNote(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxPhotoNote {
		return text, fmt.Errorf("%w: a note is 1 to %d characters", ErrBadPhoto, MaxPhotoNote)
	}
	return text, nil
}

// indexPhoto is the position of the listed photo n, -1 when none is.
func indexPhoto(b *PhotoBook, n int) int {
	return slices.IndexFunc(b.Photos, func(p StoredPhoto) bool { return p.N == n })
}

// PhotoOf is p as the apps read it, cited as the minutes say (nil map gives
// Cited false).
func PhotoOf(p StoredPhoto, cited map[int]bool) Photo {
	return Photo{N: p.N, ID: p.ID, At: p.At, Mime: p.Mime, Width: p.Width, Height: p.Height, Text: p.Text, Caption: p.Caption,
		Note: p.Note, Cited: cited[p.N], Forwarded: p.Forwarded, AddedAt: p.AddedAt}
}

// CitedChanged reports whether a listed photo of b is cited by one of before
// and after and not the other, or a photo the owner deleted is cited by before
// and not after (also the only photo the minutes cited). Ported verbatim from
// writers.citedChanged.
func CitedChanged(b PhotoBook, before, after map[int]bool) bool {
	for _, p := range b.Photos {
		if before[p.N] != after[p.N] {
			return true
		}
	}
	for _, d := range b.Deleted {
		if before[d.N] && !after[d.N] {
			return true
		}
	}
	return false
}

// RoomPhotos is the pure filter behind PhotosForRoom: the photos queued for the
// room, oldest first (Cited not set), and a clone of the photos deleted after
// they went into it, which the room is to be told of.
func RoomPhotos(b PhotoBook) (queued []Photo, withdraw []PhotoRef) {
	for _, p := range b.Photos {
		if p.Queued {
			queued = append(queued, PhotoOf(p, nil))
		}
	}
	return queued, slices.Clone(b.Withdraw)
}

// ApplySending records that photo n is going into the room: forwarded from
// then on (the revision moves), still queued until ApplyForwarded. It returns
// whether the book must be written and its revision moved. ErrPhotoNotFound
// when n is not listed.
func ApplySending(b *PhotoBook, n int) (write, rev bool, err error) {
	i := indexPhoto(b, n)
	if i < 0 {
		return false, false, ErrPhotoNotFound
	}
	if b.Photos[i].Forwarded {
		return false, false, nil
	}
	b.Photos[i].Forwarded = true
	return true, true, nil
}

// ApplyForwarded records that photo n went into the room: no longer queued; its
// revision stays. Nothing for one the owner deleted meanwhile; ErrPhotoNotFound
// for any other missing number.
func ApplyForwarded(b *PhotoBook, n int) (write, rev bool, err error) {
	if i := indexPhoto(b, n); i >= 0 {
		if !b.Photos[i].Queued {
			return false, false, nil
		}
		b.Photos[i].Queued = false
		return true, false, nil
	}
	if RefIndex(b.Deleted, n) < 0 {
		return false, false, ErrPhotoNotFound
	}
	return false, false, nil
}

// ApplyWithdrawn records that the room was told photo n was withdrawn; its
// revision stays. A missing withdrawal is a no-op.
func ApplyWithdrawn(b *PhotoBook, n int) (write, rev bool, err error) {
	i := RefIndex(b.Withdraw, n)
	if i < 0 {
		return false, false, nil
	}
	b.Withdraw = slices.Delete(b.Withdraw, i, i+1)
	return true, false, nil
}

// ApplyNote sets the room's note on listed photo n that went into the room;
// ErrPhotoNotFound otherwise. The revision moves only when the note changed.
// text must already be trimmed and validated by CleanNote.
func ApplyNote(b *PhotoBook, n int, text string) (write, rev bool, err error) {
	i := indexPhoto(b, n)
	if i < 0 || !b.Photos[i].Forwarded {
		return false, false, ErrPhotoNotFound
	}
	if b.Photos[i].Note == text {
		return false, false, nil
	}
	b.Photos[i].Note = text
	return true, true, nil
}
