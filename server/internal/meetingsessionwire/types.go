// Package meetingsessionwire is the domain-neutral contract for the authoritative hot state of one meeting
// session: the attending turn, the just-me turn and the room binding. It carries only wire shapes, closed
// values and the frozen settings rows the hub persists; it names no recorder, provider or extension. The
// pure rules live in internal/meetingsession and the settings-backed resident service in its application
// package, which converts between these shapes and the core.
//
// The settings rows below keep the exact JSON shape of the pre-domain books (assistant.meeting_turns,
// assistant.just_me_turns and assistant.guests) so a hub upgrade reads and writes the same bytes.
//
//persona:layer contract
package meetingsessionwire

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// Phase is the lifecycle phase of a meeting session's attending turn.
type Phase string

const (
	// PhaseIdle is no attending turn mark.
	PhaseIdle Phase = "idle"
	// PhaseSending is a turn batch marked sent but not yet seen started.
	PhaseSending Phase = "sending"
	// PhaseRunning is a turn seen started and not yet seen ended.
	PhaseRunning Phase = "running"
	// PhaseEnded is a turn whose end was seen or recovered.
	PhaseEnded Phase = "ended"
)

// DomainID is the neutral reference to the durable recording or meeting document a session mark points at.
// It is the pre-domain "recording" id, renamed for a domain-neutral contract.
type DomainID string

// SessionKey identifies one Agent or assistant session on one machine. It is comparable and keys the
// in-memory books; the persisted map key is the canonical "machine/session" string.
type SessionKey struct {
	Machine wireids.MachineID `json:"machine_id"`
	Session wireids.SessionID `json:"session_id"`
}

// TurnMark is the neutral read model of one attending meeting-turn mark.
type TurnMark struct {
	Key      SessionKey `json:"key"`
	DomainID DomainID   `json:"domain_id,omitempty"`
	SentAt   time.Time  `json:"sent_at"`
	Started  bool       `json:"started,omitempty"`
	EndedAt  time.Time  `json:"ended_at,omitzero"`
	Persona  bool       `json:"persona,omitempty"`
}

// JustMeMark is the neutral read model of one owner-private just-me turn mark.
type JustMeMark struct {
	Key     SessionKey `json:"key"`
	SentAt  time.Time  `json:"sent_at"`
	Started bool       `json:"started,omitempty"`
	EndedAt time.Time  `json:"ended_at,omitzero"`
	Held    bool       `json:"held,omitempty"`
}

// RoomKind is the closed vocabulary of a RoomBinding's kind. The zero RoomKind is no room kind; only the constants
// below name one. It is a named string so the wire contract never carries a bare "Kind" string, while its JSON value
// stays the historical literal.
type RoomKind string

const (
	// RoomKindMeeting marks a meeting's room conversation. Its JSON value is the historical guestKindMeeting
	// literal "meeting", identical to GuestKindMeeting.
	RoomKindMeeting RoomKind = "meeting"
)

// RoomBinding is the neutral read model of a meeting room conversation bound to a session.
type RoomBinding struct {
	Key      SessionKey `json:"key"`
	DomainID DomainID   `json:"domain_id,omitempty"`
	Tools    []string   `json:"tools,omitempty"`
	Kind     RoomKind   `json:"kind,omitempty"`
}

// AttendanceRole is the closed vocabulary of the role the assistant attends an active capture in. The zero value is
// no known role; only the constants below name one. It is a named string so the wire contract never carries a bare
// "Role" string, while its JSON value stays the capture source's historical literal.
type AttendanceRole string

const (
	// AttendanceParticipant means the assistant may speak and take part in the meeting.
	AttendanceParticipant AttendanceRole = "participant"
	// AttendanceListener means the assistant hears and transcribes but does not speak.
	AttendanceListener AttendanceRole = "listener"
)

// Valid reports whether r is one of the closed attendance roles.
func (r AttendanceRole) Valid() bool {
	return r == AttendanceParticipant || r == AttendanceListener
}

// ParseAttendanceRole normalizes a raw attendance role read from a capture source into the closed neutral set. It
// trims surrounding space and case; an empty value or a role this contract does not enumerate (for example a
// room-only notes role or "off") reports ok=false so callers keep the projection they already have.
func ParseAttendanceRole(raw string) (AttendanceRole, bool) {
	role := AttendanceRole(strings.ToLower(strings.TrimSpace(raw)))
	switch role {
	case AttendanceParticipant, AttendanceListener:
		return role, true
	default:
		return "", false
	}
}

// CaptureState is the closed lifecycle state of one projected capture.
type CaptureState string

const (
	// CaptureStateActive is a meeting capture still in progress.
	CaptureStateActive CaptureState = "active"
	// CaptureStateEnded is a capture that has finished and left the active set.
	CaptureStateEnded CaptureState = "ended"
)

// Valid reports whether s is one of the closed capture states.
func (s CaptureState) Valid() bool {
	return s == CaptureStateActive || s == CaptureStateEnded
}

// CaptureSource is the neutral identifier of the capture source that owns a projection. It is an open named string:
// each capture adapter maps its own source kind into this type, and the contract names no provider. It is named so a
// source discriminator is never a bare "Kind" string.
type CaptureSource string

