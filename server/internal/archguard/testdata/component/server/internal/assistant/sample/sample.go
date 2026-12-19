// Package sample keeps the golden of scripts/gen/new_component.py: the component every new one starts as, before it is
// written into the words of its own. It is one component of the assistant (docs/server/architecture.md "The assistant
// root package"): it keeps its own state, it reaches the rest of the assistant only through its Host (host.go), and the
// root reaches it only through the methods it exports (the root's sample_wire.go).
//
//persona:layer application
package sample

import "sync"

// Component is the sample component on a Host: what it keeps and what it decides, both its own. A Service gets it at
// its first use (the root's sample_wire.go), so a test that builds a Service as a literal gets one too.
type Component struct {
	host Host

	// mu guards the component's own state, which goes in the fields below it. State the root keeps instead is a field of
	// its Service, and the component reaches it through its Host.
	mu sync.Mutex
}

// New is the sample component on h, with no state yet.
func New(h Host) *Component { return &Component{host: h} }
