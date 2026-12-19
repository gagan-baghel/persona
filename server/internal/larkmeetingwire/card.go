package larkmeetingwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// MeetingCardState identifies the lifecycle phase of an online meeting-minutes card.
type MeetingCardState string

const (
	MeetingCardRecording    MeetingCardState = "recording"
	MeetingCardTranscribing MeetingCardState = "transcribing"
	MeetingCardEnded        MeetingCardState = "ended"
	MeetingCardFinal        MeetingCardState = "final"
)

// Valid reports whether s is one of the known meeting card states.
func (s MeetingCardState) Valid() bool {
	switch s {
	case MeetingCardRecording, MeetingCardTranscribing, MeetingCardEnded, MeetingCardFinal:
		return true
	}
	return false
}

// MeetingCardTopicState identifies whether a live discussion topic is done, current, or open.
type MeetingCardTopicState string

const (
	MeetingCardTopicDone    MeetingCardTopicState = "done"
	MeetingCardTopicCurrent MeetingCardTopicState = "current"
	MeetingCardTopicOpen    MeetingCardTopicState = "open"
)

// MeetingCardAttendance identifies the meeting bot's live speaking mode shown on a meeting card.
type MeetingCardAttendance string

const (
	MeetingCardAttendanceParticipant MeetingCardAttendance = "participant"
	MeetingCardAttendanceListener    MeetingCardAttendance = "listener"
)

// Valid reports whether a is one of the known meeting card attendance modes.
func (a MeetingCardAttendance) Valid() bool {
	return a == MeetingCardAttendanceParticipant || a == MeetingCardAttendanceListener
}

// MeetingCardTopic is one live discussion topic shown on the live meeting card.
type MeetingCardTopic struct {
	Title string                `json:"title"`
	State MeetingCardTopicState `json:"state"`
	Note  string                `json:"note,omitempty"`
}

// MeetingCardAction is one action item shown on a live or final meeting card.
type MeetingCardAction struct {
	Who  string `json:"who,omitempty"`
	What string `json:"what"`
	By   string `json:"by,omitempty"`
}

// MeetingCardMaterial is one shared document, image, file, or link shown on a meeting card.
type MeetingCardMaterial struct {
	N                int                        `json:"n,omitempty"`
	Kind             recordingwire.ArtifactKind `json:"kind"`
	Title            string                     `json:"title,omitempty"`
	URL              string                     `json:"url,omitempty"`
	Sharer           string                     `json:"sharer,omitempty"`
	HasImage         bool                       `json:"has_image,omitempty"`
	Cited            bool                       `json:"cited,omitempty"`
	UnreadableReason string                     `json:"unreadable_reason,omitempty"`
}

// MeetingCard is the structured wire view rendered into a live or final Feishu meeting-minutes card.
type MeetingCard struct {
	State       MeetingCardState `json:"state"`
	RecordingID recordingwire.ID `json:"recording_id,omitempty"`
	WebBase     string           `json:"web_base,omitempty"`
	Location    *time.Location   `json:"-"`

	Title     string        `json:"title,omitempty"`
	StartedAt time.Time     `json:"started_at,omitzero"`
	EndedAt   time.Time     `json:"ended_at,omitzero"`
	Elapsed   time.Duration `json:"elapsed,omitempty"`

	Attendees []string `json:"attendees,omitempty"`

	// Live notes from the existing live-notes pipeline (topics + highlights).
	Topics     []MeetingCardTopic `json:"topics,omitempty"`
	Highlights []string           `json:"highlights,omitempty"`

	// Structured minutes content (core conclusions, decisions, action items, open questions).
	Headline    string              `json:"headline,omitempty"`
	Conclusions []string            `json:"conclusions,omitempty"`
	Decisions   []string            `json:"decisions,omitempty"`
	Actions     []MeetingCardAction `json:"actions,omitempty"`
	OpenItems   []string            `json:"open_items,omitempty"`

	// Shared meeting material (live artifacts or final minutes references).
	Materials []MeetingCardMaterial `json:"materials,omitempty"`

	// Live speaking mode controls (shown only while recording with protocol 2 speaking uplink).
	Attendance MeetingCardAttendance `json:"attendance,omitempty"`
	CanSpeak   bool                  `json:"can_speak,omitempty"`
	// SpeakUnavailable is why Persona cannot speak while it records, when known (#28501): the card says the meeting
	// can only be listened to, and why, in place of the switch.
	SpeakUnavailable recordingwire.SpeakUnavailable `json:"speak_unavailable,omitempty"`
}
