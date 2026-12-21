package pushburst

import (
	"container/heap"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"
)

// KeylessCooldown is how long a keyless notify_user alert keeps the same content about one
// session quiet after it was handed to a device route. It is separate from the twelve-hour
// structured-key rule: this is a model-driven notice, not a to-do still waiting on the owner.
const KeylessCooldown = 10 * time.Minute

// MaxCooldownEntries bounds live reservations and delivered cooldowns together. The oldest
// reservation is evicted at the cap, so high-cardinality input cannot grow this book without limit.
const MaxCooldownEntries = 4096

// CooldownKey is comparable without encoding identities into a delimiter-separated string.
// content is the full SHA-256 of two uint64-length-prefixed byte strings, so embedded NUL bytes,
// slashes and every other byte keep their original title/body boundary.
type CooldownKey struct {
	manager, machineID, sessionID string
	content                       [32]byte
}

// CooldownReservation names one atomic claim. token distinguishes it from a later claim of
// the same key after expiry, release or eviction; a stale attempt must never release that new claim.
type CooldownReservation struct {
	key   CooldownKey
	token uint64
}

type cooldownEntry struct {
	key   CooldownKey
	token uint64
	at    time.Time
	index int
}

type cooldownQueue []*cooldownEntry

func (q cooldownQueue) Len() int { return len(q) }
func (q cooldownQueue) Less(i, j int) bool {
	if q[i].at.Equal(q[j].at) {
		return q[i].token < q[j].token
	}
	return q[i].at.Before(q[j].at)
}
func (q cooldownQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}
func (q *cooldownQueue) Push(v any) {
	e := v.(*cooldownEntry)
	e.index = len(*q)
	*q = append(*q, e)
}
func (q *cooldownQueue) Pop() any {
	old := *q
	last := len(old) - 1
	e := old[last]
	old[last] = nil
	e.index = -1
	*q = old[:last]
	return e
}

// CooldownBook remembers keyless notify_user reservations. A reservation suppresses
// concurrent duplicates before push grading; it becomes the ten-minute cooldown only when the push
// was handed to at least one device route. Failed, held and zero-device attempts release it.
type CooldownBook struct {
	mu        sync.Mutex
	at        map[CooldownKey]*cooldownEntry
	queue     cooldownQueue
	nextToken uint64
}

// KeylessKey derives the dedup identity from the manager, machine, session and exact content.
// Identity fields stay structured. Only title and body need hashing; their fixed-width length
// prefixes make the encoded byte sequence unambiguous even when either contains NUL.
func KeylessKey(manager, machineID, sessionID, title, body string) CooldownKey {
	hash := sha256.New()
	var size [8]byte
	for _, s := range []string{title, body} {
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		hash.Write(size[:])
		hash.Write([]byte(s))
	}
	var content [32]byte
	copy(content[:], hash.Sum(nil))
	return CooldownKey{manager: manager, machineID: machineID, sessionID: sessionID, content: content}
}

// Reserve atomically reserves key before grading. Only one concurrent caller can
// reserve a live key. Expired entries are removed from the heap root, and a full book evicts its
// oldest entry, keeping both memory and per-claim work bounded.
func (b *CooldownBook) Reserve(now time.Time, key CooldownKey) (CooldownReservation, bool) {
	if b == nil {
		return CooldownReservation{}, true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if current := b.at[key]; current != nil {
		if now.Sub(current.at) < KeylessCooldown {
			return CooldownReservation{}, false
		}
		b.removeLocked(current)
	}
	for len(b.queue) > 0 && now.Sub(b.queue[0].at) >= KeylessCooldown {
		b.removeLocked(b.queue[0])
	}
	if len(b.at) >= MaxCooldownEntries {
		b.removeLocked(b.queue[0])
	}
	b.nextToken++
	if b.nextToken == 0 {
		b.nextToken++
	}
	if b.at == nil {
		b.at = map[CooldownKey]*cooldownEntry{}
	}
	e := &cooldownEntry{key: key, token: b.nextToken, at: now}
	heap.Push(&b.queue, e)
	b.at[key] = e
	return CooldownReservation{key: key, token: e.token}, true
}

// Settle releases reservation unless delivered is true.
func (b *CooldownBook) Settle(reservation CooldownReservation, delivered bool) {
	if delivered {
		return
	}
	b.Release(reservation)
}

// Release removes exactly reservation's claim. If expiry or capacity eviction already
// allowed a newer claim of the same key, its different token makes this release a no-op.
func (b *CooldownBook) Release(reservation CooldownReservation) {
	if b == nil || reservation.token == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if current := b.at[reservation.key]; current != nil && current.token == reservation.token {
		b.removeLocked(current)
	}
}

func (b *CooldownBook) removeLocked(e *cooldownEntry) {
	if b.at[e.key] != e {
		return
	}
	delete(b.at, e.key)
	heap.Remove(&b.queue, e.index)
}
