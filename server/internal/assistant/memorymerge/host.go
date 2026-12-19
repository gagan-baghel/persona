// Package memorymerge is the memory merge report (#9440): every ten minutes the assistant's computer is asked for the
// runs its node made of merging the copies other Claude profiles hold into the assistant's one memory, and a run the
// user has not been told about is written into memory-merge.md in the memory directory and told in one push. It moved
// out of the root package as one component (docs/server/architecture.md "The assistant root package"): it reaches the
// rest of the assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package memorymerge

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Host is what the memory merge report takes from the rest of the assistant: the platform's base, and what it asks of
// the settings, the spaces and the pushes in its own words (docs/server/architecture.md "The assistant root package").
// The root's memorymerge_wire.go implements it.
type Host interface {
	platform.Base

	// MachineAndMain are the assistant's computer and its main conversation, as the settings name them, from one read;
	// machine is "" when none is set.
	MachineAndMain(ctx context.Context) (machine, main string)
	// SpaceCwd is the directory of space ("" the assistant's own) on d; "" for a space that has none there.
	SpaceCwd(ctx context.Context, d assistantwire.Device, space string) string
	// TellMerged pushes n, which says the report is there, as the card ledger's memory merge source.
	TellMerged(ctx context.Context, n assistantwire.Notification)
}

// Component is the memory merge report on a Host. It holds no state of its own (what the user was told is kept in the
// store), so the root makes one each time it runs the loop.
type Component struct {
	host Host
}

// New is the memory merge report on h.
func New(h Host) *Component { return &Component{host: h} }
