package meetingroom

import (
	"context"
)

// AttendeeFacts is the projected session/room facts the verdict rule reads.
// It mirrors attendeeFacts without the Core proto types.
type attendeeFacts struct {
	Ours             bool
	Online           bool
	Found            bool
	Guest            bool
	Unknown          bool
	Settling         bool
	Running          bool
	BusyStatus       bool
	Starting         bool
	Background       bool
	NeedsYou         bool
	Subagent         bool
	AgentClosed      bool
	IsAssistant      bool
	PermissionBypass bool
	// Agent capability gate (meeting_attendee.go): a non-assistant Agent with
	// a source kind but no send capability cannot take messages.
	SourceKind string
	CapsNil    bool
	CapsSend   bool
}

// AttendeeFacts is the exported alias.
type AttendeeFacts = attendeeFacts

// AttendeeVerdict applies the exact attendeeVerdict precedence from
// meeting_attendee.go: not ours -> not_allowed; offline/missing ->
// unavailable; assistant permission/origin gates -> not_allowed/unavailable;
// agent capability/status gates -> unavailable; busy signals -> busy; else "".
func AttendeeVerdict(f attendeeFacts) string {
	if !f.Ours {
		return VerdictNotAllowed
	}
	if !f.Online || !f.Found {
		return VerdictUnavailable
	}
	if f.IsAssistant {
		if f.Guest {
			return VerdictNotAllowed
		}
		if f.Unknown {
			return VerdictUnavailable
		}
	}
	if f.PermissionBypass {
		return VerdictNotAllowed
	}
	if !f.IsAssistant {
		if f.Subagent || f.AgentClosed {
			return VerdictUnavailable
		}
		if f.SourceKind != "" && (f.CapsNil || !f.CapsSend) {
			return VerdictUnavailable
		}
	}
	if f.BusyStatus || f.Starting || f.Background || f.NeedsYou || f.Settling || f.Running {
		return VerdictBusy
	}
	return ""
}

// AttendeeTarget is the resolved send target.
type attendeeTarget struct {
	Machine string
	Session string
	Persona bool
}

// AttendeeTarget is the exported alias.
type AttendeeTarget = attendeeTarget

// ResolveAttendee chooses the explicit attending session when both ids are
// present, otherwise the configured main chat. Missing either id yields
// found=false.
func ResolveAttendee(explicitMachine, explicitSession, mainMachine, mainSession string) (attendeeTarget, bool) {
	if explicitMachine != "" && explicitSession != "" {
		return attendeeTarget{Machine: explicitMachine, Session: explicitSession}, true
	}
	if mainMachine != "" && mainSession != "" {
		return attendeeTarget{Machine: mainMachine, Session: mainSession}, true
	}
	return attendeeTarget{}, false
}

// CheckAttendee reads the room book and turn state to produce facts for a
// target. The caller supplies the row-derived booleans; SessionPort supplies
// guest/room and running answers.
func (s *Service) CheckAttendee(ctx context.Context, t attendeeTarget, f attendeeFacts) (string, error) {
	if s.sessions != nil && t.Session != "" {
		if tools, guest, err := s.sessions.GuestOf(ctx, t.Machine, t.Session); err == nil {
			_ = tools
			f.Guest = guest
		}
		if room, found, err := s.sessions.RoomOf(ctx, t.Machine, t.Session); err == nil && found && room != "" {
			// The target is this meeting's own room: the room exemption makes
			// the guest flag false and room compaction feeds running.
			f.Guest = false
		}
		if running, err := s.sessions.SessionTurnRunning(ctx, t.Machine, t.Session); err == nil {
			f.Running = running
		} else {
			f.Running = true // conservative refusal on read error
		}
	}
	return AttendeeVerdict(f), nil
}
