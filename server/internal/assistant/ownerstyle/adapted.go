package ownerstyle

import (
	"crypto/sha256"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The tone card a tone adaptation wrote its text with (#28985). An adaptation rewrites a draft before it is sent with
// another sender, and its text comes back in the request that sends it, so the card cannot ride along with it: the
// component remembers each adaptation's text (by a digest) with the card its prompt carried, none included, and a send
// of that text as it came back names that card, not its draft's (ToneCardFor). An adaptation the owner then edits
// keeps its draft's card, as any edited draft does. It is kept in memory: a restart forgets it.

const (
	adaptedKeep = 24 * time.Hour // how long an adaptation is remembered: a card waits for its owner about as long
	adaptedMost = 512            // how many are remembered; past it the oldest goes
)

// adaptedCards are the recent adaptations' cards by the digest of their text.
type adaptedCards struct {
	mu   sync.Mutex
	byID map[[sha256.Size]byte]adaptedCard
}

// adaptedCard is one adaptation's card and when it was written.
type adaptedCard struct {
	card proto.ToneCardRef
	at   time.Time
}

// adaptedSum is the digest an adaptation's text is remembered by: trimmed, as a send's text is compared.
func adaptedSum(text string) [sha256.Size]byte { return sha256.Sum256([]byte(strings.TrimSpace(text))) }

// adapted remembers that a tone adaptation wrote text with card (none: no card) at now.
func (c *Component) adapted(text string, card proto.ToneCardRef, now time.Time) {
	a := &c.adaptedCards
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.byID == nil {
		a.byID = map[[sha256.Size]byte]adaptedCard{}
	}
	var oldest [sha256.Size]byte
	var oldestAt time.Time
	for k, v := range a.byID {
		if now.Sub(v.at) > adaptedKeep {
			delete(a.byID, k)
		} else if oldestAt.IsZero() || v.at.Before(oldestAt) {
			oldest, oldestAt = k, v.at
		}
	}
	key := adaptedSum(text)
	if _, again := a.byID[key]; !again && len(a.byID) >= adaptedMost { // the same text again takes its own place
		delete(a.byID, oldest)
	}
	a.byID[key] = adaptedCard{card: card.Kept(), at: now}
}

// ToneCardFor is the tone card text was written with when it goes out as a recent tone adaptation wrote it (the
// adaptation's card, none included), else card, its draft's.
func (c *Component) ToneCardFor(text string, card proto.ToneCardRef) proto.ToneCardRef {
	if c == nil || strings.TrimSpace(text) == "" {
		return card
	}
	a := &c.adaptedCards
	a.mu.Lock()
	defer a.mu.Unlock()
	if got, ok := a.byID[adaptedSum(text)]; ok && time.Since(got.at) <= adaptedKeep {
		return got.card
	}
	return card
}
