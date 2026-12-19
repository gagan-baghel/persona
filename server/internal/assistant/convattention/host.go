// Package convattention is the main conversation's silent-round unread cache: whether the latest finished revision of
// the owner's main conversation ended in a silent supervision round (and, if so, when the owner's last visible round
// ended), read off the node's read loop by a bounded scan of the conversation's tail, kept per revision in
// persona_settings assistant.conversation_attention.v2, and applied to the main conversation's row in the inventory.
// It moved out of the root package as one component (#7891): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported methods.
//
//persona:layer application
package convattention

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the conversation attention takes from the rest of the assistant: the platform's base, the main
// conversation's row as its node lists it, and what it asks of the other parts, each in its own words
// (docs/server/architecture.md "The assistant root package"). The root's convattention_wire.go implements it.
type Host interface {
	platform.Base
	platform.SessionLookup

	// NodeLayer is whether the assistant reaches the machines through a device layer of its own, so that a node lists
	// their sessions (NodeSession); without one there is no listed row to check a verdict against.
	NodeLayer() bool
	// PublishSessions publishes machine's session list to the apps again, so the main conversation's row reads a new
	// verdict.
	PublishSessions(machine string)
	// SettingsMainRoute is the owner's main conversation and the machine its route goes to, as the settings say.
	SettingsMainRoute(ctx context.Context) (session, machine string)
}

// Component is the conversation attention on a Host, with the cache the Service held before the move.
type Component struct {
	host Host

	convAttention conversationAttentionBook
}

// New is the conversation attention on h, its cache empty until its first read of the store.
func New(h Host) *Component { return &Component{host: h} }
