package codexask

import "time"

// The phone-answer lifecycle books for Codex cards. The node package owns the
// live lock and the screen/rollout integration; these books hold the typed
// state transitions with an injected clock so the timing rules are testable and
// identical for the terminal, desktop and app-server routes (#33387 W9-A5b).

// HoldTTL is how long a card answered from the phone is not listed again while
// Codex takes the answer (its rollout may lag the keys by a moment).
const HoldTTL = 45 * time.Second

// DismissTTL is how long a card handed back to the computer stays the
// computer's while Codex asks it. A screen read can fail now and then; once the
// card has been off the list for this long the same approval asked again is a
// new occurrence.
const DismissTTL = HoldTTL

// DismissedCard is a card handed back to the computer: its session and when it
// was last listed. Fields stay unexported; the node keeps the map as its
// white-box storage and reaches it through the Dismiss/Touch/Sweep functions.
type DismissedCard struct {
	session string
	seen    time.Time
}

// NewDismissedCard builds a dismissed-card record.
func NewDismissedCard(session string, seen time.Time) DismissedCard {
	return DismissedCard{session: session, seen: seen}
}

// Session reports the session the card was handed back from.
func (d DismissedCard) Session() string { return d.session }

// Seen reports when the card was last listed.
func (d DismissedCard) Seen() time.Time { return d.seen }

// HoldBook records cards answered from the phone until the agent takes them.
// A card id maps to the deadline; HeldIn records the session the card belongs
// to so a screen-driven clear can release only that session's approvals.
type HoldBook struct {
	held   map[string]time.Time
	heldIn map[string]string
}

// Hold marks id of session as answered from the phone until now+ttl.
func (b *HoldBook) Hold(session, id string, now time.Time, ttl time.Duration) {
	if b.held == nil {
		b.held = map[string]time.Time{}
		b.heldIn = map[string]string{}
	}
	b.held[id] = now.Add(ttl)
	b.heldIn[id] = session
}

// Active reports whether id is still within its hold at now.
func (b *HoldBook) Active(id string, now time.Time) bool {
	return now.Before(b.held[id])
}

// Session reports the session a held card belongs to.
func (b *HoldBook) Session(id string) string { return b.heldIn[id] }

// Sweep drops holds whose deadline has passed. The original rule uses After, so
// an entry exactly on its deadline survives one more look.
func (b *HoldBook) Sweep(now time.Time) {
	for id, until := range b.held {
		if now.After(until) {
			delete(b.held, id)
			delete(b.heldIn, id)
		}
	}
}

// ClearSessionPrefix releases every held id of session with the given card-id
// prefix (the approval cards use cxa_). Called when a session's approval
// dialog is seen gone.
func (b *HoldBook) ClearSessionPrefix(session, prefix string) {
	for id, s := range b.heldIn {
		if s == session && hasPrefix(id, prefix) {
			delete(b.held, id)
			delete(b.heldIn, id)
		}
	}
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// Dismiss records id as handed back to session at now.
func Dismiss(m map[string]DismissedCard, session, id string, now time.Time) {
	m[id] = NewDismissedCard(session, now)
}

// Touch refreshes the last-seen time of an already dismissed card.
func TouchDismissed(m map[string]DismissedCard, id string, now time.Time) {
	if d, ok := m[id]; ok {
		d.seen = now
		m[id] = d
	}
}

// SweepDismissed drops cards not seen for longer than ttl (strictly greater).
func SweepDismissed(m map[string]DismissedCard, now time.Time, ttl time.Duration) {
	for id, d := range m {
		if now.Sub(d.seen) > ttl {
			delete(m, id)
		}
	}
}

// ClearDismissedPrefix drops dismissed ids of session carrying prefix.
func ClearDismissedPrefix(m map[string]DismissedCard, session, prefix string) {
	for id, d := range m {
		if d.session == session && hasPrefix(id, prefix) {
			delete(m, id)
		}
	}
}

// approvalOccurrence keeps one open dialog's identity stable across screen
// scans. ApprovalGone / ClearSession clear it, so a later dialog with the same
// node id is a new occurrence rather than a continuation of this card.
type approvalOccurrence struct {
	session string
	at      time.Time
}

// ApprovalBook is the card-id -> first-seen occurrence map.
type ApprovalBook struct {
	created map[string]approvalOccurrence
}

// Ensure returns the stable occurrence time for id. On the first sight (or when
// the session differs) it records at and returns it; otherwise it returns the
// stored first-seen time so the card keeps its identity across scans.
func (b *ApprovalBook) Ensure(session, id string, at time.Time) time.Time {
	if b.created == nil {
		b.created = map[string]approvalOccurrence{}
	}
	occurrence, ok := b.created[id]
	if !ok || occurrence.session != session {
		occurrence = approvalOccurrence{session: session, at: at}
		b.created[id] = occurrence
	}
	return occurrence.at
}

// Matches reports whether id's stored occurrence is exactly session/at.
func (b *ApprovalBook) Matches(session, id string, at time.Time) bool {
	occurrence, ok := b.created[id]
	return ok && occurrence.session == session && occurrence.at.Equal(at)
}

// ClearSession forgets every approval occurrence of session.
func (b *ApprovalBook) ClearSession(session string) {
	for id, occurrence := range b.created {
		if occurrence.session == session {
			delete(b.created, id)
		}
	}
}

// ClearID forgets one occurrence (test/restore helper).
func (b *ApprovalBook) ClearID(id string) { delete(b.created, id) }

// SweepSessions drops occurrences whose session is no longer live.
func (b *ApprovalBook) SweepSessions(live map[string]bool) {
	for id, occurrence := range b.created {
		if !live[occurrence.session] {
			delete(b.created, id)
		}
	}
}
