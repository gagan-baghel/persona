// This file holds the pure value contracts for the debate build, merge-note and
// citation/chunking algorithms extracted from the recording writers for Wave
// B2-3c (Tracking #34719). The model-answer shapes (Debate, DebatePosition, ...)
// live in wire.go; these are the built/stored shapes the writers persist and
// the merge-call note shapes, plus the small calendar/people/todo values the
// pure algorithms read. Exported shapes only: no logic and no non-stdlib
// dependency here.
//
//persona:layer contract
package wire

import "time"

// SpeakerID is a canonical hub speaker id ("s2"). It is a named type rather than
// a bare string so the wire-types ratchet sees a closed id vocabulary and the
// writers map their recordingwire.SpeakerID onto it explicitly.
type SpeakerID string

// Span is a recording-seconds interval [start, end], mirroring the hub's
// recordingwire.SpeakerSpan.
type Span [2]float64

// StoredAlso is one additional supporting line of a built debate position.
// Attribution fields (Over/Speaker/...) are filled later by the core speaker
// timeline service; the build only sets At/Span/Est/SaidBy.
type StoredAlso struct {
	At            float64
	Span          *Span
	Est           bool
	Over          map[SpeakerID]float64
	SaidBy        SpeakerID
	Speaker       SpeakerID
	SpeakerUnsure bool
}

// StoredPosition is one side of a built disagreement: the verified stance, its
// time and optional who, plus speaker-timeline attribution fields.
type StoredPosition struct {
	Stance        string
	At            float64
	Span          *Span
	Est           bool
	Over          map[SpeakerID]float64
	SaidBy        SpeakerID
	Speaker       SpeakerID
	SpeakerUnsure bool
	Also          []StoredAlso
	Who           string
}

// StoredOutcome is how a settled built debate ended; Decision is the kept
// decision index citing the same line, nil when none matches.
type StoredOutcome struct {
	Text     string
	At       float64
	Decision *int
}

// StoredDebate is one built disagreement in the shape the writers store on the
// minutes (recordingwire.MinutesDebate), without any JSON tags: the writers map
// onto their tagged wire type.
type StoredDebate struct {
	Question  string
	Topic     string
	Status    DebateStatus
	At        float64
	Positions []StoredPosition
	Outcome   *StoredOutcome
}

// MergeDebateAlso is an additional supporting citation in a merge-call debate
// note (mirrors prompts.KBMinutesDebateAlso).
type MergeDebateAlso struct {
	Line            int
	Speaker, Holder string
}

// MergeDebatePosition is one side of a merge-call debate note.
type MergeDebatePosition struct {
	Line            int
	Stance, Who     string
	Speaker, Holder string
	Also            []MergeDebateAlso
}

// MergeDebate is a disagreement carried into the merging call.
type MergeDebate struct {
	Question, Topic string
	Settled         bool
	Positions       []MergeDebatePosition
	OutcomeText     string
	OutcomeLine     int
}

// NotedCitation is the citation coordinates of one note for NotedLines.
type NotedCitation struct {
	Line, Photo, Artifact int
}

// NotedAlso is one supporting line citation of a debate position.
type NotedAlso struct {
	Line int
}

// NotedPosition is one debate position's citations for NotedLines.
type NotedPosition struct {
	Line int
	Also []NotedAlso
}

// NotedDebate is a debate's citations for NotedLines.
type NotedDebate struct {
	Positions   []NotedPosition
	OutcomeLine int
}

// NotedPart is the citation-only view of a merge part NotedLines reads.
type NotedPart struct {
	Points, Decisions, Actions, Open []NotedCitation
	Debates                          []NotedDebate
}

// CalendarItem is a calendar or meeting entry matchCalendar scores.
type CalendarItem struct {
	At    time.Time
	Title string
}

// CalendarWindow is the pure time window matchCalendar selects inside: Start is
// the recording start (the distance origin), From is the inclusive window start
// (Start minus the ahead allowance) and To is the exclusive window end (the
// recording end).
type CalendarWindow struct {
	Start time.Time
	From  time.Time
	To    time.Time
}

// PeopleInput is who attended a recording: CaptureParticipants are the people
// the meeting platform reported as joined (only when the capture named them and
// the list is non-empty), else the calendar Attendees when a calendar exists.
type PeopleInput struct {
	CaptureParticipants []string
	HasCalendar         bool
	CalendarAttendees   []string
}

// TodoID identifies a to-do carried from an earlier minutes. It is a named type
// rather than a bare string so contract fields never weaken the wire ratchet.
type TodoID string

// TodoAction is one minutes action's task key and carried to-do id for
// KeepTodos.
type TodoAction struct {
	Who, What string
	TodoID    TodoID
}

// DebateLabels are the already-translated, layout-independent words the debate
// section needs. The host resolves every i18n key (including the status
// template wrapping) so the algorithm package stays free of server/internal/i18n.
type DebateLabels struct {
	// Heading is the translated "Disagreements" word (without the "## " and newline).
	Heading string
	// StatusOpen is the fully rendered status suffix for an open debate
	// (the debate_status template filled with the open word).
	StatusOpen string
	// StatusSettled is the fully rendered status suffix for a settled debate.
	StatusSettled string
	// Outcome is the translated outcome prefix, e.g. "Outcome: ".
	Outcome string
}

// DebateRenderOptions controls the debate Markdown renderer. Clock formats a
// seconds offset as the "[HH:MM:SS] " prefix; Esc escapes the text a layout
// writes (identity for the legacy layout, star-escaping for the overview); Who
// returns the fully rendered speaker/who suffix for a position (the host injects
// the core speaker resolver or the static who label). The callbacks keep all
// Core/i18n resolution out of the pure algorithm.
type DebateRenderOptions struct {
	Labels DebateLabels
	Clock  func(sec float64) string
	Esc    func(string) string
	Who    func(StoredPosition) string
}
