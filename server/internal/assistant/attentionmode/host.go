// Package attentionmode is the attention mode (#13503, docs/server/server.md "Attention modes"): the mode the user
// sets for a while (fragment, immersive, quiet), kept in the assistant's settings and cached, its end by itself, the
// mode in force that the hub reads in the profile, whether immersive mode lets a task's question wait, and GET and PUT
// /api/v1/assistant/attention. It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported names.
//
//persona:layer application
package attentionmode

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the attention mode takes from the rest of the assistant: the store it keeps the mode in, the log, the
// routes, the profile's report, and the three things a task's question is in focus by (docs/server/architecture.md
// "The assistant root package"). The root's attention.go implements it.
type Host interface {
	platform.Routes

	// Store is the assistant's durable state; nil when it runs without a database.
	Store() platform.Store
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// PublishSoon reports the assistant's snapshot, with the profile the hub reads the mode in, a moment from now.
	PublishSoon()
	// SelfSpace is the space (a track's slug, "" the assistant's own) of conversation self, and whether it could be
	// told.
	SelfSpace(ctx context.Context, self string) (string, bool)
	// SelfMachine is the id of the assistant's own machine, which its supervising conversations run on.
	SelfMachine(ctx context.Context) string
	// TrackKnown: slug is the main space ("") or a registered track that is not archived.
	TrackKnown(ctx context.Context, slug string) bool
}

// Component is the attention mode on one Clock. It keeps no state of its own: the root makes one on each use, on the
// Clock its Service holds.
type Component struct {
	host  Host
	clock *Clock
}

// New is the attention mode on h, reading and writing clock.
func New(h Host, clock *Clock) *Component { return &Component{host: h, clock: clock} }
