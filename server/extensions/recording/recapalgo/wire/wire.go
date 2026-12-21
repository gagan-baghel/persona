// Package wire holds the pure data contracts of the day-recap chunking, note,
// build and render algorithms extracted from the recording writers for Wave
// B2-3d (Tracking #34719). It is a contract package (listed in
// server/internal/archguard/testdata/contracts.txt): exported shapes only, no
// logic beyond closed-set validators and no non-standard-library dependency, so
// the hub module can map its JSON decoding models and recordingwire types to
// and from these values.
//
// The algorithms themselves live in the parent recapalgo package, which aliases
// these types under their short names.
//
//persona:layer contract
package wire

import "time"

// SpeakerID is a canonical hub speaker id ("s2"). It is a named type rather
// than a bare string so contract fields never weaken the wire ratchet; the
// writers map their recordingwire.SpeakerID onto it explicitly.
type SpeakerID string

// TodoID identifies a to-do carried from an earlier recap. It is a named type
// rather than a bare string so contract fields never weaken the wire ratchet.
type TodoID string

// RefID is the id of a meeting reference (a recording, meeting or calendar
// item). It is a named type because the wire field is named ID.
type RefID string

// ActionID is a recap action's stable id ("a1", "a2", ...) assigned after the
// actions are capped. Named because the wire field is named ID.
type ActionID string

// EntryKind is whether a timeline entry is a known meeting or what was said
// outside meetings. It is a closed set: the host's lenient decoder may carry any
// raw word, but NormalizeEntryKind maps it onto one of these two values.
type EntryKind string

const (
	// EntryMeeting is an entry tied to a known meeting.
	EntryMeeting EntryKind = "meeting"
	// EntryOutside is an entry of what was said outside meetings.
	EntryOutside EntryKind = "outside"
)

// Valid reports whether k is one of the two normalized entry kinds.
func (k EntryKind) Valid() bool { return k == EntryMeeting || k == EntryOutside }

// MeetingRefKind is the kind of a meeting reference: another recording, a
// meetings item or a calendar event. Closed, mirroring recordingwire.
type MeetingRefKind string

const (
	RefRecording MeetingRefKind = "recordings"
	RefMeeting   MeetingRefKind = "meetings"
	RefEvent     MeetingRefKind = "events"
)

// Valid reports whether k is one of the three reference kinds.
func (k MeetingRefKind) Valid() bool {
	return k == RefRecording || k == RefMeeting || k == RefEvent
}

// GapReason is the reason a stretch was not recorded. The vocabulary is open:
// the coverage mender keeps unknown reasons verbatim and the renderer says them
// as they are, so this is a named string rather than a closed enum. The known
// reasons are the constants below; the host resolves their localized words.
type GapReason string

const (
	GapPaused      GapReason = "paused"
	GapInterrupted GapReason = "interrupted"
	GapStopped     GapReason = "stopped"
	GapPending     GapReason = "pending"
	GapLost        GapReason = "lost"
	GapErased      GapReason = "erased"
)

// Line is one transcript line the recap algorithms read: its position number,
// recording-seconds span, text and optional aligned speaker label. Recap lines
// never carry photo/artifact/persona markers.
type Line struct {
	N       int
	At      float64
	End     float64
	Text    string
	Speaker SpeakerID
	Unsure  bool
}

// Segment is one cleaned recording segment RecapLines extracts lines from.
type Segment struct {
	N     int
	Start float64
	End   float64
	Text  string
}

// Gap is a stretch of the day the recording does not cover, in recording
// seconds.
type Gap struct {
	From   float64
	To     float64
	Reason GapReason
}

// Span is a recording-seconds interval [From, To].
type Span struct {
	From float64
	To   float64
}

// Chunk is one hour-bounded chunk of a day's lines: its lines, its clock hour,
// where it ends, whether it is finished and the hash of its lines.
type Chunk struct {
	Lines    []Line
	Hour     time.Time
	End      float64
	Finished bool
	Hash     string
}

// MeetingRef is a known meeting or calendar item a timeline entry may point at.
type MeetingRef struct {
	Kind MeetingRefKind
	ID   RefID
	Name string
}

// Meeting is a known meeting or calendar item with its span for MeetingNear.
// A zero To means a calendar item that only starts (it has no end).
type Meeting struct {
	Ref  MeetingRef
	From time.Time
	To   time.Time
}

// Point is one kept timeline point.
type Point struct {
	Text string
	At   float64
	Who  string
}

// Action is one kept suggested to-do.
type Action struct {
	ID      ActionID
	Who     string
	What    string
	By      string
	DueDate string
	At      float64
	TodoID  TodoID
}

// Entry is one timeline entry of a built recap.
type Entry struct {
	From    float64
	To      float64
	Kind    EntryKind
	Title   string
	Meeting *MeetingRef
	Points  []Point
}

// Recap is the pure content of a day recap the build produces; the host adds
// version/revision/timestamps/markdown and persists its recordingwire shape.
type Recap struct {
	Day      string
	Covers   Span
	Summary  string
	Gaps     []Gap
	Timeline []Entry
	Actions  []Action
	// Final drops the "so far" suffix on the covers line; Partial appends the
	// too-long-day note. Both are set by the host after the build.
	Final   bool
	Partial bool
}

// Todo is a to-do remembered from an earlier recap version, keyed by its task.
type Todo struct {
	Task string
	At   float64
	Todo TodoID
}

// SpeakerPerson is one roster person the speaker-context hash fingerprints.
type SpeakerPerson struct {
	ID         SpeakerID
	MergedInto SpeakerID
	Minor      bool
	Me         bool
}

// SpeakerTurn is one aligned speaker turn the hash fingerprints.
type SpeakerTurn struct {
	Start   float64
	End     float64
	Speaker SpeakerID
}

// SpeakerState is the lifecycle state of a meeting's speaker separation block,
// mirroring kbwire.SpeakerState. Closed.
type SpeakerState string

const (
	SpeakerStateWaiting SpeakerState = "waiting"
	SpeakerStateReady   SpeakerState = "ready"
	SpeakerStateFailed  SpeakerState = "failed"
	SpeakerStateCleared SpeakerState = "cleared"
)

// Valid reports whether s is a known speaker state.
func (s SpeakerState) Valid() bool {
	switch s {
	case SpeakerStateWaiting, SpeakerStateReady, SpeakerStateFailed, SpeakerStateCleared:
		return true
	}
	return false
}

// SpeakerQuality is the hub's verdict on speaker-separation reliability,
// mirroring kbwire.SpeakerQuality. Closed.
type SpeakerQuality string

const (
	SpeakerQualityOK  SpeakerQuality = "ok"
	SpeakerQualityLow SpeakerQuality = "low"
)

// Valid reports whether q is a known speaker quality verdict.
func (q SpeakerQuality) Valid() bool {
	return q == SpeakerQualityOK || q == SpeakerQualityLow
}

// SpeakerContext is the speaker roster and timeline the context hash reads. A
// nil pointer means the recording has no speaker block. Covered spans are
// [start, end] seconds pairs, mirroring kbwire.SpeakerSpan.
type SpeakerContext struct {
	State   SpeakerState
	Quality SpeakerQuality
	People  []SpeakerPerson
	Turns   []SpeakerTurn
	Covered [][2]float64
}
