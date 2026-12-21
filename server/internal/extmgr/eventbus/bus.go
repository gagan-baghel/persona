// Package eventbus delivers the host's extension events, optionally durably.
//
// A durable subscription is opt-in per subscription. With none enabled the bus
// keeps the live event wire exactly as it was and writes nothing. With one
// enabled, the bus records each matching event for that subscriber before it
// returns from Publish, delivers it in order from that subscriber's own
// delivery offset, and replays what was not delivered after a restart. The
// offset belongs to one subscription; it is never a cursor shared by an
// extension or by several subscribers.
//
// A slow subscriber gets a bounded queue and loses its oldest waiting events,
// which it is told about with an explicit event.gap. A revoked permission, a
// disabled extension or a replaced process generation stops delivery instead
// of continuing with stale authority.
//
//persona:layer application
package eventbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNoStore means a durable subscription was asked for without a store.
	ErrNoStore = errors.New("eventbus: durable subscription needs a store")
	// ErrInvalidSubscription means a subscription is incomplete or malformed.
	ErrInvalidSubscription = errors.New("eventbus: invalid subscription")
	// ErrClosed means the bus no longer accepts subscriptions or events.
	ErrClosed = errors.New("eventbus: bus closed")
	// ErrGap means the subscriber's delivery offset is older than what the bus
	// still retains; the subscriber is told with event.gap and continues from
	// the oldest retained event.
	ErrGap = errors.New("eventbus: durable delivery offset expired")
	// ErrRevoked means the subscription may no longer be delivered to.
	ErrRevoked = errors.New("eventbus: subscription revoked")
	// ErrStaleGeneration means the subscriber's process generation changed.
	ErrStaleGeneration = errors.New("eventbus: subscriber generation changed")
	// ErrNotRunning means the subscriber's process is not running now.
	ErrNotRunning = errors.New("eventbus: subscriber is not running")
)

// GapError is the explicit signal that events were not retained for a
// subscriber. From and To are delivery sequence numbers, both inclusive.
type GapError struct {
	from, to       uint64
	topics         []string
	retainedTopics []string // former subscription on restart, never sent on the wire
}

// From is the first sequence number that is no longer retained.
func (e *GapError) From() uint64 { return e.from }

// To is the last sequence number that is no longer retained.
func (e *GapError) To() uint64 { return e.to }

// Topics names the dropped events' topics, when known.
func (e *GapError) Topics() []string { return append([]string(nil), e.topics...) }

func (e *GapError) Error() string {
	return fmt.Sprintf("%v: %d..%d are no longer retained", ErrGap, e.from, e.to)
}

// Unwrap makes errors.Is(err, ErrGap) true for a gap signal.
func (e *GapError) Unwrap() error { return ErrGap }

// NotifyFunc delivers one event to a subscriber, named as the extension wire
// names it ("event."+topic for an event, "event.gap" for a gap).
type NotifyFunc func(ctx context.Context, event string, params map[string]any) error

// GuardFunc says whether delivery to the subscriber is allowed now. A
// non-nil error stops delivery and drops the waiting event; the guard is the
// caller's check of the extension's enabled state, contribution switch and
// granted scopes.
type GuardFunc func(topic string) error

// ActivateFunc starts an idle subscriber so the event can be delivered.
type ActivateFunc func(ctx context.Context) error

// GenerationFunc reports the subscriber's active process generation, 0 when
// it has none. A generation that differs from the one delivery began under
// stops delivery: the process it was meant for is gone.
type GenerationFunc func() uint64

// Subscriber is one subscription, made with NewSubscriber and its With
// methods. Durable is the explicit opt-in; false keeps the legacy live
// behavior and writes nothing.
type Subscriber struct {
	id         string
	extension  string
	topics     []string
	durable    bool
	queue      int
	guard      GuardFunc
	generation GenerationFunc
	activate   ActivateFunc
	notify     NotifyFunc
}

// NewSubscriber returns a live subscription for one extension's contribution.
// It writes nothing until WithDurable is called.
func NewSubscriber(id, extension string, topics []string, notify NotifyFunc) Subscriber {
	return Subscriber{id: id, extension: extension, topics: append([]string(nil), topics...), notify: notify}
}

// WithDurable is the explicit opt-in to durable delivery and recording.
func (s Subscriber) WithDurable() Subscriber { s.durable = true; return s }

// WithQueue bounds the events waiting for a slow subscriber; 0 uses
// DefaultQueue. When it is full the oldest waiting event is dropped.
func (s Subscriber) WithQueue(n int) Subscriber { s.queue = n; return s }

// WithGuard sets the check made before every delivery.
func (s Subscriber) WithGuard(f GuardFunc) Subscriber { s.guard = f; return s }

