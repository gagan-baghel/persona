package eventbus

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// captured is one delivery as the subscriber saw it.
type captured struct {
	event  string
	params map[string]any
}

// recorder remembers deliveries and may block or fail them.
type recorder struct {
	mu     sync.Mutex
	events []captured
	notify func(context.Context, string, map[string]any) error
}

func (r *recorder) record(ctx context.Context, event string, params map[string]any) error {
	r.mu.Lock()
	r.events = append(r.events, captured{event: event, params: params})
	r.mu.Unlock()
	if r.notify != nil {
		return r.notify(ctx, event, params)
	}
	return nil
}

func (r *recorder) snapshot() []captured {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]captured(nil), r.events...)
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		<-time.After(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func durableSubscriber(id, extension string, topics []string, rec *recorder) Subscriber {
	return NewSubscriber(id, extension, topics, rec.record).WithDurable()
}

func delivered(t *testing.T, store *MemoryStore, id string) uint64 {
	t.Helper()
	state, ok := store.state(id)
	if !ok {
		return 0
	}
	return state.delivered
}

// A restart resumes at the durable delivery offset: delivered events are not
// sent again, and the event that was recorded but not delivered is replayed.
func TestRestartReplaysFromDurableDeliveryOffset(t *testing.T) {
	store := NewMemoryStore()
	release := make(chan struct{})
	blocked := make(chan struct{}, 1)
	var calls atomic.Int64
	first := &recorder{notify: func(ctx context.Context, _ string, _ map[string]any) error {
		if calls.Add(1) == 1 {
			return nil
		}
		select {
		case blocked <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}

	bus := New(store)
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/kb", "example", []string{"kb.changed"}, first)); err != nil {
		t.Fatal(err)
	}
	bus.Publish("kb.changed", map[string]any{"n": 1})
	waitFor(t, "the first delivery", func() bool { return delivered(t, store, "example/kb") == 1 })

	bus.Publish("kb.changed", map[string]any{"n": 2})
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the second delivery did not start")
	}
	bus.Close()

	second := &recorder{}
	restarted := New(store)
	if err := restarted.Subscribe(t.Context(), durableSubscriber("example/kb", "example", []string{"kb.changed"}, second)); err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	waitFor(t, "the replay", func() bool { return second.count() == 1 })
	events := second.snapshot()
	if n := int(events[0].params["n"].(float64)); n != 2 {
		t.Fatalf("replayed %v, want only the undelivered event 2", events)
	}
	if calls.Load() != 2 {
		t.Fatalf("the first bus delivered %d events, want 2 attempts", calls.Load())
	}
}

// One subscriber's events arrive in the order they were published.
func TestPublisherOrderPreservedPerSubscriber(t *testing.T) {
	store := NewMemoryStore()
	rec := &recorder{}
	bus := New(store)
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/kb", "example", []string{"kb.changed"}, rec)); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	const n = 64
	for i := 0; i < n; i++ {
		bus.Publish("kb.changed", map[string]any{"n": i})
	}
	waitFor(t, "every event", func() bool { return rec.count() == n })
	for i, got := range rec.snapshot() {
		if got.event != "event.kb.changed" {
			t.Fatalf("event %d is %q", i, got.event)
		}
		if int(got.params["n"].(float64)) != i {
			t.Fatalf("event %d carries n=%v", i, got.params["n"])
		}
	}
}

// A subscriber that does not take its events holds up nobody: Publish returns,
// the other subscriber still receives every event, and the slow one loses its
// oldest waiting events.
func TestSlowSubscriberDoesNotBlockPublisher(t *testing.T) {
	store := NewMemoryStore()
	release := make(chan struct{})
	slow := &recorder{notify: func(ctx context.Context, _ string, _ map[string]any) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	fast := &recorder{}
	bus := New(store)
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/slow", "example", []string{"kb.changed"}, slow).WithQueue(8)); err != nil {
		t.Fatal(err)
	}
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/fast", "example", []string{"kb.changed"}, fast).WithQueue(1024)); err != nil {
		t.Fatal(err)
	}

	const n = 200
	start := time.Now()
	for i := 0; i < n; i++ {
		bus.Publish("kb.changed", map[string]any{"n": i})
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Publish waited for the slow subscriber: %v", elapsed)
	}
	waitFor(t, "the fast subscriber's events", func() bool { return fast.count() == n })

	state, ok := store.state("example/slow")
	if !ok || state.floor == 0 {
		t.Fatalf("the slow subscriber kept no gap state: %+v", state)
	}
	close(release)
	bus.Close()
}

