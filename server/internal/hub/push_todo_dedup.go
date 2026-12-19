package hub

import (
	"strings"
	"sync"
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

// todoPushEntry records when a structured todo/concern key was reserved or rung.
// token distinguishes this attempt from later reservations after expiry, release, or resolution.
type todoPushEntry struct {
	at    time.Time
	token uint64
}

type todoPushCardEntry struct {
	key   string
	token uint64
}

// todoPushReservation names one atomic structured-key reservation held while push grading runs.
type todoPushReservation struct {
	canonical string
	kind      string
	id        string
	cardID    string
	token     uint64
}

// todoPushBook tracks when each structured todo/concern push key last rang and linked card IDs.
type todoPushBook struct {
	mu    sync.Mutex
	next  uint64
	at    map[string]todoPushEntry
	cards map[string]todoPushCardEntry
}

func (p *Pusher) todoPushNow() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func structuredPushKeyParts(key string) (kind, id, token string, ok bool) {
	if id, reason, matched := assistantwire.TodoPushKeyParts(key); matched {
		return "todo", id, reason, true
	}
	rest, found := strings.CutPrefix(strings.TrimSpace(key), "concern:")
	if !found || strings.Contains(rest, "@") {
		return "", "", "", false
	}
	id, state, found := strings.Cut(rest, ":")
	id, state = strings.TrimSpace(id), strings.TrimSpace(state)
	if !found || id == "" || state == "" {
		return "", "", "", false
	}
	return "concern", id, state, true
}

func concernOfResolvedCard(cardID string) string {
	cardID = strings.TrimSpace(cardID)
	if rest, ok := strings.CutPrefix(cardID, "concern-ask:"); ok {
		return strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(cardID, "concern:"); ok {
		id, _, _ := strings.Cut(rest, ":")
		return strings.TrimSpace(id)
	}
	return ""
}

func deletePrefixedLocked(b *todoPushBook, skip string, prefixes ...string) {
	has := func(s string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				return true
			}
		}
		return false
	}
	for k := range b.at {
		if k != skip && has(k) {
			delete(b.at, k)
		}
	}
	for cid, mapped := range b.cards {
		if mapped.key != skip && has(mapped.key) {
			delete(b.cards, cid)
		}
	}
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
	kind, id, token, ok := structuredPushKeyParts(key)
	if !ok {
		return todoPushReservation{}, true
	}
	canonical := kind + ":" + id + ":" + token
	now := p.todoPushNow()
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, entry := range b.at {
		if now.Sub(entry.at) >= gradingDedupWindow {
			delete(b.at, k)
		}
	}
	for cid, mapped := range b.cards {
		if entry, alive := b.at[mapped.key]; !alive || entry.token != mapped.token {
			delete(b.cards, cid)
		}
	}
	if entry, seen := b.at[canonical]; seen && now.Sub(entry.at) < gradingDedupWindow {
		return todoPushReservation{}, false
	}
	b.next++
	cid := strings.TrimSpace(cardID)
	res := todoPushReservation{
		canonical: canonical,
		kind:      kind,
		id:        id,
		cardID:    cid,
		token:     b.next,
	}
	if b.at == nil {
		b.at = map[string]todoPushEntry{}
	}
	b.at[canonical] = todoPushEntry{at: now, token: res.token}
	if cid != "" {
		if b.cards == nil {
			b.cards = map[string]todoPushCardEntry{}
		}
		b.cards[cid] = todoPushCardEntry{key: canonical, token: res.token}
	}
	return res, true
}

func (p *Pusher) settleTodoPush(res todoPushReservation, allowed bool) {
	if p == nil || res.token == 0 {
		return
	}
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	cur, ok := b.at[res.canonical]
	if !ok || cur.token != res.token {
		if res.cardID != "" {
			if c, has := b.cards[res.cardID]; has && c.token == res.token {
				delete(b.cards, res.cardID)
			}
		}
		return
	}
	if allowed {
		if res.kind == "concern" {
			deletePrefixedLocked(b, res.canonical, "concern:"+res.id+":")
		}
		return
	}
	delete(b.at, res.canonical)
	if res.cardID != "" {
		if c, has := b.cards[res.cardID]; has && c.token == res.token {
			delete(b.cards, res.cardID)
		}
	}
}

func (p *Pusher) todoPushOver(id string) {
	id = strings.TrimSpace(id)
	if p == nil || id == "" {
		return
	}
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	deletePrefixedLocked(b, "", "todo:"+id+":", "concern:"+id+":")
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
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	mapped, ok := b.cards[cid]
	if !ok {
		return
	}
	delete(b.cards, cid)
	if kind, id, _, valid := structuredPushKeyParts(mapped.key); valid {
		deletePrefixedLocked(b, "", kind+":"+id+":")
		return
	}
	delete(b.at, mapped.key)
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
