package eventbus

import (
	"context"
	"sync/atomic"
	"testing"
)

// A process can be replaced, or lose access, while an activation is in flight.
// The offset must still advance so the dropped record cannot return on restart.
func TestDurableAuthorityAfterActivation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after uint64
		revoke        bool
		want          int
	}{
		{"idle process starts", 0, 1, false, 1},
		{"grant withdrawn during activation", 0, 1, true, 0},
		{"same process resumes", 1, 1, false, 1},
		{"process replaced during activation", 1, 2, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "example/kb"
			store := NewMemoryStore()
			bus := New(store)
			defer bus.Close()
			var activated atomic.Bool
			rec := &recorder{}
			sub := NewSubscriber(id, "example", []string{"kb.changed"}, func(ctx context.Context, event string, p map[string]any) error {
				if !activated.Load() {
					return ErrNotRunning
				}
				return rec.record(ctx, event, p)
			}).WithDurable().WithGuard(func(topic string) error {
				if topic != "kb.changed" || (activated.Load() && tc.revoke) {
					return ErrRevoked
				}
				return nil
			}).WithGeneration(func() uint64 {
				if activated.Load() {
					return tc.after
				}
				return tc.before
			}).WithActivate(func(context.Context) error {
				activated.Store(true)
				return nil
			})
			if err := bus.Subscribe(t.Context(), sub); err != nil {
				t.Fatal(err)
			}
			bus.Publish("kb.changed", nil)
			waitFor(t, "offset after activation", func() bool { return delivered(t, store, id) == 1 })
			bus.Close()
			if !activated.Load() || rec.count() != tc.want {
				t.Fatalf("activated %v, delivered %d, want %d", activated.Load(), rec.count(), tc.want)
			}
			again := New(store)
			defer again.Close()
			after := &recorder{}
			if err := again.Subscribe(t.Context(), durableSubscriber(id, "example", []string{"kb.changed"}, after)); err != nil {
				t.Fatal(err)
			}
			again.Publish("kb.changed", nil)
			waitFor(t, "offset after restart", func() bool { return delivered(t, store, id) == 2 })
			if after.count() != 1 {
				t.Fatalf("got %d events after restart, want just the new event", after.count())
			}
		})
	}
}

func TestRevocationBeforeWakeDoesNotActivate(t *testing.T) {
	const id = "example/kb"
	store := NewMemoryStore()
	bus := New(store)
	defer bus.Close()
	var revoked, woke atomic.Bool
	sub := NewSubscriber(id, "example", []string{"kb.changed"}, func(context.Context, string, map[string]any) error {
		revoked.Store(true)
		return ErrNotRunning
	}).WithDurable().WithGuard(func(string) error {
		if revoked.Load() {
			return ErrRevoked
		}
		return nil
	}).WithActivate(func(context.Context) error {
		woke.Store(true)
		return ErrRevoked
	})
	if err := bus.Subscribe(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	bus.Publish("kb.changed", nil)
	waitFor(t, "dropped event", func() bool { return delivered(t, store, id) == 1 })
	if woke.Load() {
		t.Fatal("woke a revoked subscriber")
	}
}
