package extmgr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/eventbus"
)

// Durable event subscriptions (docs/extensions/hostmodule/eventbus.md).
//
// The live event wire stays the one emit sends: a running subscriber is told
// "event.<topic>" exactly as before. A subscription opts in to durability on
// its own, with its own delivery offset; only then does the manager record its
// events, and only while no durable subscription exists does emit write
// nothing and behave exactly as it did. A subscription belongs to one
// extension's one events contribution, never to an extension-wide cursor.
//
// This file is the manager's seam. The opt-in is explicit through
// enableDurableEventSubscription; the schema and the docs describe the same
// shape for the API that turns it on.

// durableEventBusKey is the setting the durable subscriptions and their
// offsets are kept under.
const durableEventBusKey = "extension_eventbus"

// durableEvents is the manager's durable side, made on first use.
type durableEvents struct {
	ps    *extensions
	mu    sync.Mutex
	bus   *eventbus.Bus
	store *eventbus.SettingsStore
	// topics is each registered subscription's topics, by subscription ID.
	topics     map[string]map[string]bool
	subscribed map[string]bool
	loaded     bool
	// active is set while at least one durable subscription is registered, so
	// the live emit takes no lock when nobody opted in.
	active atomic.Bool
}

// durableEventsByExtensions is the side table from a manager's extensions to
// its durable side. It keeps the opt-in out of the extensions struct, so the
// live path costs one map lookup and no lock when nobody opted in.
var durableEventsByExtensions sync.Map // *extensions → *durableEvents

// durableEventsOf returns the durable side of ps, making it on first use.
func (ps *extensions) durableEventsOf() *durableEvents {
	d := &durableEvents{ps: ps, topics: map[string]map[string]bool{}, subscribed: map[string]bool{}}
	actual, _ := durableEventsByExtensions.LoadOrStore(ps, d)
	return actual.(*durableEvents)
}

