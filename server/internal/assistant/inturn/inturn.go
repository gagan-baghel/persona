// Package inturn keeps what a conversation is to see inside its running turn: a child agent's report and a card
// climbing its custody chain wait, per conversation, for that conversation's next tool call, which carries the
// oldest entries that fit after its own result. Entries too large for the remaining inline budget stay for a later
// small result, and what a conversation does not take within the book's age/count limit is dropped here; the
// ordinary delivery after the turn still has it.
//
//persona:layer library
package inturn

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// An entry waits at most maxAge; at most perConversation wait for one conversation (the oldest go first).
const (
	maxAge          = time.Hour
	perConversation = 20
)

// Book is what waits for each conversation's next tool call, by the conversation's session id. The zero Book is an
// empty one, ready to use.
type Book[T any] struct {
	mu      sync.Mutex
	notes   map[string][]note[T]
	flights map[string]*flight
	signals sync.Mutex
}

// note is one entry: key identifies it (a later one with the same key replaces it), at is when it was kept.
type note[T any] struct {
	key string
	at  time.Time
	v   T
}

// Hold keeps v for conversation to under key, kept at at; an entry with the same key is replaced.
func (b *Book[T]) Hold(to, key string, at time.Time, v T) {
	if b == nil || to == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.notes == nil {
		b.notes = map[string][]note[T]{}
	}
	list := slices.DeleteFunc(b.notes[to], func(n note[T]) bool { return n.key == key || at.Sub(n.at) > maxAge })
	list = append(list, note[T]{key: key, at: at, v: v})
	if len(list) > perConversation {
		list = list[len(list)-perConversation:]
	}
	b.notes[to] = list
}

// Take returns what waits for conversation to, oldest first, and forgets it; what waited past the limit is left out.
func (b *Book[T]) Take(to string, now time.Time) []T {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	list := b.notes[to]
	delete(b.notes, to)
	b.mu.Unlock()
	var out []T
	for _, n := range list {
		if now.Sub(n.at) <= maxAge {
			out = append(out, n.v)
		}
	}
	return out
}

// TakeMatching is Take with a kind filter: entries whose value passes accept are taken and
// returned oldest first; entries that do not pass stay in the book with their key and age.
// Expired entries are dropped as in Take. A nil accept takes everything. This lets one
// shared book serve the tool-result path (every kind) and a wake-merge path that consumes
// only the report/card kinds and leaves conversation relays for the tool-result path.
func (b *Book[T]) TakeMatching(to string, now time.Time, accept func(T) bool) []T {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	list := b.notes[to]
	var taken []T
	var rest []note[T]
	for _, n := range list {
		if now.Sub(n.at) > maxAge {
			continue
		}
		if accept == nil || accept(n.v) {
			taken = append(taken, n.v)
		} else {
			rest = append(rest, n)
		}
	}
	if len(rest) == 0 {
		delete(b.notes, to)
	} else {
		b.notes[to] = rest
	}
	b.mu.Unlock()
	return taken
}

// HasMatching reports whether the book holds at least one entry for conversation to passing accept (nil accepts any).
// It is a non-destructive peek used by the tool-result notice hook to avoid announcing a message that the same call's
// in-turn block is about to show in full.
func (b *Book[T]) HasMatching(to string, accept func(T) bool) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range b.notes[to] {
		if accept == nil || accept(n.v) {
			return true
		}
	}
	return false
}

// Merge is the texts as one block: several events of one parent are seen together, not as a run of fragments:
// a single text as it is, more numbered under a line that says how many there are.
func Merge(texts []string) string {
	texts = slices.DeleteFunc(slices.Clone(texts), func(t string) bool { return strings.TrimSpace(t) == "" })
	if len(texts) <= 1 {
		return strings.Join(texts, "")
	}
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(texts)) + " updates from your agents, oldest first:")
	for i, t := range texts {
		b.WriteString("\n\n[" + strconv.Itoa(i+1) + "] " + t)
	}
	return b.String()
}