// WithGeneration sets the process generation delivery is fenced to.
func (s Subscriber) WithGeneration(f GenerationFunc) Subscriber { s.generation = f; return s }

// WithActivate sets how an idle subscriber is started for an event.
func (s Subscriber) WithActivate(f ActivateFunc) Subscriber { s.activate = f; return s }

// DefaultQueue is the number of events a durable subscriber may have waiting.
const DefaultQueue = 256

// retryDelay is how long a worker waits before retrying an event whose
// subscriber is not ready yet.
const retryDelay = 20 * time.Millisecond

// Option changes a bus before it is used.
type Option func(*Bus)

// WithLogf receives store and delivery problems. The bus never fails a
// publisher because a log line could not be written.
func WithLogf(logf func(string, ...any)) Option {
	return func(b *Bus) {
		if logf != nil {
			b.logf = logf
		}
	}
}

// Bus routes host events to its subscribers. Its zero value is not usable;
// call New.
type Bus struct {
	store Store
	logf  func(string, ...any)
	now   func() time.Time

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	subs   map[string]*subscription
	closed bool
}

// New returns a bus. A nil store disables durable subscriptions; live
// subscribers still work.
func New(store Store, opts ...Option) *Bus {
	ctx, cancel := context.WithCancel(context.Background())
	b := &Bus{store: store, now: time.Now, ctx: ctx, cancel: cancel, subs: map[string]*subscription{},
		logf: func(string, ...any) {}}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// subscription is one subscriber's queue and durable delivery offset.
type subscription struct {
	cfg      Subscriber
	capacity int

	mu        sync.Mutex
	pending   []Record
	nextSeq   uint64
	delivered uint64
	floor     uint64
	gap       *GapError
	gen       uint64
	closed    bool
	wake      chan struct{}
}

func (s *subscription) wants(topic string) bool {
	for _, t := range s.cfg.topics {
		if t == topic {
			return true
		}
	}
	return false
}

func (s *subscription) kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Subscribe registers one subscription. A durable subscription loads its
// retained state and starts from that subscriber's own delivery offset. When
// the offset is older than the retained events, Subscribe returns a *GapError
// (errors.Is(err, ErrGap)) and the subscriber still runs: it is first told
// with event.gap, then receives what is retained.
func (b *Bus) Subscribe(ctx context.Context, cfg Subscriber) error {
	if err := validate(cfg); err != nil {
		return err
	}
	if cfg.durable && b.store == nil {
		return ErrNoStore
	}
	capacity := cfg.queue
	if capacity <= 0 {
		capacity = DefaultQueue
	}
	s := &subscription{cfg: cfg, capacity: capacity, wake: make(chan struct{}, 1)}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	if _, exists := b.subs[cfg.id]; exists {
		b.mu.Unlock()
		return fmt.Errorf("%w: %q is already subscribed", ErrInvalidSubscription, cfg.id)
	}
	b.subs[cfg.id] = s
	b.mu.Unlock()

	var gapErr *GapError
	if cfg.durable {
		var retainedTopics []string
		states, err := b.store.Load(ctx)
		if err != nil {
			b.remove(cfg.id)
			return err
		}
		for _, state := range states {
			if state.id == cfg.id && state.extension == cfg.extension {
				s.restore(state)
				retainedTopics = state.topics
				break
			}
		}
		if s.nextSeq == 0 {
			s.nextSeq = 1
		}
		if s.delivered < s.floor {
			gapErr = &GapError{from: s.delivered + 1, to: s.floor, retainedTopics: retainedTopics}
			s.gap = gapErr
			s.delivered = s.floor
		}
		if err := b.save(s); err != nil {
			b.remove(cfg.id)
			return err
		}
	}

	if cfg.durable {
		b.wg.Add(1)
		go b.run(s)
		s.kick()
	}
	if gapErr != nil {
		return gapErr
	}
	return nil
}

func (b *Bus) remove(id string) {
	b.mu.Lock()
	delete(b.subs, id)
	b.mu.Unlock()
}

func (s *subscription) restore(state Subscription) {
	s.nextSeq = state.nextSeq
	s.delivered = state.delivered
	s.floor = state.floor
	s.pending = cloneRecords(state.pending)
	for _, r := range s.pending {
		if r.seq >= s.nextSeq {
			s.nextSeq = r.seq + 1
		}
	}
}

// Publish tells every matching subscriber about topic. A durable subscriber's
// event is recorded before Publish returns, so a restart replays it. Publish
// never waits for a subscriber to finish delivering.
func (b *Bus) Publish(topic string, payload map[string]any) {
	if !IsHostTopic(topic) {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	matched := make([]*subscription, 0, len(b.subs))
	for _, s := range b.subs {
		if s.wants(topic) {
			matched = append(matched, s)
		}
	}
	b.mu.Unlock()

	for _, s := range matched {
		if s.cfg.durable {
			b.enqueue(s, topic, payload)
		}
	}
	// The live wire stays synchronous, exactly as it was before durable
	// subscriptions existed: no queue, no write and the same event name.
	for _, s := range matched {
		if !s.cfg.durable {
			b.deliverLive(s, topic, payload)
		}
	}
}

func (b *Bus) enqueue(s *subscription, topic string, payload map[string]any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		b.logf("eventbus: %s: cannot record %s: %v", s.cfg.id, topic, err)
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	rec := Record{seq: s.nextSeq, topic: topic, payload: raw, at: b.now()}
	s.nextSeq++
	if len(s.pending) >= s.capacity {
		dropped := s.pending[0]
		s.pending = s.pending[1:]
		if dropped.seq > s.floor {
			s.floor = dropped.seq
		}
		if s.delivered < s.floor && s.gap == nil {
			s.gap = &GapError{from: s.delivered + 1, to: s.floor, topics: []string{dropped.topic}}
		}
	}
	s.pending = append(s.pending, rec)
	state := s.state()
	s.mu.Unlock()

	if err := b.store.Save(b.ctx, state); err != nil {
		b.logf("eventbus: %s: cannot persist %s: %v", s.cfg.id, topic, err)
	}
	s.kick()
}

func (b *Bus) deliverLive(s *subscription, topic string, payload map[string]any) {
	if err := b.guard(s, topic); err != nil {
		return
	}
	if err := s.cfg.notify(b.ctx, eventName(topic), payload); err != nil {
		b.logf("eventbus: %s: live %s: %v", s.cfg.id, topic, err)
	}
}

// run delivers one subscription's queue in order. It is the only goroutine
// that removes an event or advances the offset.
func (b *Bus) run(s *subscription) {
	defer b.wg.Done()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-s.wake:
		}
		for b.ctx.Err() == nil {
			rec, gap, ok := s.peek()
			if !ok {
				break
			}
			if gap != nil {
				if !b.deliverGap(s, gap) {
					return
				}
				continue
			}
			err := b.deliverDurable(s, []string{rec.topic}, func() error {
				return s.cfg.notify(b.ctx, eventName(rec.topic), decode(rec.payload))
			})
			if errors.Is(err, ErrRevoked) || errors.Is(err, ErrStaleGeneration) {
				s.drop(rec.seq)
				b.persist(s, "a dropped event")
				continue
			}
			if err != nil {
				if b.ctx.Err() != nil {
					return
				}
				select {
				case <-b.ctx.Done():
					return
				case <-time.After(retryDelay):
				}
				continue
			}
			s.ack(rec.seq)
			b.persist(s, "the delivery offset")
		}
	}
}

