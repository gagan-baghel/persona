// Package promisecheckadapt converts the kernel's agent reference into the session contract the assistant passes.
//
//persona:layer adapter
package promisecheckadapt

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// IDs reads a session reference through its visitor, as adapters may.
func IDs(ref agentref.Ref) assistantwire.SessionRef {
	var ids refIDs
	ref.Accept(&ids)
	return assistantwire.SessionRef{MachineID: ids.machine, SessionID: ids.session}
}

type refIDs struct{ machine, session string }

func (r *refIDs) VisitRef(machine agentref.MachineID, session agentref.SessionID) {
	r.machine, r.session = machine.Wire(), session.Wire()
}
