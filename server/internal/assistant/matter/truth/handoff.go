package truth

import (
	"cmp"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func InScope(sid, supervisor, origin, direction, conversation string) bool {
	return sid != "" && (sid == supervisor || sid == origin || sid == direction || sid == conversation)
}

// Handoff carries the three generations of wait metadata in precedence order.
type Handoff struct {
	id, title, status, waiting, blocker string
	at                                  time.Time
}

func NewHandoff(id, title, phase, stage string, updated, created time.Time) Handoff {
	if updated.IsZero() {
		updated = created
	}
	return Handoff{id: id, title: title, status: cmp.Or(phase, stage, "open"), at: updated}
}
func (h *Handoff) Wait(on, reason string) {
	h.waiting, h.blocker = on, cmp.Or(reason, on)
}
func (h *Handoff) Runtime(w *assistantwire.TaskWaitState) {
	if w != nil {
		h.Wait(string(w.WaitingOn), cmp.Or(w.Reason, w.Target.Summary, w.Target.Ref))
	}
}

// Pointer keeps the application-specific pointer type outside the library.
func Pointer[T any](p Projection, h Handoff, makePointer func(string, string, string, string, time.Time) T) T {
	switch strings.ToLower(strings.TrimSpace(h.waiting)) {
	case "user", "owner":
		if p.Complete() && !p.ids[h.id] {
			h.blocker = "INVALID_OWNER_WAIT " + h.blocker
		}
	}
	return makePointer(h.id, h.title, h.status, h.blocker, h.at)
}
