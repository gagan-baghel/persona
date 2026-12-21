package eventbus

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

// A restored offset says which records are missing, not that the same
// contribution still has permission to receive every old topic.
func TestRestartChecksGapAndRetainedTopics(t *testing.T) {
	const id = "example/updates"
	for _, tc := range []struct {
		name    string
		topics  []string
		revoke  bool
		missing bool
	}{
		{"subscription narrowed", []string{"kb.changed"}, false, false},
		{"one grant revoked", []string{"kb.changed", "inbox.changed"}, true, false},
		{"missing former topics", []string{"kb.changed"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			state := Subscription{
				id: id, extension: "example", topics: []string{"inbox.changed", "kb.changed"}, durable: true,
				nextSeq: 4, floor: 1,
				pending: []Record{{seq: 2, topic: "inbox.changed"}, {seq: 3, topic: "kb.changed"}},
			}
			if tc.missing {
				state.topics = nil
			}
			if err := store.Save(t.Context(), state); err != nil {
				t.Fatal(err)
			}
			bus := New(store)
			defer bus.Close()
			rec := &recorder{}
			sub := durableSubscriber(id, "example", tc.topics, rec)
			if tc.revoke {
				sub = sub.WithGuard(func(topic string) error {
					if topic == "inbox.changed" {
						return ErrRevoked
					}
					return nil
				})
			}
			if err := bus.Subscribe(t.Context(), sub); !errors.Is(err, ErrGap) {
				t.Fatalf("expected local gap report, got %v", err)
			}
			waitFor(t, "retained authorized event", func() bool { return delivered(t, store, id) == 3 })
			if got := rec.snapshot(); len(got) != 1 || got[0].event != "event.kb.changed" {
				t.Fatalf("unexpected deliveries: %v", got)
			}
		})
	}
}

// Exercise a live overflow through Publish. The first notify blocks until
// its record has fallen out of the queue. The gap retry then loses authority.
func TestOverflowRechecksGenerationOnGapRetry(t *testing.T) {
	const id = "example/kb"
	store := NewMemoryStore()
	bus := New(store)
	defer bus.Close()
	var generation atomic.Uint64
	generation.Store(1)
	started, release := make(chan struct{}), make(chan struct{})
	var attempts atomic.Int32
	rec := &recorder{notify: func(ctx context.Context, event string, _ map[string]any) error {
		if event == "event.gap" {
			if attempts.Add(1) == 1 {
				generation.Store(2)
				return ErrNotRunning
			}
		} else if generation.Load() == 1 {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
			}
		}
		return nil
	}}
	sub := durableSubscriber(id, "example", []string{"kb.changed"}, rec).WithQueue(1).WithGeneration(generation.Load)
	if err := bus.Subscribe(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	bus.Publish("kb.changed", nil)
	waitFor(t, "first notification", func() bool { return rec.count() == 1 })
	<-started
	bus.Publish("kb.changed", nil)
	close(release)
	waitFor(t, "drop after generation change", func() bool { return delivered(t, store, id) == 2 })
	if attempts.Load() != 1 || rec.count() != 2 {
		t.Fatalf("stale process saw more deliveries: %v", rec.snapshot())
	}
}
