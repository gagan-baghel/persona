package boundthread

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Status is the lifecycle of one binding. The zero Status is invalid.
type Status struct{ status string }

func (status Status) Wire() string { return status.status }

func StatusActive() Status      { return Status{"active"} }
func StatusUnbound() Status     { return Status{"unbound"} }
func StatusReplaced() Status    { return Status{"replaced"} }
func StatusInvalidated() Status { return Status{"invalidated"} }

// StatusArchived is a read-only projection, never a stored transition.
func StatusArchived() Status { return Status{"archived"} }

func ParseStatus(raw string) (out outcome.Of[Status, Fail]) {
	status := Status{raw}
	switch status {
	case StatusActive(), StatusUnbound(), StatusReplaced(), StatusInvalidated():
		return out.Ok(status)
	default:
		return out.Err(invalid{fail.NewInvalids(fail.NewInvalid(fail.NewCode("boundthread.status.invalid"), fail.NewPart("status")))})
	}
}

func (status Status) known() {
	if status == (Status{}) {
		defect.Raise("boundthread.Status", "the zero Status")
	}
}

// CanEndAs rules out reactivating any historical row, even after a later unbind.
func (status Status) CanEndAs(next Status) bool {
	status.known()
	next.known()
	return status == StatusActive() && (next == StatusUnbound() || next == StatusReplaced() || next == StatusInvalidated())
}

// Conversation is the current availability of the logical root. The zero Conversation is invalid.
type Conversation struct{ conversation uint8 }

func ConversationAvailable() Conversation { return Conversation{1} }
func ConversationArchived() Conversation  { return Conversation{2} }
func ConversationMissing() Conversation   { return Conversation{3} }

// Resolve projects only the current association. A replaced row never points back to its former chat.
func (status Status) Resolve(conversation Conversation) Status {
	status.known()
	if conversation == (Conversation{}) {
		defect.Raise("boundthread.Status.Resolve", "the zero Conversation")
	}
	switch status {
	case StatusUnbound(), StatusReplaced():
		return StatusUnbound()
	case StatusInvalidated():
		return StatusInvalidated()
	}
	switch conversation {
	case ConversationMissing():
		return StatusInvalidated()
	case ConversationArchived():
		return StatusArchived()
	default:
		return StatusActive()
	}
}

func (status Status) HasConversation() bool {
	status.known()
	return status == StatusActive() || status == StatusArchived()
}
