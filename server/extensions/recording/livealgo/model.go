// Package livealgo is the pure, IO-free live-notes, meeting-material and
// recording-title algorithm extracted from the recording module's writers for
// Wave B2-3e (Tracking #34719): cutting UTF-8-safe bytes, cleaning topics and
// highlights, resolving highlight minutes against the live log, clock
// formatting, selecting the latest photos and lines, reducing earlier-meeting
// minutes, ranking earlier meetings by terms, and the live-title due/line and
// head-and-tail rules.
//
// The strong value shapes live in the pure wire contract subpackage and are
// aliased here under their short names, so the algorithms read and return
// livealgo.Topic / Segment / EarlierMeeting while the host maps its JSON
// decoding models and recordingwire types to and from the same contract. There
// is no server/internal import, no IO and no clock; the caller supplies times,
// zones and the already-folded calendar/title fields.
//
//persona:layer library
package livealgo

import (
	"errors"
	"time"

	livewire "github.com/nwverse/persona/server/extensions/recording/livealgo/wire"
)

// Algorithm limits, copied verbatim from the writers' live.go,
// meeting_material.go and recording_title.go so each rule has one home in the
// extension.
const (
	// MaxTopics is the most topics one meeting may keep.
	MaxTopics = 20
	// MaxTopicTitle is the rune limit of one topic title.
	MaxTopicTitle = 80
	// MaxTopicNote is the rune limit of one topic note.
	MaxTopicNote = 200

	// MaxHighlights is the most highlights one meeting may keep.
	MaxHighlights = 4
	// MaxHighlightText is the rune limit of one highlight text.
	MaxHighlightText = 80

	// MaterialLiveRunes bounds the live sentences the answering material keeps.
	MaterialLiveRunes = 12000
	// MaterialPhotoRunes bounds the photos' words the answering material keeps.
	MaterialPhotoRunes = 8000
	// MaterialMaxEarlier is the most earlier meetings the material holds.
	MaterialMaxEarlier = 6

	// LiveTitleFirstChars is the meeting text the first live title waits for.
	LiveTitleFirstChars = 400
	// LiveTitleEvery is the minimum gap between live-title calls.
	LiveTitleEvery = 10 * time.Minute
	// LiveTitleMax caps the live-title calls a recording gets.
	LiveTitleMax = 4
	// LiveTitleStale is how long without an upload a recording is left unnamed.
	LiveTitleStale = 12 * time.Hour
	// LiveTitleHead and LiveTitleTail are the transcript ends a title call reads.
	LiveTitleHead = 2000
	LiveTitleTail = 4000
	// TitleRunes is the most runes a model title keeps ("…" marks a cut).
	TitleRunes = 60
)

// Validation sentinels. Their messages are byte-identical to the writers'
// recordingwire.ErrBadTopics / ErrBadHighlights so the host can bridge the
// errors back with the same text and errors.Is target.
var (
	// ErrBadTopics wraps the limit a topics set broke.
	ErrBadTopics = errors.New("invalid topics")
	// ErrBadHighlights wraps the limit a highlights set broke.
	ErrBadHighlights = errors.New("invalid highlights")
)

// The algorithm's value shapes are the wire contract types, aliased so callers
// name them as livealgo.Topic and friends.
type (
	TopicState     = livewire.TopicState
	ProjectStatus  = livewire.ProjectStatus
	TitleSource    = livewire.TitleSource
	RecordingKind  = livewire.RecordingKind
	MeetingID      = livewire.MeetingID
	ProjectSlug    = livewire.ProjectSlug
	TodoID         = livewire.TodoID
	Segment        = livewire.Segment
	Topic          = livewire.Topic
	HighlightSaid  = livewire.HighlightSaid
	Highlight      = livewire.Highlight
	Photo          = livewire.Photo
	Calendar       = livewire.Calendar
	MinutesPoint   = livewire.MinutesPoint
	MinutesItem    = livewire.MinutesItem
	MinutesAction  = livewire.MinutesAction
	Minutes        = livewire.Minutes
	EarlierProject = livewire.EarlierProject
	EarlierMeeting = livewire.EarlierMeeting
	TitleDueInput  = livewire.TitleDueInput
)

// Closed vocabularies re-export the wire constants under the package's names.
const (
	TopicDone    = livewire.TopicDone
	TopicCurrent = livewire.TopicCurrent
	TopicOpen    = livewire.TopicOpen

	ProjectActive = livewire.ProjectActive
	ProjectPaused = livewire.ProjectPaused
	ProjectDone   = livewire.ProjectDone

	TitleSourceUnset   = livewire.TitleSourceUnset
	TitleSourceLive    = livewire.TitleSourceLive
	TitleSourceSummary = livewire.TitleSourceSummary
	TitleSourceMinutes = livewire.TitleSourceMinutes

	RecordingNote    = livewire.RecordingNote
	RecordingMeeting = livewire.RecordingMeeting
	RecordingDay     = livewire.RecordingDay
)