// CaptureExternalID is the external platform's identifier for a captured meeting (for example its meeting id). It is
// a named id rather than a bare string so the wire ratchet keeps ids typed.
type CaptureExternalID string

// CaptureProjection is the domain-neutral hot read model of one in-progress meeting capture, projected one way from
// the capture port's lifecycle events and authoritative lists into the resident session book. It names no provider
// or recorder: Source and ExternalID carry the adapter's own identifiers opaquely.
type CaptureProjection struct {
	// DomainID is the neutral reference to the durable recording document the capture belongs to.
	DomainID DomainID `json:"domain_id"`
	// Source is the adapter-owned capture source identifier.
	Source CaptureSource `json:"source,omitempty"`
	// ExternalID is the source platform's meeting identifier, when known.
	ExternalID CaptureExternalID `json:"external_id,omitempty"`
	// Title is the meeting's current title.
	Title string `json:"title,omitempty"`
	// Attendance is the role the assistant attends in; the zero value is unknown.
	Attendance AttendanceRole `json:"attendance,omitempty"`
	// State is the projection's lifecycle state; active entries live in the active set.
	State CaptureState `json:"state"`
	// LiveLineCount is the latest projected live-line position.
	LiveLineCount int `json:"live_line_count,omitempty"`
	// TopicCount is the last authoritative live-snapshot topic count.
	TopicCount int `json:"topic_count,omitempty"`
	// HighlightCount is the last authoritative live-snapshot highlight count.
	HighlightCount int `json:"highlight_count,omitempty"`
	// ArtifactCount is the projected shared-artifact count.
	ArtifactCount int `json:"artifact_count,omitempty"`
	// UpdatedAt is when the projection last changed.
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	// Revision is the resident book's monotonic projection revision at the last change.
	Revision int64 `json:"revision"`
}

// Snapshot is one session's aggregate hot state for a read. A nil Turn/JustMe/Room means that mark is absent.
type Snapshot struct {
	Key        SessionKey         `json:"key"`
	Phase      Phase              `json:"phase"`
	Turn       *TurnMark          `json:"turn,omitempty"`
	JustMe     *JustMeMark        `json:"just_me,omitempty"`
	Room       *RoomBinding       `json:"room,omitempty"`
	DomainID   DomainID           `json:"domain_id,omitempty"`
	Attendance AttendanceRole     `json:"attendance,omitempty"`
	Capture    *CaptureProjection `json:"capture,omitempty"`
	Revision   int64              `json:"revision"`
}

// TurnRecord is the frozen assistant.meeting_turns map value. Its tags are the historical JSON shape and must stay
// byte-compatible with the pre-domain turn book; in particular the domain reference still serializes under the
// historical "recording" name even though the Go field is domain-neutral.
type TurnRecord struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
	DomainID  DomainID          `json:"recording"`
	SentAt    time.Time         `json:"sent_at"`
	Started   bool              `json:"started,omitempty"`
	EndedAt   time.Time         `json:"ended_at,omitzero"`
	Persona   bool              `json:"persona,omitempty"`
}

// JustMeRecord is the frozen assistant.just_me_turns map value, byte-compatible with justMeTurn.
type JustMeRecord struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
	SentAt    time.Time         `json:"sent_at"`
	Started   bool              `json:"started,omitempty"`
	EndedAt   time.Time         `json:"ended_at,omitzero"`
	Held      bool              `json:"held,omitempty"`
}

// GuestKind is the closed vocabulary of the assistant.guests "kind" discriminator. The zero GuestKind is a plain
// guest conversation with no special kind (the historical empty string). The known values are the kinds the hub
// writes today; a value from a newer peer is still decoded as this named string and preserved opaquely so the map
// round-trips byte-for-byte, which is why the type stays string-backed rather than rejecting unknown values.
type GuestKind string

const (
	// GuestKindPlain is the zero value: an ordinary guest conversation with no kind.
	GuestKindPlain GuestKind = ""
	// GuestKindMeeting marks a meeting's room conversation. It is the historical guestKindMeeting value.
	GuestKindMeeting GuestKind = "meeting"
	// GuestKindBotHandoff is a proxy-reply guest (historical guestKindBotHandoff).
	GuestKindBotHandoff GuestKind = "bot_handoff"
	// GuestKindBotGroup is a group @bot guest (historical guestKindBotGroup).
	GuestKindBotGroup GuestKind = "bot_group"
	// GuestKindLarkXDM is an allowlisted one-to-one larkx chat visitor (historical larkxdm.GuestKind).
	GuestKindLarkXDM GuestKind = "larkx_dm"
)

// GuestRecord is one assistant.guests map value. It carries every guest kind so the map round-trips unchanged; the
// session domain reads the meeting-room subset (GuestKindMeeting), and the other kinds are preserved opaquely. The tags
// are the historical JSON shape, including the domain reference under "recording".
type GuestRecord struct {
	MachineID      wireids.MachineID `json:"machine_id"`
	Tools          []string          `json:"tools"`
	At             time.Time         `json:"at"`
	Kind           GuestKind         `json:"kind,omitempty"`
	DomainID       DomainID          `json:"recording,omitempty"`
	Handoff        string            `json:"handoff,omitempty"`
	Group          string            `json:"group,omitempty"`
	LarkxDM        string            `json:"larkx_dm,omitempty"`
	RuntimeSession string            `json:"runtime_session,omitempty"`
}
