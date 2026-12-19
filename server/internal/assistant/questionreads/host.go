// Package questionreads is the question rail's read marks (#13021, docs/protocol/protocol.md "Question reads"): GET
// and POST /api/v1/sessions/{mid}/{sid}/question-reads answer when the marks of a chat's answers began and which
// questions are marked, and add marks, on the store's question_read_sessions and question_reads, so every device
// agrees on what was read. It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported names.
//
//persona:layer application
package questionreads

import (
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the read marks take from the rest of the assistant: the platform's base (its store keeps the marks)
// and its routes, and the fleet's machine a path names (docs/server/architecture.md "The assistant root package").
// The root's question_reads.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// FleetMachine is the id of the fleet's machine id names (an id another one absorbed: that one); false when the
	// fleet has no such machine, or the assistant runs without a fleet.
	FleetMachine(id string) (string, bool)
}

// Component is the read marks. It holds no state of its own (the marks are rows), so the root makes one on each use.
type Component struct {
	host Host
}

// New is the read marks on h.
func New(h Host) *Component { return &Component{host: h} }
