// Package materialalgo is the pure, IO-free photo and shared-meeting-material
// algorithm extracted from the recording module's writers for Wave B2-4a
// (Tracking #34719): photo id/time/validation, citation removal and revision
// change detection, room queue filtering and book state transitions, plus
// artifact validation and normalization, canonical URL comparison,
// deduplication matching, citation change detection and the room delivery
// mapping with version/coalesce rules.
//
// The strong value shapes live in the pure wire contract subpackage and are
// aliased here under their short names, so the algorithms read and return
// materialalgo.Photo / Artifact / PhotoBook while the host maps its JSON
// decoding models and recordingwire types to and from the same contract. There
// is no server/internal import, no IO and no clock; the caller supplies times
// and the mutable coalesce window.
//
// The minutes citation drop reuses the sibling minutesalgo contract for the
// summary card and debate remapping, so the rules keep one home.
//
//persona:layer library
package materialalgo

import (
	"errors"
	"time"

	matwire "github.com/nwverse/persona/server/extensions/recording/materialalgo/wire"
)

// Algorithm limits, copied verbatim from the writers' recording_photos.go and
// recording_artifacts.go (and the recordingwire constants they alias) so each
// rule has one home in the extension.
const (
	// MaxPhotos is the most photos one recording keeps.
	MaxPhotos = 50
	// MaxPhotoText is the rune limit of a photo's recognized text.
	MaxPhotoText = 8000
	// MaxPhotoCaption is the rune limit of its caption.
	MaxPhotoCaption = 200
	// MaxPhotoNote is the rune limit of the room's note.
	MaxPhotoNote = 1000

	// MaxArtifacts is the most shared artifacts one recording keeps.
	MaxArtifacts = 100
	// MaxArtifactTitle bounds a normalized artifact title.
	MaxArtifactTitle = 300
	// MaxArtifactSharer bounds a normalized sharer name.
	MaxArtifactSharer = 120
	// MaxArtifactURL bounds a cleaned artifact URL.
	MaxArtifactURL = 2048
	// MaxArtifactContent bounds kept document text.
	MaxArtifactContent = 16000
	// MaxArtifactCaption bounds an artifact caption.
	MaxArtifactCaption = 1000
	// MaxArtifactNote bounds an artifact note.
	MaxArtifactNote = 1000
	// MaxArtifactReason bounds an unreadable reason.
	MaxArtifactReason = 300
	// MaxArtifactImageBytes is the decoded-image byte cap (1 MiB).
	MaxArtifactImageBytes = 1 << 20
	// MaxArtifactImageSide is the long-side pixel cap.
	MaxArtifactImageSide = 4096

	// MinutesLineRunes is the rune cap of one transcript line's recognized text
	// as the minutes input reads it (recordingwire.MinutesLineRunes).
	MinutesLineRunes = 4000
	// MinutesArtifactRunes is the rune cap of extracted document text passed to
	// the minutes model per artifact (recordingwire.MinutesArtifactRunes).
	MinutesArtifactRunes = 3000

	// RoomCoalesceWindow bounds how frequently repeated content updates to an
	// already-delivered artifact start a new live room turn. The host keeps the
	// mutable variable its tests override and passes the current value in.
	RoomCoalesceWindow = 2 * time.Minute
)

// Validation and not-found sentinels. Their messages are byte-identical to the
// writers' recordingwire.ErrBadPhoto / ErrBadArtifact / ErrPhotoNotFound so the
// host can bridge the errors back with the same text and errors.Is target.
var (
	// ErrBadPhoto wraps what is wrong with a photo to add or note.
	ErrBadPhoto = errors.New("invalid photo")
	// ErrPhotoNotFound reports no listed photo of the number.
	ErrPhotoNotFound = errors.New("no such photo")
	// ErrBadArtifact wraps what is wrong with an artifact to store.
	ErrBadArtifact = errors.New("invalid artifact")
)

// The algorithm's value shapes are the wire contract types, aliased so callers
// name them as materialalgo.Photo and friends.
type (
	MIME                = matwire.MIME
	PhotoID             = matwire.PhotoID
	PhotoRef            = matwire.PhotoRef
	Photo               = matwire.Photo
	PhotoUpload         = matwire.PhotoUpload
	StoredPhoto         = matwire.StoredPhoto
	PhotoBook           = matwire.PhotoBook
	PhotoText           = matwire.PhotoText
	ArtifactKind        = matwire.ArtifactKind
	ArtifactSource      = matwire.ArtifactSource
	ArtifactID          = matwire.ArtifactID
	ArtifactShareID     = matwire.ArtifactShareID
	ArtifactMessageID   = matwire.ArtifactMessageID
	ArtifactResourceKey = matwire.ArtifactResourceKey
	Artifact            = matwire.Artifact
	ArtifactUpsert      = matwire.ArtifactUpsert
	StoredArtifact      = matwire.StoredArtifact
	ArtifactBook        = matwire.ArtifactBook
	ArtifactText        = matwire.ArtifactText
	RoomArtifact        = matwire.RoomArtifact
	ActionID            = matwire.ActionID
	TodoID              = matwire.TodoID
	Point               = matwire.Point
	Item                = matwire.Item
	Action              = matwire.Action
	Minutes             = matwire.Minutes
)

// Closed vocabularies re-export the wire constants under the package's names.
const (
	MIMEJPEG = matwire.MIMEJPEG
	MIMEPNG  = matwire.MIMEPNG

	ArtifactDoc   = matwire.ArtifactDoc
	ArtifactImage = matwire.ArtifactImage
	ArtifactFile  = matwire.ArtifactFile
	ArtifactLink  = matwire.ArtifactLink

	ArtifactSourceMagicShare = matwire.ArtifactSourceMagicShare
	ArtifactSourceChat       = matwire.ArtifactSourceChat
)
