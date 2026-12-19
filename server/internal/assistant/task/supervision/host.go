// Package supervision is the supervision's routine digest policy (docs/assistant/unified-entry.md, "Supervision
// (#3124)", the opt-in routine digest of #24025): which routine notices may wait for their recipient's merge window and
// which wake the supervisor at once, the settings that make the policy, the small model's urgency verdict (uncertainty
// always wakes), a to-do's P0 priority, and when the pending notices are due under the enabled digest. It moved out of
// the root package as one component
// (docs/server/architecture.md "The assistant root package"; step 5 of the plan on #19908): it reads a supervision
// signal only as a Notice, which the root's superviseSignal answers, and the to-do book and the model only through
// its Host. The supervise book, the gate that holds and releases its notices, and the signal's own vocabulary stay in
// the root. It also checks the transcript a supervised task's owner result is read from (OwnerResultItemsSafe).
//
//persona:layer application
package supervision

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the digest policy takes from the rest of the assistant: the platform's base, and what it reads of the
// to-do book and which small model judges urgency, each the root Service's member it names, narrowed to the values the
// policy reads (docs/server/architecture.md "The assistant root package"). The root's supervision_wire.go implements
// it.
type Host interface {
	platform.Base

	// TodoNow is to-do id's title and saved priority as the to-do book has them now (Service.todoNow); ok is false
	// when there is no such to-do.
	TodoNow(id string) (title, priority string, ok bool)
	// UrgencyModel is the small model that judges a notice's urgency (Service.digestUrgencyModel when a test set one,
	// else the inbox triage purpose's model).
	UrgencyModel() Model
}

// Model is a model that answers in JSON (the root's jsonModel): it fills out from the reply to system and user.
type Model interface {
	JSON(ctx context.Context, system, user string, out any) error
}

// Component is the digest policy on its Host. It holds no state.
type Component struct {
	host Host
}

// New is the digest policy on h.
func New(h Host) *Component { return &Component{host: h} }