// Activation can block while a grant or the running process changes. Check
// both again before handing a waiting event to the process that woke up.
func (b *Bus) deliverDurable(s *subscription, topics []string, notify func() error) error {
	allowed := func() error {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if len(topics) == 0 {
			return ErrRevoked
		}
		for _, topic := range topics {
			if !s.wants(topic) {
				return ErrRevoked
			}
			if err := b.guard(s, topic); err != nil {
				return err
			}
		}
		return nil
	}
	attempt := func() error {
		if err := b.checkGeneration(s); err != nil {
			return err
		}
		return notify()
	}
	if err := allowed(); err != nil {
		return err
	}
	err := attempt()
	if err == nil || s.cfg.activate == nil || b.ctx.Err() != nil ||
		errors.Is(err, ErrRevoked) || errors.Is(err, ErrStaleGeneration) {
		return err
	}
	if err := allowed(); err != nil {
		return err
	}
	if err := s.cfg.activate(b.ctx); err != nil {
		return err
	}
	if err := allowed(); err != nil {
		return err
	}
	return attempt()
}

func (b *Bus) persist(s *subscription, what string) {
	if err := b.save(s); err != nil {
		b.logf("eventbus: %s: cannot persist %s: %v", s.cfg.id, what, err)
	}
}

func (b *Bus) deliverGap(s *subscription, gap *GapError) bool {
	params := map[string]any{"from": int(gap.from), "to": int(gap.to)}
	topics := gap.topics
	if len(topics) > 0 {
		params["topics"] = gap.Topics()
	} else {
		// A restored range lacks individual topic names. Check every topic
		// that could have contributed, including any since removed.
		topics = gap.retainedTopics
	}
	for {
		err := b.deliverDurable(s, topics, func() error {
			return s.cfg.notify(b.ctx, "event.gap", params)
		})
		if err == nil || errors.Is(err, ErrRevoked) || errors.Is(err, ErrStaleGeneration) {
			break
		}
		select {
		case <-b.ctx.Done():
			return false
		case <-time.After(retryDelay):
		}
	}
	s.ackGap(gap.to)
	b.persist(s, "the gap offset")
	return true
}

