// push_todo_dedup.go is the hub-root seam for the structured todo/concern push reservation book.
// The concurrency-safe book and its key/card parsing live in internal/hub/pushburst/todo_dedup.go;
// this file keeps the historical lowercase names as aliases and the *Pusher clock injection plus
// the Pusher method forwarding. The keyless notify_user cooldown book is already pushburst's.
package hub

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/pushburst"
)

// Structured owner-ask pushes ring once per reason or state while waiting on the owner:
// "todo:<id>:<reason>" (assistantwire.TodoPushKey) and "concern:<id>:<state>". Legacy keys
// ("todo:<id>@<round>") and unstructured keys are unaffected. Repeat pushes with the same
// structured key within gradingDedupWindow (12h) are held regardless of push level (including P0).
// For concerns, moving to another state releases the earlier state; EventFleetResolved releases
// the to-do, concern, or tracked card.

type (
	todoPushReservation = pushburst.TodoPushReservation
	todoPushBook        = pushburst.TodoPushBook
)

func (p *Pusher) todoPushNow() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func structuredPushKeyParts(key string) (kind, id, token string, ok bool) {
	return pushburst.StructuredPushKeyParts(key)
}

func concernOfResolvedCard(cardID string) string {
	return pushburst.ConcernOfResolvedCard(cardID)
}

func (p *Pusher) reserveTodoPush(key string) (todoPushReservation, bool) {
	return p.reserveTodoPushCard(key, "")
}

// reserveTodoPushCard reserves a structured todo/concern key before push grading runs so concurrent
// duplicates cannot slip through. Callers must invoke settleTodoPush once grading completes: only an
// allowed push retains the 12-hour lock (and clears earlier concern states); a held or dropped push
// releases this token without affecting prior states.
func (p *Pusher) reserveTodoPushCard(key, cardID string) (todoPushReservation, bool) {
	if p == nil {
		return todoPushReservation{}, true
	}
	return p.todoPushes.ReserveCard(p.todoPushNow(), key, cardID)
}

func (p *Pusher) settleTodoPush(res todoPushReservation, allowed bool) {
	if p == nil {
		return
	}
	p.todoPushes.Settle(res, allowed)
}

func (p *Pusher) todoPushOver(id string) {
	if p == nil {
		return
	}
	p.todoPushes.ResolveTodo(id)
}

func (p *Pusher) resolvedPushOver(cardID string) {
	if p == nil {
		return
	}
	p.burst.ClearCard(cardID)
	if todo := assistantwire.TodoOfAskCard(cardID); todo != "" {
		p.todoPushOver(todo)
		return
	}
	if concern := concernOfResolvedCard(cardID); concern != "" {
		p.todoPushOver(concern)
		return
	}
	cid := strings.TrimSpace(cardID)
	if cid == "" {
		return
	}
	p.todoPushes.ResolveCard(cid)
}

// Keyless notify_user cooldowns delegate to internal/hub/pushburst.CooldownBook.
const notifyKeylessCooldown = pushburst.KeylessCooldown

type (
	notifyCooldownKey         = pushburst.CooldownKey
	notifyCooldownReservation = pushburst.CooldownReservation
)

func keylessNotifyKey(manager, machineID, sessionID, title, body string) notifyCooldownKey {
	return pushburst.KeylessKey(manager, machineID, sessionID, title, body)
}

func (p *Pusher) reserveKeylessNotify(key notifyCooldownKey) (notifyCooldownReservation, bool) {
	if p == nil {
		return notifyCooldownReservation{}, true
	}
	return p.notifyCooldowns.Reserve(p.todoPushNow(), key)
}

func (p *Pusher) settleKeylessNotify(reservation notifyCooldownReservation, delivered bool) {
	if p == nil {
		return
	}
	p.notifyCooldowns.Settle(reservation, delivered)
}
