// Package recapalgo is the pure, IO-free day-recap algorithm extracted from the
// recording module's writers for Wave B2-3d (Tracking #34719): extracting and
// hour-chunking the day's lines, selecting and finding chunks, hashing the
// speaker context, building and deduplicating the recap, matching meetings and
// to-dos, withdrawing erased content and rendering the Markdown.
//
// The strong value shapes live in the pure wire contract subpackage and are
// aliased here under their short names, so the algorithms read and return
// recapalgo.Line / Chunk / Recap while the host maps its JSON decoding models
// and recordingwire types to and from the same contract. There is no
// server/internal import, no IO and no clock; the caller supplies times and the
// zone for formatted text and injects every localized word.
//
//persona:layer library
package recapalgo

import (
	"time"

	recapwire "github.com/nwverse/persona/server/extensions/recording/recapalgo/wire"
)

// Algorithm limits, copied verbatim from the writers' day_recap_write.go and
// limits.go so the rule has one home in the extension.
const (
	MaxChunks         = 60 // a long day's recap reads at most this many chunks
	KeepFirst         = 20 // of the chunks a long day keeps, its first; the rest are newest
	NoteEntries       = 12 // what a chunk's notes keep
	NotePoints        = 8  // of an entry
	NoteActions       = 12 //
	MergePoints       = 300
	MergeActions      = 100
	MaxEntries        = 100 // of a recap's timeline
	EntryPoints       = 20  // of an entry
	TitleRunes        = 60
	SummaryRunes      = 600
	NoteSummaryRunes  = 200
	MeetingNearWindow = 15 * time.Minute // how far from an entry a named calendar item may start
	// TodoNearSeconds is how far apart (seconds) same-task actions may be and
	// still be one to-do; writers.recapTodoNear is the untyped 15*60.
	TodoNearSeconds = 15 * 60
	// ActionMax caps the actions of one recap, spread evenly (writers.capItems).
	ActionMax = 100

	// ChunkRunes is the rune budget of one hour chunk (writers.minutesChunk).
	ChunkRunes = 12000
	// LineRunes caps one transcript line (recordingwire.MinutesLineRunes).
	LineRunes = 4000
	// NoteRunes caps a noted item text (writers.minutesNoteRunes).
	NoteRunes = 160
	// TextRunes caps a built point/action text (writers.minutesTextRunes).
	TextRunes = 400

	// Try limits for a chunk's notes, mirroring recordingwire.MinutesTries and
	// MinutesTimeoutTries.
	NoteTries        = 3
	NoteTimeoutTries = 4
)

// The algorithm's value shapes are the wire contract types, aliased so callers
// name them as recapalgo.Line and friends.
type (
	SpeakerID      = recapwire.SpeakerID
	TodoID         = recapwire.TodoID
	RefID          = recapwire.RefID
	ActionID       = recapwire.ActionID
	EntryKind      = recapwire.EntryKind
	MeetingRefKind = recapwire.MeetingRefKind
	GapReason      = recapwire.GapReason
	Line           = recapwire.Line
	Segment        = recapwire.Segment
	Gap            = recapwire.Gap
	Span           = recapwire.Span
	Chunk          = recapwire.Chunk
	MeetingRef     = recapwire.MeetingRef
	Meeting        = recapwire.Meeting
	Point          = recapwire.Point
	Action         = recapwire.Action
	Entry          = recapwire.Entry
	Recap          = recapwire.Recap
	Todo           = recapwire.Todo
	SpeakerPerson  = recapwire.SpeakerPerson
	SpeakerTurn    = recapwire.SpeakerTurn
	SpeakerState   = recapwire.SpeakerState
	SpeakerQuality = recapwire.SpeakerQuality
	SpeakerContext = recapwire.SpeakerContext
	NoteItem       = recapwire.NoteItem
	NoteEntry      = recapwire.NoteEntry
	ChunkNote      = recapwire.ChunkNote
	Notes          = recapwire.Notes
	AnswerPoint    = recapwire.AnswerPoint
	AnswerEntry    = recapwire.AnswerEntry
	AnswerAction   = recapwire.AnswerAction
	Answer         = recapwire.Answer
	NotePart       = recapwire.NotePart
	Labels         = recapwire.Labels
	RenderOptions  = recapwire.RenderOptions
	BuildInput     = recapwire.BuildInput
)

// Closed vocabularies re-export the wire constants under the package's names.
const (
	EntryMeeting = recapwire.EntryMeeting
	EntryOutside = recapwire.EntryOutside

	RefRecording = recapwire.RefRecording
	RefMeeting   = recapwire.RefMeeting
	RefEvent     = recapwire.RefEvent

	GapPaused      = recapwire.GapPaused
	GapInterrupted = recapwire.GapInterrupted
	GapStopped     = recapwire.GapStopped
	GapPending     = recapwire.GapPending
	GapLost        = recapwire.GapLost
	GapErased      = recapwire.GapErased

	SpeakerStateWaiting = recapwire.SpeakerStateWaiting
	SpeakerStateReady   = recapwire.SpeakerStateReady
	SpeakerStateFailed  = recapwire.SpeakerStateFailed
	SpeakerStateCleared = recapwire.SpeakerStateCleared

	SpeakerQualityOK  = recapwire.SpeakerQualityOK
	SpeakerQualityLow = recapwire.SpeakerQualityLow
)
