// Package undelivered is the assistant's kept owner messages (docs/assistant/assistant.md "Messages that could not go
// in", #10194): the owner's messages to an assistant conversation that the hub could not deliver
// (assistant.keep_undelivered), kept in the manager's settings, shown on their conversation's row, sent again in order
// with backoff, looked for in the conversation after a try in doubt, and the owner's Retry, Delete and
// stop-background-and-send routes. It moved out of the root package as one component (docs/server/architecture.md
// "The assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it
// only through its exported methods. The refusal parsing, the wording and the route handlers it uses are
// internal/assistant/undeliveredbg's; a file or function a comment here names without a package is the root's unless
// this package declares it.
//
//persona:layer application
package undelivered

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Host is what the kept messages take from the rest of the assistant: the platform's base and routes, the hub and the
// computers as their ports, and what they ask of the other parts, each one narrow question (docs/server/architecture.md
// "The assistant root package"). The root's undelivered_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// AppLang is Service.appLang: the language an app's request came in (lang), else the owner's.
	AppLang(ctx context.Context, lang string) i18n.Lang
	// ClaimSupervisorSettleLocked claims the supervisor's exact choice that waits on kept message k, which just went
	// in, with the book's lock held, so the claim and the message's drop are one step for the supervisor's reap. It
	// returns what settles that choice once the lock is released; that does nothing when no choice waits on k.
	ClaimSupervisorSettleLocked(k KeptMessage) func(context.Context)
	// Computers is the user's computers (the root's devices.go), whose held Agent messages the owner's Retry and
	// Delete fall through to; nil when the assistant has none.
	Computers() ports.Devices
	// ConversationAvailable is Service.conversationAvailable: an error when the conversation was deleted or its id is
	// not valid.
	ConversationAvailable(ctx context.Context, machine string, id string) error
	// DrainQueued sends conversation id's queued messages on machine, if it has any, now that no kept owner message
	// waits ahead of them.
	DrainQueued(machine string, id string)
	// ForgetOwnerRelayLater is Service.forgetOwnerRelayLater (relay_later.go), for kept message clientMsgID the owner
	// deleted.
	ForgetOwnerRelayLater(ctx context.Context, sid string, clientMsgID string)
	// Hub is the hub, which says whether a kept message's device credential was signed out.
	Hub() ports.Hub
	// LogicalOwnerAction is Service.logicalOwnerAction (logical_undelivered.go): the owner's Retry (retry) or Delete
	// on message mid of conversation sid when it is a logical conversation's input. False when it is not, and nothing
	// was written.
	LogicalOwnerAction(w http.ResponseWriter, r *http.Request, sid string, mid string, retry bool) bool
	// LogicalSwitchUnderWay is Service.logicalSwitchUnderWay: machine's conversation id is a logical conversation
	// whose switch has not activated yet.
	LogicalSwitchUnderWay(ctx context.Context, machine string, id string) bool
	// MarkSupervisorSettleKept is Service.markSupervisorSettleKept: an exact supervisor choice waiting on the owner's
	// message clientMsgID waits on the kept one now.
	MarkSupervisorSettleKept(r assistantwire.SessionRef, clientMsgID string, keepBy time.Time)
	// MessageParams is Service.messageParams: SendParams for the owner's own message (owner), as it would go now.
	MessageParams(ctx context.Context, p assistantwire.SendParams, owner bool) (map[string]any, error)
	// ReapSupervisorSettles is Service.reapSupervisorSettles: the supervisor's choices that waited on kept messages
	// which failed meanwhile are dropped.
	ReapSupervisorSettles(now time.Time)
	// RelayLaterOwnerOutcome is Service.relayLaterOwnerOutcome (relay_later.go): kept message clientMsgID went in
	// (delivered) or not, which settles the relays it carried.
	RelayLaterOwnerOutcome(ctx context.Context, sid string, clientMsgID string, delivered bool)
	// VoidHumanSend forgets the owner's send id to conversation session, which will not go (secret_handoff.go).
	VoidHumanSend(session string, id string)
	// WithOwnerRelayLater is Service.withOwnerRelayLater (relay_later.go): the relays waiting for the owner's next
	// message go in front of p's text, and the returned func settles them once the send's outcome is known.
	WithOwnerRelayLater(ctx context.Context, machine string, sid string, clientMsgID string, p map[string]any, allowNewCarry bool) (func(bool), error)
}

// Component is the kept owner messages: the book a Service gets at their first use (the root's
// undelivered_wire.go).
type Component struct {
	host        Host
	undelivered undeliveredBook
}

// New is the kept messages on h, under lock mu. The lock is the Service's: the supervisor's settle book
// (decision_supervisor_reply.go) holds it over its look at a kept message, so a choice waiting on the message is
// claimed in the same step as the message's drop. A nil mu is a lock of the book's own.
func New(h Host, mu *sync.Mutex) *Component {
	if mu == nil {
		mu = new(sync.Mutex)
	}
	return &Component{host: h, undelivered: undeliveredBook{mu: mu}}
}
