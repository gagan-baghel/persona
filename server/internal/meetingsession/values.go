package meetingsession

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// MachineID is a machine id as meetingsession knows it. The zero MachineID is no machine id; ParseMachineID never makes
// one.
type MachineID struct{ machine string }

// ParseMachineID is the machine id raw names; empty text is invalid.
func ParseMachineID(raw string) (out outcome.Of[MachineID, Fail]) {
	if parts := machineIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(MachineID{machine: raw})
}

// machineIDRule adds what is wrong with raw as a machine id to parts.
func machineIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "meetingsession.machine.empty", "machine")
}

// Wire is the machine id as the wire carries it. Adapters only.
func (m MachineID) Wire() string { return m.machine }

// SessionID is a session id as meetingsession knows it. The zero SessionID is no session id; ParseSessionID never makes
// one.
type SessionID struct{ session string }

// ParseSessionID is the session id raw names; empty text is invalid.
func ParseSessionID(raw string) (out outcome.Of[SessionID, Fail]) {
	if parts := sessionIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(SessionID{session: raw})
}

// sessionIDRule adds what is wrong with raw as a session id to parts.
func sessionIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "meetingsession.session.empty", "session")
}

// Wire is the session id as the wire carries it. Adapters only.
func (x SessionID) Wire() string { return x.session }
