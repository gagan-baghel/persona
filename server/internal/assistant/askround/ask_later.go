// Package askround ... (doc lives in doc.go)
package askround

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround/askroundwire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Ask_user without holding the turn (#4928): the durable book of the questions asked with wait false, until the
// asking conversation was told how each ended. This file holds the record, the book, its persistence and the
// spoke mark; the root's ask_later.go keeps the orchestration (raising the card, deciding what the end means,
// relaying the message), reaching this book through a small Host.

// AskLaterKey is the settings key the records are kept under.
const AskLaterKey = "assistant.ask_later"

// AskLaterMax is how many questions asked without waiting may be out at once; one more is refused.
const AskLaterMax = 20

// AskLaterKeep: how long after its card's time is up a question whose end could not be told is still tried; past it
// the record is dropped. A variable for the tests.
var AskLaterKeep = 24 * time.Hour

// AskLater is the record of a question asked without waiting, until its conversation was told how it ended.
type AskLater = askroundwire.AskLater

// Host is what the book needs of the rest of the assistant: the store it persists in and the log. platform.Base is
// the assistant's own base, so a component or the root can serve it without a second adapter.
type Host interface {
	platform.Base
}

// Book is the durable book of questions asked without waiting. Its mu guards list; the root holds it as the
// Service's askLaters field.
type Book struct {
	mu sync.Mutex
	// loaded: list was read from the settings. restored: the questions a manager before this one left were put back
	// among the questions out (root's loadAskLater); reading the list for a new question does not do that.
	loaded, restored bool
	list             []AskLater
}

// Lock, Unlock and the list accessors let the root's orchestration keep taking the book's lock as it did when the
// struct lived there (a single mutex per book, so nothing changed about what serializes what).
func (b *Book) Lock()   { b.mu.Lock() }
func (b *Book) Unlock() { b.mu.Unlock() }

// List is the book's records; the caller holds the lock.
func (b *Book) List() []AskLater { return b.list }

// SetList replaces the book's records; the caller holds the lock.
func (b *Book) SetList(list []AskLater) { b.list = list }

// Loaded says whether the records were read; the caller holds the lock.
func (b *Book) Loaded() bool { return b.loaded }

// SetLoaded marks the records read (or failed to read) once the caller's own load ran; the caller holds the lock and
// the root keeps its I/O, so the component never touches the store on the root's behalf for this book.
func (b *Book) SetLoaded(loaded bool) { b.loaded = loaded }

// Restored, MarkRestored: whether the records were put back among the questions out, once.
func (b *Book) Restored() bool { return b.restored }
func (b *Book) MarkRestored()  { b.restored = true }

// Load reads the records once; the caller holds the lock. false when the store could not be read (they stay unloaded,
// and the next call tries again). A book with no store is loaded empty, as before.
func Load(ctx context.Context, h Host, b *Book) bool {
	if b.loaded {
		return true
	}
	var list []AskLater
	if st := h.Store(); st != nil {
		if _, err := st.Setting(ctx, AskLaterKey, &list); err != nil {
			h.Logf("ask_user without waiting: load: %v", err)
			return false
		}
	}
	b.list, b.loaded = list, true
	return true
}

// Save writes the records; the caller holds the lock. A book with no store keeps them in memory.
func Save(ctx context.Context, h Host, b *Book) error {
	st := h.Store()
	if st == nil {
		return nil
	}
	list := b.list
	if list == nil {
		list = []AskLater{}
	}
	return st.PutSetting(ctx, AskLaterKey, list)
}

// Add appends rec, refusing one more than AskLaterMax, and reports what the caller says: ok is false when the book is
// full or could not be written (rec is then not kept). The caller holds the lock.
func Add(ctx context.Context, h Host, b *Book, rec AskLater) (full bool, err error) {
	if len(b.list) >= AskLaterMax {
		return true, nil
	}
	b.list = append(b.list, rec)
	if err := Save(ctx, h, b); err != nil {
		b.list = slices.DeleteFunc(b.list, func(a AskLater) bool { return a.Interaction.ID == rec.Interaction.ID })
		return false, err
	}
	return false, nil
}

// Forget drops the record of interaction id, if any, and persists the book; reports whether one was dropped and the
// write's error, logged as the root always logged it (a stale durable record would replay after a restart).
func Forget(ctx context.Context, h Host, b *Book, id string) (dropped bool, err error) {
	n := len(b.list)
	b.list = slices.DeleteFunc(b.list, func(a AskLater) bool { return a.Interaction.ID == id })
	if len(b.list) == n {
		return false, nil
	}
	if err := Save(ctx, h, b); err != nil {
		h.Logf("ask_user %s: forget its record: %v", id, err)
		return true, err
	}
	return true, nil
}

// Spoke marks the records of session whose card is still up as one whose asker wrote in the conversation, and reports
// whether any changed.
func Spoke(b *Book, session string, at time.Time) bool {
	if session == "" {
		return false
	}
	marked := false
	for i := range b.list {
		if a := &b.list[i]; a.Interaction.SessionID == session && a.SpokeAt.IsZero() && a.Message == "" {
			a.SpokeAt, marked = at, true
		}
	}
	return marked
}

// SpokeOf: the owner wrote in the asking conversation while the question asked without waiting on card id was up.
func SpokeOf(b *Book, id string) bool {
	return slices.ContainsFunc(b.list, func(a AskLater) bool { return a.Interaction.ID == id && !a.SpokeAt.IsZero() })
}

// Find returns the record of interaction id (the caller holds the lock).
func Find(b *Book, id string) (AskLater, bool) {
	i := slices.IndexFunc(b.list, func(a AskLater) bool { return a.Interaction.ID == id })
	if i < 0 {
		return AskLater{}, false
	}
	return b.list[i], true
}
