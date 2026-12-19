// Package wire holds the pure data contracts of the live-notes, meeting-material
// and recording-title algorithms extracted from the recording writers for Wave
// B2-3e (Tracking #34719). It is a contract package (listed in
// server/internal/archguard/testdata/contracts.txt): exported shapes only, no
// logic beyond closed-set validators and no non-standard-library dependency, so
// the hub module can map its JSON decoding models and recordingwire types to and
// from these values.
//
// The algorithms themselves live in the parent livealgo package, which aliases
// these types under their short names.
//
//persona:layer contract
package wire

import "time"

// TopicState is the lifecycle state of one meeting topic as the room set it.
// Closed, mirroring recordingwire's TopicDone / TopicCurrent / TopicOpen.
type TopicState string

const (
	TopicDone    TopicState = "done"
	TopicCurrent TopicState = "current"
	TopicOpen    TopicState = "open"
)

// Valid reports whether s is one of the three topic states.
func (s TopicState) Valid() bool {
	switch s {
	case TopicDone, TopicCurrent, TopicOpen:
		return true
	}
	return false
}

// ProjectStatus is the lifecycle status of a project an earlier meeting is
// linked to. The material keeps only active, paused or done projects. Closed.
type ProjectStatus string

const (
	ProjectActive ProjectStatus = "active"
	ProjectPaused ProjectStatus = "paused"
	ProjectDone   ProjectStatus = "done"
)

// Valid reports whether s is one of the three kept project statuses.
func (s ProjectStatus) Valid() bool {
	switch s {
	case ProjectActive, ProjectPaused, ProjectDone:
		return true
	}
	return false
}

// TitleSource says what wrote a recording's AITitle. The empty string is the
// summary's title written before it was said; "live" is a live title and
// "summary"/"minutes" are the settled sources that stop live-title calls.
// Closed enough for the due rule; the host maps the recordingwire constants.
type TitleSource string

const (
	TitleSourceUnset   TitleSource = ""
	TitleSourceLive    TitleSource = "live"
	TitleSourceSummary TitleSource = "summary"
	TitleSourceMinutes TitleSource = "minutes"
)

// Settled reports whether a title source has settled the name and no further
// live title is due.
func (s TitleSource) Settled() bool {
	return s == TitleSourceSummary || s == TitleSourceMinutes
}

// RecordingKind is the phone's recording kind. The live-title rule only special
// cases an all-day recording, but the field is a closed vocabulary in
// recordingwire and stays a named type here rather than a bare string.
type RecordingKind string

const (
	RecordingNote    RecordingKind = "note"
	RecordingMeeting RecordingKind = "meeting"
	RecordingDay     RecordingKind = "day"
)

// Valid reports whether k is one of the three recording kinds.
func (k RecordingKind) Valid() bool {
	switch k {
	case RecordingNote, RecordingMeeting, RecordingDay:
		return true
	}
	return false
}

// MeetingID is an earlier meeting's recording id. Named because the wire field is
// named ID.
type MeetingID string

// ProjectSlug is a linked project's slug. Named because it is the project's
// stable identifier in the material contract.
type ProjectSlug string

// TodoID is an action item's confirmed to-do id. Named because the wire field is
// named TodoID.
type TodoID string

// Segment is one finished live sentence the live algorithms read: seconds from
// the recording's start. Text "" is a placeholder position.
type Segment struct {
	Start  float64
	End    float64
	Text   string
	Source string
}

// Topic is one meeting topic as the room set it: title, normalized state, the
// seconds from the start when it began (nil when not said) and a short note.
type Topic struct {
	Title string
	State TopicState
	At    *float64
	Note  string
}

// HighlightSaid is one highlight as the room names it: its text and SaidAt, the
// clock time (H:MM or HH:MM) of a batch line. Malformed marks an item that was
// not an object with string text and said_at.
type HighlightSaid struct {
	Text, SaidAt string
	Malformed    bool
}

// Highlight is one resolved highlight: its text and the minute of the live log
// it was made in, At the start of that minute's first line and End the end of
// its last, in recording seconds.
type Highlight struct {
	Text string
	At   float64
	End  float64
}

// Photo is a listed photo's words the material reads: owner caption, recognized
// text and the room's note. N is the photo's listing number.
type Photo struct {
	N                   int
	At                  float64
	Caption, Text, Note string
}

// Calendar is the phone's calendar hint the material reads: its title,
// attendees and location.
type Calendar struct {
	Title     string
	Attendees []string
	Location  string
}

// MinutesPoint is one discussed point the material keeps: text and who.
type MinutesPoint struct {
	Text string
	Who  string
}

// MinutesItem is a decision or an open question the material keeps: its text.
type MinutesItem struct {
	Text string
}

// MinutesAction is an action item the material keeps: who, what, when as said,
// the due date and the confirmed to-do id.
type MinutesAction struct {
	Who     string
	What    string
	By      string
	DueDate string
	TodoID  TodoID
}

// Minutes is the reduced minutes the material may hold: title, when, attendees
// and the four content lists. It mirrors the subset MaterialMinutes keeps from
// recordingwire.Minutes.
type Minutes struct {
	Title     string
	When      string
	Attendees []string
	Points    []MinutesPoint
	Decisions []MinutesItem
	Actions   []MinutesAction
	Open      []MinutesItem
}

// EarlierProject is a project an earlier meeting is linked to: slug, name and
// status only.
type EarlierProject struct {
	Slug   ProjectSlug
	Name   string
	Status ProjectStatus
}

// EarlierMeeting is an earlier meeting as the material has it: its id, display
// name, when/span, reduced minutes and projects.
type EarlierMeeting struct {
	ID       MeetingID
	Name     string
	When     string
	Start    time.Time
	End      time.Time
	Minutes  Minutes
	Projects []EarlierProject
}

// TitleDueInput is the pure snapshot LiveTitleDue reads from a stored recording:
// the fields that decide whether the next live title is due. The caller maps the
// recording model onto it and supplies now; no IO or clock is read here.
type TitleDueInput struct {
	Complete       bool
	Trimmed        bool
	Kind           RecordingKind
	Renamed        string
	Title          string
	CalendarTitle  string
	AITitleFrom    TitleSource
	Chars          int
	LiveTitles     int
	LiveTitleChars int
	Updated        time.Time
	LiveTitleAt    time.Time
}
