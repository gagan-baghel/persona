package webpublishadapt

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

const settlementWaitGrace = 3 * time.Second

// Drafts and pending state changes have separate indexes, even for the same interaction.
type waiters[ID ~string, Event any] struct {
	mu            sync.Mutex
	byID          map[ID]*waiter[ID, Event]
	byInteraction map[wireids.InteractionID]*waiter[ID, Event]
	early         map[ID]Event
}

func newWaiters[ID ~string, Event any]() waiters[ID, Event] {
	return waiters[ID, Event]{
		byID:          make(map[ID]*waiter[ID, Event]),
		byInteraction: make(map[wireids.InteractionID]*waiter[ID, Event]),
		early:         make(map[ID]Event),
	}
}

func (s *waiters[ID, Event]) register(id ID, interactionID wireids.InteractionID) *waiter[ID, Event] {
	w := &waiter[ID, Event]{id: id, interactionID: interactionID, done: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev, ok := s.early[id]; ok {
		delete(s.early, id)
		w.resolve(ev)
	}
	s.byID[id] = w
	if interactionID != "" {
		s.byInteraction[interactionID] = w
	}
	return w
}

func (s *waiters[ID, Event]) unregister(w *waiter[ID, Event]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID[w.id] == w {
		delete(s.byID, w.id)
	}
	if s.byInteraction[w.interactionID] == w {
		delete(s.byInteraction, w.interactionID)
	}
}

// A local withdrawal applies only to a live draft. It must not buffer an early event.
func (s *waiters[ID, Event]) active(id ID) *waiter[ID, Event] {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[id]
}

// settle returns the card to dismiss, if the hub event matched a live confirmation.
func (s *waiters[ID, Event]) settle(id ID, interactionID wireids.InteractionID, ev Event) wireids.InteractionID {
	if id == "" && interactionID == "" {
		return ""
	}
	s.mu.Lock()
	w := s.byID[id]
	if w == nil && interactionID != "" {
		w = s.byInteraction[interactionID]
	}
	if w == nil && id != "" {
		if len(s.early) > 64 {
			clear(s.early)
		}
		s.early[id] = ev
	}
	s.mu.Unlock()

	if w == nil {
		return ""
	}
	w.resolve(ev)
	return cmp.Or(interactionID, w.interactionID)
}

type waiter[ID ~string, Event any] struct {
	id            ID
	interactionID wireids.InteractionID
	once          sync.Once
	done          chan struct{}
	event         Event
}

// Closing done publishes the first result to every reader, including after an early settlement.
func (w *waiter[ID, Event]) resolve(ev Event) {
	w.once.Do(func() {
		w.event = ev
		close(w.done)
	})
}

func (w *waiter[ID, Event]) result() (event Event, settled bool) {
	select {
	case <-w.done:
		return w.event, true
	default:
		return event, false
	}
}

// Only an answered card gets a grace period for the asynchronous hub receipt.
func (w *waiter[ID, Event]) wait(ctx context.Context, answered bool) (Event, bool) {
	event, settled := w.result()
	if settled {
		return event, true
	}
	if answered {
		timer := time.NewTimer(settlementWaitGrace)
		defer timer.Stop()
		select {
		case <-w.done:
		case <-timer.C:
		case <-ctx.Done():
			return event, false
		}
	}
	// A receipt can race the timer or a cancelled or dismissed card.
	return w.result()
}
