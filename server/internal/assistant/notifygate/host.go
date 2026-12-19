// Package notifygate is the assistant's decision-rights gate for notify_user and phone_notify: which of those calls
// may ring the phone when push grading is off (an owner decision, an owner-subscribed scheduled or watch task, a
// one-time owner_quote verified against the owner's own recent words, an uncapped P0), the same gate under push
// grading and attention mode for phone_notify, the conversations whose scheduled tasks are internal, the gate
// arguments the phone's phone_notify schema gains and the answer a held phone_notify gives. It also holds what the
// gate reads of the owner's quiet: the hub's low-distraction switch (push_quiet.go) and a track's push_cap
// (track_attention.go), which the root applies to every push. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package notifygate

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Host is what the gate takes from the rest of the assistant: the platform's base, and what it asks of the other
// parts in its own words (docs/server/architecture.md "The assistant root package"). The root's notifygate_wire.go
// implements it.
type Host interface {
	platform.Base

	// AttentionNow is the owner's attention mode now.
	AttentionNow(ctx context.Context) assistantwire.Attention
	// ConversationSpace is the space conversation id runs in ("" the assistant's own), and whether it could be told.
	ConversationSpace(ctx context.Context, id string) (space string, known bool)
	// InboxOrigin says whether conversation id on machine was opened for the Inbox's AI twin; known is false only
	// while the conversations' origins cannot be read.
	InboxOrigin(ctx context.Context, machine, id string) (inbox, known bool)
	// IsMain says whether conversation id is the owner's main conversation.
	IsMain(ctx context.Context, id string) bool
	// MainAndSupervisor are the owner's main conversation and the dedicated background supervisor's conversation
	// ("" when there is none), as the settings name them.
	MainAndSupervisor(ctx context.Context) (main, supervisor string)
	// OwnerSubscribedExternalWatch says whether session on machine is running a live wake of an owner-created
	// external watch at now.
	OwnerSubscribedExternalWatch(ctx context.Context, machine, session string, now time.Time) bool
	// QuoteConsumed says whether the owner quote with this token already authorized a notification within the
	// quotes' age at now. The used-up quotes stay in the root, on the notifications book.
	QuoteConsumed(ctx context.Context, token string, now time.Time) bool
	// Schedule is the assistant's schedule: its tasks, live rounds and run history.
	Schedule() *schedule.Component
	// TaskOrigin is the scheduled task conversation session was opened for, when it was recorded on machine (or
	// either machine is unknown); "" otherwise and while the origins cannot be read.
	TaskOrigin(machine, session string) string
	// Tracks are the registered tracks, archived ones included.
	Tracks(ctx context.Context) []Track
}

// Component is the gate. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
	// quiet is the low-distraction switch's override for tests, which the root's Service holds.
	quiet *Quiet
	// scheduledCard and ownerAskedCard are the card sources of a notice that rings as owner-subscribed: from a
	// scheduled or watch task, and verified by an owner quote (the root's card_layers.go).
	scheduledCard, ownerAskedCard string
	// runLead is how far a scheduled run may start after now and still count as under way in its conversation.
	runLead time.Duration
}

// New is the gate on h. quiet is the low-distraction switch's override for tests, which must not be nil (the root
// hands its Service's). scheduledCard and ownerAskedCard are the card sources a notice the gate lets ring as
// owner-subscribed carries, from a scheduled or watch task and from a verified owner quote; runLead is how far a
// recorded scheduled run may start after now and still count as the conversation's current round.
func New(h Host, quiet *Quiet, scheduledCard, ownerAskedCard string, runLead time.Duration) *Component {
	return &Component{host: h, quiet: quiet, scheduledCard: scheduledCard, ownerAskedCard: ownerAskedCard, runLead: runLead}
}
