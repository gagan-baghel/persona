package spaceprofile

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const maxSupervisorIDLen = 200

// SupervisorID validates an unmigrated track override. The zero SupervisorID is the absence of an assignment.
type SupervisorID struct{ supervisorID string }

// SupervisorIDNone is the absence of a space-level supervisor conversation.
func SupervisorIDNone() SupervisorID { return SupervisorID{} }

// ParseSupervisorID parses raw as a space supervisor conversation id: empty text means none; a non-empty id has at
// most 200 bytes and contains no whitespace.
func ParseSupervisorID(raw string) (out outcome.Of[SupervisorID, Fail]) {
	if raw == "" {
		return out.Ok(SupervisorIDNone())
	}
	var parts []fail.Invalid
	ok := len(raw) <= maxSupervisorIDLen && strings.IndexFunc(raw, unicode.IsSpace) < 0
	parts = wrong(parts, ok, "spaceprofile.supervisor.invalid", "supervisor")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(SupervisorID{supervisorID: raw})
}

// IsNone reports whether id names no supervisor conversation.
func (id SupervisorID) IsNone() bool { return id.supervisorID == "" }

// IsSame reports whether id and other name the same supervisor conversation.
func (id SupervisorID) IsSame(other SupervisorID) bool { return id.supervisorID == other.supervisorID }

// Wire is the supervisor conversation id as configuration carries it ("" for none). Adapters only.
func (id SupervisorID) Wire() string { return id.supervisorID }
