// Package suggestnext is the hub-made next-message suggestion over an empty composer (docs/assistant/assistant.md
// "Next-message suggestions"): when a turn ends, the next step the agent's final work report offers, or for an
// opted-in chat an app has open, one line the small model proposes; kept per session until a new turn or a message
// takes it away, and shown on the session lists with the same fill-only treatment for a risky suggestion as a
// terminal's own. It moved out of the root package as one component (docs/server/architecture.md "The assistant root
// package"): it reaches the rest of the assistant only through its Host, and the root reaches it only through its
// exported names.
//
//persona:layer application
package suggestnext

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the next-message suggestion takes from the rest of the assistant: the platform's base, the models,
// and what it asks of the settings, the hub's watches, the session lists and the transcripts in its own words
// (docs/server/architecture.md "The assistant root package"). The root's suggestnext_wire.go implements it.
type Host interface {
	platform.Base

	// DeliveryCloseout is the agent's own final work record at the end of reply text, not a quoted example or an
	// earlier reference; "" when the reply ends in none.
	DeliveryCloseout(text string) string
	// FullItem is item id of session sid on machine whole, as its machine keeps it (a list cuts a long answer short).
	FullItem(ctx context.Context, machine, sid, id string) (proto.Item, error)
	// LastTurn is the last turn of items: from the last prompt the owner sent that was not queued; all of them when
	// none is among them.
	LastTurn(items []proto.Item) []proto.Item
	// Models is the models component: the small model that proposes a next message.
	Models() *models.Component
	// NextSuggestionsOn says whether the owner turned the model's suggestions on (next_suggestions, off by default).
	NextSuggestionsOn(ctx context.Context) bool
	// PublishSessions tells the apps machine's session list again.
	PublishSessions(machine string)
	// SessionWatched says whether an app has session sid on machine open: the hub watches it then (session.watch).
	SessionWatched(machine, sid string) bool
	// TurnFailed says whether sess's last turn failed: it ended in an error, or its last text was cut off.
	TurnFailed(sess proto.Session) bool
}

// Component is the next-message suggestion: each session's suggestion, or its call still on its way.
type Component struct {
	host    Host
	nextSug nextSuggestBook
}

// New is the next-message suggestion on h.
func New(h Host) *Component { return &Component{host: h} }