func (b *Bus) guard(s *subscription, topic string) error {
	if s.cfg.guard == nil {
		return nil
	}
	if err := s.cfg.guard(topic); err != nil {
		if errors.Is(err, ErrRevoked) || errors.Is(err, ErrStaleGeneration) {
			return err
		}
		return ErrRevoked
	}
	return nil
}

// checkGeneration fences delivery to the process generation it began under.
// A subscriber that was idle when delivery began (0) adopts the generation
// that activation brought up; a different nonzero generation is stale.
func (b *Bus) checkGeneration(s *subscription) error {
	if s.cfg.generation == nil {
		return nil
	}
	current := s.cfg.generation()
	if current == 0 {
		if s.cfg.activate != nil {
			return ErrNotRunning
		}
		return ErrStaleGeneration
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen == 0 {
		s.gen = current
		return nil
	}
	if s.gen != current {
		return ErrStaleGeneration
	}
	return nil
}

func (s *subscription) peek() (Record, *GapError, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gap != nil {
		return Record{}, s.gap, true
	}
	if len(s.pending) == 0 {
		return Record{}, nil, false
	}
	return s.pending[0], nil, true
}

// ack removes the delivered event and advances this subscriber's offset.
func (s *subscription) ack(seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) == 0 || s.pending[0].seq != seq {
		return
	}
	s.pending = s.pending[1:]
	if seq > s.delivered {
		s.delivered = seq
	}
}

// drop forgets an event the subscriber must not receive (revoked or stale),
// advancing the offset so a restart does not deliver it later.
func (s *subscription) drop(seq uint64) {
	s.ack(seq)
}

func (s *subscription) ackGap(to uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gap != nil && s.gap.to == to {
		s.gap = nil
	}
	if to > s.delivered {
		s.delivered = to
	}
	if to > s.floor {
		s.floor = to
	}
}

func (s *subscription) state() Subscription {
	topics := append([]string(nil), s.cfg.topics...)
	sort.Strings(topics)
	return Subscription{
		id: s.cfg.id, extension: s.cfg.extension, topics: topics, durable: s.cfg.durable,
		nextSeq: s.nextSeq, delivered: s.delivered, floor: s.floor, pending: cloneRecords(s.pending),
	}
}

// save records the subscriber's queue and offset. The caller must not hold
// s.mu.
func (b *Bus) save(s *subscription) error {
	s.mu.Lock()
	state := s.state()
	s.mu.Unlock()
	return b.store.Save(b.ctx, state)
}

// Close stops every worker. Events already recorded for durable subscribers
// stay in the store for the next bus.
func (b *Bus) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	subs := make([]*subscription, 0, len(b.subs))
	for _, s := range b.subs {
		subs = append(subs, s)
	}
	b.mu.Unlock()

	b.cancel()
	for _, s := range subs {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.kick()
	}
	b.wg.Wait()
}

// DurableSubscriptions is the number of durable subscriptions registered now.
func (b *Bus) DurableSubscriptions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, s := range b.subs {
		if s.cfg.durable {
			n++
		}
	}
	return n
}

func validate(cfg Subscriber) error {
	switch {
	case cfg.id == "" || len(cfg.id) > 128:
		return fmt.Errorf("%w: id", ErrInvalidSubscription)
	case cfg.extension == "" || len(cfg.extension) > 64:
		return fmt.Errorf("%w: extension", ErrInvalidSubscription)
	case len(cfg.topics) == 0:
		return fmt.Errorf("%w: no topics", ErrInvalidSubscription)
	case cfg.notify == nil:
		return fmt.Errorf("%w: no notifier", ErrInvalidSubscription)
	}
	for _, topic := range cfg.topics {
		if !IsHostTopic(topic) {
			return fmt.Errorf("%w: %q is not a host topic", ErrInvalidSubscription, topic)
		}
	}
	if strings.ContainsAny(cfg.id, " \t\r\n") {
		return fmt.Errorf("%w: id has whitespace", ErrInvalidSubscription)
	}
	return nil
}

func eventName(topic string) string { return "event." + topic }

func decode(raw json.RawMessage) map[string]any {
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return map[string]any{}
	}
	return out
}

func cloneRecords(in []Record) []Record {
	if len(in) == 0 {
		return nil
	}
	out := make([]Record, len(in))
	for i, r := range in {
		out[i] = Record{seq: r.seq, topic: r.topic, payload: append(json.RawMessage(nil), r.payload...), at: r.at}
	}
	return out
}
