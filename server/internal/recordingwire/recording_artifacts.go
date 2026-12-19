package recordingwire

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ArtifactID is a stable deduplication key for a shared meeting artifact (for example a magic-share id,
// canonical URL hash, or chat message resource key).
type ArtifactID string

// ArtifactKind identifies what kind of material was shared in an online meeting.
type ArtifactKind string

const (
	ArtifactDoc   ArtifactKind = "doc"
	ArtifactImage ArtifactKind = "image"
	ArtifactFile  ArtifactKind = "file"
	ArtifactLink  ArtifactKind = "link"
)

// Valid reports whether k is one of the known artifact kinds.
func (k ArtifactKind) Valid() bool {
	switch k {
	case ArtifactDoc, ArtifactImage, ArtifactFile, ArtifactLink:
		return true
	}
	return false
}

// ArtifactSource identifies where in the meeting the material came from.
type ArtifactSource string

const (
	ArtifactSourceMagicShare ArtifactSource = "magic_share"
	ArtifactSourceChat       ArtifactSource = "chat"
)

// Valid reports whether s is one of the known artifact sources.
func (s ArtifactSource) Valid() bool {
	return s == ArtifactSourceMagicShare || s == ArtifactSourceChat
}

// Named identifiers kept on a stored artifact for deduplication and traceability.
type (
	ArtifactShareID     string
	ArtifactMessageID   string
	ArtifactResourceKey string
)

// Limits of shared meeting artifacts stored on disk and read by the minutes model.
const (
	MaxArtifacts          = 100
	MaxArtifactTitle      = 300
	MaxArtifactSharer     = 120
	MaxArtifactURL        = 2048
	MaxArtifactContent    = 16000 // runes kept on disk in artifacts.json
	MinutesArtifactRunes  = 3000  // runes of extracted document text passed to the minutes model per artifact
	RoomArtifactRunes     = 6000  // runes of extracted document text delivered inline to the live meeting room
	MaxArtifactCaption    = 1000
	MaxArtifactNote       = 1000
	MaxArtifactReason     = 300
	MaxArtifactImageBytes = 1 << 20 // 1 MiB, matching meeting photos
	MaxArtifactImageSide  = 4096    // pixels on the long side, matching meeting photos
)

var (
	// ErrArtifactNotFound: no artifact of that number is listed (or it has no stored image).
	ErrArtifactNotFound = errors.New("no such artifact")
	// ErrArtifactsFull: the recording already holds MaxArtifacts shared artifacts.
	ErrArtifactsFull = errors.New("this meeting has as many shared artifacts as it can keep")
	// ErrBadArtifact wraps what is wrong with an artifact to store.
	ErrBadArtifact = errors.New("invalid artifact")
)

// RoomWorkTool describes one extra non-meeting work tool permitted for a live meeting room.
type RoomWorkTool struct {
	Name   string
	Write  bool // state-changing tool dropped first when a node advertises fewer tool slots
	Legacy bool // kept on older nodes still capped at 8 tools
}

// Artifact is one shared meeting material as the apps read it (GET /api/v1/recordings/{id}/artifacts).
// Cited follows the current minutes; when HasImage is true, GET /api/v1/recordings/{id}/artifacts/{n}
// serves the stored image bytes.
type Artifact struct {
	N                int             `json:"n"`
	ID               ArtifactID      `json:"id"`
	Kind             ArtifactKind    `json:"kind"`
	Source           ArtifactSource  `json:"source"`
	At               float64         `json:"at"`
	SharedAt         time.Time       `json:"shared_at,omitzero"`
	EndedAt          time.Time       `json:"ended_at,omitzero"`
	Sharer           string          `json:"sharer,omitempty"`
	ShareID          ArtifactShareID `json:"share_id,omitempty"`
	Title            string          `json:"title,omitempty"`
	URL              string          `json:"url,omitempty"`
	Content          string          `json:"content,omitempty"`
	Caption          string          `json:"caption,omitempty"`
	Note             string          `json:"note,omitempty"`
	UnreadableReason string          `json:"unreadable_reason,omitempty"`
	HasImage         bool            `json:"has_image,omitempty"`
	Mime             string          `json:"mime,omitempty"`
	Width            int             `json:"width,omitempty"`
	Height           int             `json:"height,omitempty"`
	Cited            bool            `json:"cited"`
	AddedAt          time.Time       `json:"added_at"`
	OwnerShared      bool            `json:"-"` // true when shared by the owner's identity (chat link owner-token fallback gate)
}

// ArtifactUpsert is a shared meeting artifact to create or update (deduplicated by ID, ShareID, or canonical URL).
type ArtifactUpsert struct {
	ID               ArtifactID
	Kind             ArtifactKind
	Source           ArtifactSource
	At               float64
	SharedAt         time.Time
	EndedAt          time.Time
	Sharer           string
	ShareID          ArtifactShareID
	MessageID        ArtifactMessageID
	ResourceKey      ArtifactResourceKey
	Title            string
	URL              string
	Content          string
	Caption          string
	Note             string
	UnreadableReason string
	ImageData        []byte
	Mime             string
	Width            int
	Height           int
	UsedOwnerToken   bool
	OwnerShared      bool
}

// ArtifactText is a listed artifact's words and metadata as the minutes model and artifacts.md read it:
// models read words only, never raw image pixels.
type ArtifactText struct {
	N                int
	Kind             ArtifactKind
	Source           ArtifactSource
	At               float64
	Sharer           string
	Title            string
	URL              string
	Content          string
	Caption          string
	Note             string
	UnreadableReason string
	HasImage         bool
}

// ArtifactBook is recordings/<id>/artifacts.json.
type ArtifactBook struct {
	Next      int              `json:"next"` // the next n; n is never reused
	Rev       int64            `json:"rev"`  // PartArtifacts' revision: only goes up
	Artifacts []StoredArtifact `json:"artifacts"`
}

// Index returns the position of artifact n in b.Artifacts, or -1 if absent.
func (b *ArtifactBook) Index(n int) int {
	return slices.IndexFunc(b.Artifacts, func(a StoredArtifact) bool { return a.N == n })
}

// StoredArtifact is one entry of artifacts.json.
type StoredArtifact struct {
	N                int                 `json:"n"`
	ID               ArtifactID          `json:"id"`
	Kind             ArtifactKind        `json:"kind"`
	Source           ArtifactSource      `json:"source"`
	At               float64             `json:"at"`
	SharedAt         time.Time           `json:"shared_at,omitzero"`
	EndedAt          time.Time           `json:"ended_at,omitzero"`
	Sharer           string              `json:"sharer,omitempty"`
	ShareID          ArtifactShareID     `json:"share_id,omitempty"`
	MessageID        ArtifactMessageID   `json:"message_id,omitempty"`
	ResourceKey      ArtifactResourceKey `json:"resource_key,omitempty"`
	Title            string              `json:"title,omitempty"`
	URL              string              `json:"url,omitempty"`
	Content          string              `json:"content,omitempty"`
	Caption          string              `json:"caption,omitempty"`
	Note             string              `json:"note,omitempty"`
	UnreadableReason string              `json:"unreadable_reason,omitempty"`
	HasImage         bool                `json:"has_image,omitempty"`
	Mime             string              `json:"mime,omitempty"`
	Width            int                 `json:"width,omitempty"`
	Height           int                 `json:"height,omitempty"`
	AddedAt          time.Time           `json:"added_at"`
	Version          int                 `json:"version,omitempty"`            // incremented on creation and material updates
	RoomQueued       bool                `json:"room_queued,omitempty"`        // queued for delivery to the live meeting room
	RoomSentVersion  int                 `json:"room_sent_version,omitempty"`  // latest Version delivered to the live meeting room
	LastRoomQueuedAt time.Time           `json:"last_room_queued_at,omitzero"` // latest wall time this artifact was delivered/queued for the room
	RoomNotBefore    time.Time           `json:"room_not_before,omitzero"`     // earliest wall time a coalesced update may be delivered to the room
	OwnerShared      bool                `json:"owner_shared,omitempty"`       // true when posted by the owner's identity
}

// CanonicalArtifactURL normalizes scheme, host, fragment, and trailing slash for matching captured artifact URLs.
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

// SameArtifactURL reports whether two non-empty artifact URLs normalize to the same canonical URL.
func SameArtifactURL(a, b string) bool {
	ca, cb := CanonicalArtifactURL(a), CanonicalArtifactURL(b)
	return ca != "" && ca == cb
}

// RoomArtifact is a shared meeting artifact queued for delivery into the live meeting room conversation.
type RoomArtifact struct {
	Artifact
	Version   int
	Updated   bool      // true when an earlier version of this artifact was already delivered to the room
	NotBefore time.Time // zero when immediately eligible; otherwise earliest wall time to deliver
}

// Artifact returns a as the apps read it, with Cited reflecting the current minutes.
func (a StoredArtifact) Artifact(cited map[int]bool) Artifact {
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

// Words returns a's text fields for artifacts.md and minutes generation.
func (a StoredArtifact) Words() ArtifactText {
	return ArtifactText{
		N:                a.N,
		Kind:             a.Kind,
		Source:           a.Source,
		At:               a.At,
		Sharer:           a.Sharer,
		Title:            a.Title,
		URL:              a.URL,
		Content:          a.Content,
		Caption:          a.Caption,
		Note:             a.Note,
		UnreadableReason: a.UnreadableReason,
		HasImage:         a.HasImage,
	}
}

// FileName returns the artifact's image file name in attachments/, or "" when HasImage is false.
func (a StoredArtifact) FileName() string {
	if !a.HasImage {
		return ""
	}
	ext := ".jpg"
	if a.Mime == PhotoPNG {
		ext = ".png"
	}
	return "a" + strconv.Itoa(a.N) + ext
}

// ArtifactLine formats one artifact line for artifacts.md and the minutes input:
// "[M1] 14:01:05 shared_doc: ..."
func ArtifactLine(n int, clock, words string) string {
	return strings.TrimRight("[M"+strconv.Itoa(n)+"] "+clock+" "+words, " ")
}
