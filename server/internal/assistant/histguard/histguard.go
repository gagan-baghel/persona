// Package histguard bounds what the manager's durable conversation history costs when it falls back to the source
// (docs/assistant/assistant.md "Durable assistant history (#11936, phase 1)"). When the database is slow, every reader
// of a conversation's page reads it from the node instead; Reads shares one fetch and one decode of identical page
// requests in flight and admits at most a few distinct ones per conversation at a time, and Pressure holds the
// background stores and the history sweep back while durable reads keep timing out, so they do not compete with the
// readers for memory and for the database (#23433).
//
//persona:layer library
package histguard

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// ReadTimeout bounds a source page read shared by several readers: it outlives the reader that started it (the
	// others still wait for it) but never the hub's own 30 s request deadline.
	ReadTimeout = 25 * time.Second
	// perConversation is how many distinct source page reads one conversation has in flight at a time: the newest page
	// and an older one a reader scrolls to, not every preview and page size each client asks for at once.
	perConversation = 2
)

// Reads shares source page reads among identical requests in flight. The zero Reads is ready to use.
type Reads[T any] struct {
	group singleflight.Group
	mu    sync.Mutex
	slots map[string]chan struct{} // by conversation: its admitted reads, full when perConversation are in flight
	users map[string]int           // by conversation: the reads holding or waiting for its slots
}

// Do reads key's page once for every identical request in flight. The first request's fetch runs detached from its
// caller, bounded by ReadTimeout and ended early when stop ends (the service stops); it waits for one of
// conversation's slots first, so distinct pages of one conversation are read a few at a time. fetch reads and decodes
// the page once; every caller gets own(page), its own copy of what it may change (the items it folds and strips), and
// still gives up at its own deadline.
func (r *Reads[T]) Do(ctx, stop context.Context, key, conversation string, fetch func(context.Context) (T, error), own func(T) T) (T, error) {
	shared := r.group.DoChan(key, func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ReadTimeout)
		defer cancel()
		if stop != nil && stop.Done() != nil {
			defer context.AfterFunc(stop, cancel)()
		}
		release, err := r.admit(readCtx, conversation)
		if err != nil {
			var zero T
			return zero, err
		}
		defer release()
		return fetch(readCtx)
	})
	var zero T
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-shared:
		if res.Err != nil {
			return zero, res.Err
		}
		return own(res.Val.(T)), nil
	}
}

// admit waits for one of conversation's slots and returns its release.
func (r *Reads[T]) admit(ctx context.Context, conversation string) (func(), error) {
	r.mu.Lock()
	if r.slots == nil {
		r.slots, r.users = map[string]chan struct{}{}, map[string]int{}
	}
	slots := r.slots[conversation]
	if slots == nil {
		slots = make(chan struct{}, perConversation)
		r.slots[conversation] = slots
	}
	r.users[conversation]++
	r.mu.Unlock()
	leave := func() {
		r.mu.Lock()
		if r.users[conversation]--; r.users[conversation] == 0 {
			delete(r.users, conversation)
			delete(r.slots, conversation)
		}
		r.mu.Unlock()
	}
	select {
	case slots <- struct{}{}:
		return func() { <-slots; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