// Revoking the subscription stops delivery at once; the waiting event is
// dropped rather than delivered after the permission comes back.
func TestPermissionRevocationStopsDelivery(t *testing.T) {
	store := NewMemoryStore()
	var revoked atomic.Bool
	rec := &recorder{}
	sub := durableSubscriber("example/kb", "example", []string{"kb.changed"}, rec).WithGuard(func(string) error {
		if revoked.Load() {
			return ErrRevoked
		}
		return nil
	})
	bus := New(store)
	if err := bus.Subscribe(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	bus.Publish("kb.changed", map[string]any{"n": 1})
	waitFor(t, "the allowed event", func() bool { return delivered(t, store, "example/kb") == 1 })

	revoked.Store(true)
	bus.Publish("kb.changed", map[string]any{"n": 2})
	waitFor(t, "the dropped event", func() bool { return delivered(t, store, "example/kb") == 2 })
	if got := rec.count(); got != 1 {
		t.Fatalf("the subscriber saw %d events after revocation, want 1", got)
	}
}

// An event wakes an idle subscriber: activation runs before the event is
// delivered, not after.
func TestOnEventStartsIdleProcess(t *testing.T) {
	store := NewMemoryStore()
	var active atomic.Bool
	var mu sync.Mutex
	var order []string
	say := func(step string) {
		mu.Lock()
		order = append(order, step)
		mu.Unlock()
	}
	rec := &recorder{notify: func(context.Context, string, map[string]any) error {
		if !active.Load() {
			return ErrNotRunning
		}
		say("notify")
		return nil
	}}
	sub := durableSubscriber("example/kb", "example", []string{"kb.changed"}, rec).WithActivate(func(context.Context) error {
		say("activate")
		active.Store(true)
		return nil
	})
	bus := New(store)
	if err := bus.Subscribe(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	bus.Publish("kb.changed", map[string]any{"n": 1})
	waitFor(t, "the delivery after activation", func() bool { return delivered(t, store, "example/kb") == 1 })
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(order, []string{"activate", "notify"}) {
		t.Fatalf("order = %v, want activation before delivery", order)
	}
}

// An offset older than the retained events is an explicit gap: the subscriber
// is told event.gap with the missing range, then receives what is retained.
func TestExpiredOffsetReturnsExplicitGap(t *testing.T) {
	store := NewMemoryStore()
	state := Subscription{
		id: "example/kb", extension: "example", topics: []string{"kb.changed"}, durable: true,
		nextSeq: 6, delivered: 0, floor: 3,
		pending: []Record{
			{seq: 4, topic: "kb.changed", payload: json.RawMessage(`{"n":4}`)},
			{seq: 5, topic: "kb.changed", payload: json.RawMessage(`{"n":5}`)},
		},
	}
	if err := store.Save(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	bus := New(store)
	err := bus.Subscribe(t.Context(), durableSubscriber("example/kb", "example", []string{"kb.changed"}, rec))
	defer bus.Close()
	if !errors.Is(err, ErrGap) {
		t.Fatalf("Subscribe() error = %v, want ErrGap", err)
	}
	var gap *GapError
	if !errors.As(err, &gap) || gap.From() != 1 || gap.To() != 3 {
		t.Fatalf("gap = %+v, want 1..3", gap)
	}

	waitFor(t, "the gap and the retained events", func() bool { return rec.count() == 3 })
	events := rec.snapshot()
	if events[0].event != "event.gap" || events[0].params["from"] != 1 || events[0].params["to"] != 3 {
		t.Fatalf("the gap signal = %+v", events[0])
	}
	if int(events[1].params["n"].(float64)) != 4 || int(events[2].params["n"].(float64)) != 5 {
		t.Fatalf("the retained events = %+v, %+v", events[1], events[2])
	}
}

// A subscription without the explicit durable opt-in keeps the live wire and
// writes nothing at all.
func TestDisabledSubscriptionHasNoPersistentWrite(t *testing.T) {
	store := NewMemoryStore()
	rec := &recorder{}
	bus := New(store)
	if err := bus.Subscribe(t.Context(), NewSubscriber("example/kb", "example", []string{"kb.changed"}, rec.record)); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	for i := 0; i < 10; i++ {
		bus.Publish("kb.changed", map[string]any{"n": i})
	}
	if got := store.writeCount(); got != 0 {
		t.Fatalf("a live-only subscription wrote %d times", got)
	}
	if states, _ := store.Load(t.Context()); len(states) != 0 {
		t.Fatalf("a live-only subscription kept state: %v", states)
	}
	if rec.count() != 10 {
		t.Fatalf("the live subscriber saw %d events, want 10", rec.count())
	}

	// A bus with no durable subscriber at all writes nothing either.
	empty := New(store)
	defer empty.Close()
	empty.Publish("kb.changed", map[string]any{"n": 11})
	if got := store.writeCount(); got != 0 {
		t.Fatalf("a bus without durable subscriptions wrote %d times", got)
	}
}

// The live wire is unchanged: the event name is "event."+topic and the
// payload is the one the publisher passed.
func TestLegacyLiveEventWireUnchanged(t *testing.T) {
	store := NewMemoryStore()
	rec := &recorder{}
	bus := New(store)
	if err := bus.Subscribe(t.Context(), NewSubscriber("example/kb", "example", []string{"kb.changed"}, rec.record)); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	payload := map[string]any{"kind": "people", "id": "example-person", "what": "metadata"}
	bus.Publish("kb.changed", payload)
	events := rec.snapshot()
	if len(events) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(events))
	}
	if events[0].event != "event.kb.changed" {
		t.Fatalf("event name = %q, want event.kb.changed", events[0].event)
	}
	if !reflect.DeepEqual(events[0].params, payload) {
		t.Fatalf("payload = %v, want %v", events[0].params, payload)
	}

	// A topic that is not the host's is not delivered.
	bus.Publish("example.custom", map[string]any{"n": 1})
	if rec.count() != 1 {
		t.Fatalf("an unknown topic was delivered: %v", rec.snapshot())
	}
	if got := store.writeCount(); got != 0 {
		t.Fatalf("the live wire wrote %d times", got)
	}
}

// Each subscriber has its own offset; one subscriber's progress never moves
// another's.
func TestDeliveryOffsetsBelongToEachSubscriber(t *testing.T) {
	store := NewMemoryStore()
	one, two := &recorder{}, &recorder{}
	bus := New(store)
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/one", "example", []string{"kb.changed"}, one)); err != nil {
		t.Fatal(err)
	}
	if err := bus.Subscribe(t.Context(), durableSubscriber("example/two", "example", []string{"kb.changed"}, two)); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	bus.Publish("kb.changed", map[string]any{"n": 1})
	bus.Publish("kb.changed", map[string]any{"n": 2})
	waitFor(t, "both subscribers", func() bool { return one.count() == 2 && two.count() == 2 })
	first, _ := store.state("example/one")
	second, _ := store.state("example/two")
	if first.delivered != 2 || second.delivered != 2 || first.nextSeq != 3 || second.nextSeq != 3 {
		t.Fatalf("offsets = %+v and %+v", first, second)
	}
	if first.id == second.id {
		t.Fatal("two subscriptions share one state")
	}
}