// durableCovers says whether a durable subscription of extension id covers
// topic. The live emit skips such a subscriber: the durable bus delivers it
// once, with its own offset, rather than twice.
func (ps *extensions) durableCovers(id, topic string) bool {
	value, ok := durableEventsByExtensions.Load(ps)
	if !ok {
		return false
	}
	d := value.(*durableEvents)
	if !d.active.Load() {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for subID, topics := range d.topics {
		if topics[topic] && strings.HasPrefix(subID, id+"/") {
			return true
		}
	}
	return false
}

// publishDurable hands topic to the durable side. With no durable
// subscription it returns without a write; the first call reads the setting
// once, so a subscription enabled before a restart resumes its offsets.
func (ps *extensions) publishDurable(topic string, payload map[string]any) {
	if ps == nil {
		return
	}
	d := ps.durableEventsOf()
	d.ensure(ps.ctx)
	d.mu.Lock()
	bus := d.bus
	d.mu.Unlock()
	if bus != nil {
		bus.Publish(topic, payload)
	}
}

// ensure loads the durable subscriptions once. No state means no bus, so a
// manager that never opted in keeps writing nothing.
func (d *durableEvents) ensure(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if d.loaded {
		d.mu.Unlock()
		return
	}
	d.loaded = true
	store := d.storeFor()
	d.mu.Unlock()
	if store == nil {
		return
	}
	states, err := store.Load(ctx)
	if err != nil {
		d.ps.logf("extensions: durable event subscriptions were not read: %v", err)
		return
	}
	if len(states) == 0 {
		return
	}
	bus, err := d.busFor()
	if err != nil {
		d.ps.logf("extensions: durable event subscriptions did not start: %v", err)
		return
	}
	for _, state := range states {
		extID, contributionID, ok := splitDurableID(state.ID())
		if !ok {
			continue
		}
		if err := d.subscribe(ctx, bus, extID, contributionID, state.Topics()); err != nil {
			d.ps.logf("extensions: durable subscription %s did not resume: %v", state.ID(), err)
		}
	}
}

// storeFor returns the settings-backed store, or nil when the manager has no
// setting store (tests, a manager without a database).
func (d *durableEvents) storeFor() *eventbus.SettingsStore {
	if d.store != nil {
		return d.store
	}
	if d.ps.h == nil || d.ps.h.store == nil {
		return nil
	}
	d.store = eventbus.NewSettingsStore(d.ps.h.store, durableEventBusKey)
	return d.store
}

func (d *durableEvents) busFor() (*eventbus.Bus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bus != nil {
		return d.bus, nil
	}
	store := d.store
	if store == nil {
		return nil, fmt.Errorf("%w: no store", eventbus.ErrNoStore)
	}
	d.bus = eventbus.New(store, eventbus.WithLogf(d.ps.logf))
	return d.bus, nil
}

// subscribe registers one durable subscription with the manager's checks: the
// extension and contribution are enabled, the topics are the contribution's
// own, and every delivery rechecks the grant.
func (d *durableEvents) subscribe(ctx context.Context, bus *eventbus.Bus, extID, contributionID string, topics []string) error {
	id := extID + "/" + contributionID
	d.mu.Lock()
	if d.subscribed[id] {
		d.mu.Unlock()
		return nil
	}
	d.subscribed[id] = true
	if d.topics[id] == nil {
		d.topics[id] = map[string]bool{}
	}
	for _, topic := range topics {
		d.topics[id][topic] = true
	}
	d.active.Store(true)
	d.mu.Unlock()

	sub := eventbus.NewSubscriber(id, extID, topics, func(_ context.Context, event string, params map[string]any) error {
		hp := d.ps.get(extID)
		if hp == nil || hp.proc == nil {
			return eventbus.ErrNotRunning
		}
		return hp.proc.Notify(event, params)
	}).WithDurable().
		WithGuard(func(topic string) error {
			return d.ps.durableGuard(extID, contributionID, topic)
		}).
		WithGeneration(func() uint64 { return d.ps.durableGeneration(extID) }).
		WithActivate(func(ctx context.Context) error {
			return d.ps.durableActivate(ctx, extID, contributionID)
		})
	if err := bus.Subscribe(ctx, sub); err != nil && !errors.Is(err, eventbus.ErrGap) {
		d.mu.Lock()
		delete(d.subscribed, id)
		delete(d.topics, id)
		d.active.Store(len(d.topics) > 0)
		d.mu.Unlock()
		return err
	}
	return nil
}

// enableDurableEventSubscription is the explicit opt-in: one events
// contribution of one extension, with exactly the topics it subscribes to.
// Nothing is recorded for it before this call.
func (ps *extensions) enableDurableEventSubscription(ctx context.Context, extensionID, contributionID string, topics []string) error {
	if ps == nil || ps.reg == nil {
		return eventbus.ErrInvalidSubscription
	}
	topics, err := ps.durableTopics(extensionID, contributionID, topics)
	if err != nil {
		return err
	}
	d := ps.durableEventsOf()
	d.ensure(ctx)
	bus, err := d.busFor()
	if err != nil {
		return err
	}
	return d.subscribe(ctx, bus, extensionID, contributionID, topics)
}

// durableTopics resolves the opt-in's topics: empty means the contribution's
// whole subscribe list; otherwise each must be one of them.
func (ps *extensions) durableTopics(extID, contributionID string, topics []string) ([]string, error) {
	p := ps.reg.GetExact(extID)
	if p == nil || !p.Record.Enabled || p.Problem != "" {
		return nil, eventbus.ErrRevoked
	}
	for _, item := range p.Manifest.Events() {
		if item.ID != contributionID {
			continue
		}
		if len(topics) == 0 {
			return append([]string(nil), item.Subscribe...), nil
		}
		for _, topic := range topics {
			if !eventbus.IsHostTopic(topic) || !slices.Contains(item.Subscribe, topic) {
				return nil, fmt.Errorf("%w: %s does not subscribe to %q", eventbus.ErrInvalidSubscription, contributionID, topic)
			}
		}
		return append([]string(nil), topics...), nil
	}
	return nil, eventbus.ErrRevoked
}

// durableContribution checks that contributionID is one of the extension's
// enabled events contributions and that topics are exactly among the ones it
// subscribes to. A durable subscription cannot widen what the manifest asked
// the user to agree to.
func (ps *extensions) durableContribution(extID, contributionID string, topics []string) error {
	p := ps.reg.GetExact(extID)
	if p == nil || !p.Record.Enabled || p.Problem != "" {
		return eventbus.ErrRevoked
	}
	for _, item := range p.Manifest.Events() {
		if item.ID != contributionID {
			continue
		}
		for _, topic := range topics {
			if !eventbus.IsHostTopic(topic) || !slices.Contains(item.Subscribe, topic) {
				return fmt.Errorf("%w: %s does not subscribe to %q", eventbus.ErrInvalidSubscription, contributionID, topic)
			}
		}
		return nil
	}
	return eventbus.ErrRevoked
}

// durableGuard is checked before every delivery: the extension, its
// contribution and the topic's scope must still be granted.
func (ps *extensions) durableGuard(extID, contributionID, topic string) error {
	if ps == nil || ps.reg == nil {
		return eventbus.ErrRevoked
	}
	p := ps.reg.GetExact(extID)
	if p == nil || !p.Record.Enabled || p.Problem != "" {
		return eventbus.ErrRevoked
	}
	if !slices.ContainsFunc(p.Manifest.Events(), func(item extension.EventsItem) bool {
		return item.ID == contributionID && slices.Contains(item.Subscribe, topic)
	}) {
		return eventbus.ErrRevoked
	}
	if !slices.Contains(ps.eventSubscribers(topic), extID) {
		return eventbus.ErrRevoked
	}
	return nil
}

// durableGeneration is the generation of the process the event is for; 0
// while nothing runs, so activation can bring it up.
func (ps *extensions) durableGeneration(extID string) uint64 {
	hp := ps.get(extID)
	if hp == nil || hp.proc == nil {
		return 0
	}
	return hp.proc.Generation()
}

// durableActivate starts an idle extension for its event. It never starts one
// that is disabled, incompatible or not set up.
func (ps *extensions) durableActivate(ctx context.Context, extID, contributionID string) error {
	if err := ps.durableContribution(extID, contributionID, nil); err != nil {
		return err
	}
	p := ps.reg.GetExact(extID)
	if p == nil {
		return eventbus.ErrRevoked
	}
	if len(ps.reg.Missing(ctx, p)) > 0 {
		return eventbus.ErrNotRunning
	}
	hp := ps.get(extID)
	if hp == nil || hp.proc == nil {
		ps.apply(ctx, extID)
		hp = ps.get(extID)
	}
	if hp == nil || hp.proc == nil {
		return eventbus.ErrNotRunning
	}
	return hp.proc.Wait(ctx)
}

// splitDurableID splits "<extension>/<contribution>".
func splitDurableID(id string) (extensionID, contributionID string, ok bool) {
	i := strings.LastIndex(id, "/")
	if i <= 0 || i == len(id)-1 {
		return "", "", false
	}
	return id[:i], id[i+1:], true
}
