package cardpolicy

import (
	"sync"
	"time"
)

// Book is the questions the question timeout leaves waiting (assistant/ask_timeout.go): the owner's, for good, and
// those whose turn could not be read, until a recheck. By card id and the time the card was asked, so the check does
// not read every one of them again each time; an entry goes with its card. The zero Book is empty and ready to use.
// Its lock is a leaf: no method calls out while holding it.
type Book struct {
	mu   sync.Mutex
	left map[string]left
}

type left struct {
	asked time.Time
	owner bool      // the owner's: never answered by the timeout
	until time.Time // not the owner's as far as known: looked at again from then
}

// Keep drops every entry whose card live does not name: its card ended.
func (b *Book) Keep(live func(card string) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id := range b.left {
		if !live(id) {
			delete(b.left, id)
		}
	}
}

// Waits says whether the card asked at asked is still left waiting at now: the owner's, or not yet due a recheck. A
// card asked again (another asked time) is not.
func (b *Book) Waits(card string, asked, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	l, seen := b.left[card]
	return seen && l.asked.Equal(asked) && (l.owner || now.Before(l.until))
}

// Leave records the card asked at asked as left waiting: for good when owner, else until until.
func (b *Book) Leave(card string, asked time.Time, owner bool, until time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.left == nil {
		b.left = map[string]left{}
	}
	b.left[card] = left{asked: asked, owner: owner, until: until}
}

// What one routing tick does with a card at a rung: AskCardHold returns one of these.
const (
	// HoldWait keeps the card at this rung because its hold has not run out.
	HoldWait = iota
	// HoldPause keeps the card at a busy rung without counting the elapsed time.
	HoldPause
	// HoldMove hands the card one rung up (or reminds the last rung).
	HoldMove
)

// ChainExpirySafety is how long before a chain card's expiry an undelivered rung stops waiting and moves up. It covers
// a tick interval and the relay send, leaving the next rung a final chance while the card is still answerable.
const ChainExpirySafety = 2 * time.Minute

// AskCardHold decides askTick's handling of a card at one rung: HoldWait, HoldPause or HoldMove. shown is whether
// the rung has actually seen it: delivered for a chain card, shown in its turn for a to-do card. An undelivered card
// gets the busy pause only while its rung is working and, for a chain card, its relay has not failed. A chain card
// also moves once less than ChainExpirySafety remains before expiry, even on a busy rung, so it cannot expire while
// its hold is paused.
func AskCardHold(now, held, since, expiresAt time.Time, chain, shown, busy, deliveryFailed bool,
	holdFor, busyMax time.Duration) int {
	if !shown {
		if chain && !expiresAt.IsZero() && !now.Add(ChainExpirySafety).Before(expiresAt) {
			return HoldMove
		}
		if busy && (!chain || !deliveryFailed) && now.Sub(held) < busyMax {
			return HoldPause
		}
	}
	if now.Sub(since) < holdFor {
		return HoldWait
	}
	return HoldMove
}
