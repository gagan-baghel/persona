// Delivery identity rules for relay messages (#34788, Lane C2). Every try of a
// message goes under one deterministic once_id, so retries and a manager restart
// never produce a second delivery. The rules here are pure: they read only the
// identity-relevant fields of a relay message and the canonical text hash.
//
//persona:layer library
package relayfold

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
)

// Identity is the identity-relevant projection of a relay message. Its fields
// are unexported so a value can only be built through NewIdentity, keeping the
// hash's input order and the continuation special case in one place.
type Identity struct {
	onceID       string
	from         string
	tool         string
	state        string
	text         string
	digest       string
	at           time.Time
	continuation bool
}

// NewIdentity projects the fields that identify a relay delivery.
func NewIdentity(onceID, from, tool, state string, at time.Time, text string, continuation bool, digest string) Identity {
	return Identity{
		onceID:       onceID,
		from:         from,
		tool:         tool,
		state:        state,
		at:           at,
		text:         text,
		continuation: continuation,
		digest:       digest,
	}
}

// MessageIDText is the deterministic once_id for the given identity parts. It is
// the shared text-hash primitive every relay identity rule builds on.
func MessageIDText(to, from, tool, state string, at time.Time, text string) string {
	return supervisequeue.RelayMsgIDText(to, from, tool, state, at, text)
}

// MessageID is the once_id every try of message m to conversation to goes under:
// a pinned OnceID wins; otherwise it is made from the message, so it is the same
// after a manager restarts and for messages queued before ids existed, and
// different for any other one. A detached continuation's text may change when its
// grant is consumed; its occurrence metadata, not that text, identifies the
// delivery, so the digest replaces the text for continuations.
func MessageID(to string, m Identity) string {
	if m.onceID != "" {
		return m.onceID
	}
	text := m.text
	if m.continuation {
		text = "continuation\x00" + m.digest
	}
	return MessageIDText(to, m.from, m.tool, m.state, m.at, text)
}

// LegacyMessageID is the identity used before continuation text became
// non-identifying. It is retained only when loading an existing queue.
func LegacyMessageID(to string, m Identity) string {
	return MessageIDText(to, m.from, m.tool, m.state, m.at, m.text)
}

// SameLegacyContinuation recognizes the journal occurrence of a queued
// pre-upgrade continuation even after its retry text becomes a no-retry notice.
// Its pinned OnceID deliberately remains the old text hash, so comparing only
// the newly computed ID would append the same journal result again.
func SameLegacyContinuation(a, b Identity) bool {
	return a.continuation && b.continuation && a.digest == "" && b.digest == "" &&
		a.from == b.from && a.tool == b.tool && a.state == b.state && a.at.Equal(b.at)
}
