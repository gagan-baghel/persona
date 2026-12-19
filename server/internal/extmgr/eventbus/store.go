package eventbus

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
)

// Record is one event recorded for a durable subscriber. seq is that
// subscriber's delivery sequence, starting at 1.
type Record struct {
	seq     uint64
	topic   string
	payload json.RawMessage
	at      time.Time
}

type recordJSON struct {
	Seq     uint64          `json:"seq"`
	Topic   string          `json:"topic"`
	Payload json.RawMessage `json:"payload"`
	At      time.Time       `json:"at"`
}

// MarshalJSON keeps the retained shape explicit without exported fields.
func (r Record) MarshalJSON() ([]byte, error) {
	return json.Marshal(recordJSON{Seq: r.seq, Topic: r.topic, Payload: r.payload, At: r.at})
}

// UnmarshalJSON reads the retained shape.
func (r *Record) UnmarshalJSON(raw []byte) error {
	var v recordJSON
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*r = Record{seq: v.Seq, topic: v.Topic, payload: v.Payload, at: v.At}
	return nil
}

// Subscription is one durable subscription's retained state: its own next
// sequence, its own delivery offset (delivered), the oldest sequence still
// retained (floor) and the events not delivered yet.
type Subscription struct {
	id        string
	extension string
	topics    []string
	durable   bool
	nextSeq   uint64
	delivered uint64
	floor     uint64
	pending   []Record
}

// ID is the subscription's identifier, "<extension>/<contribution>".
func (s Subscription) ID() string { return s.id }

// Extension is the extension the subscription belongs to.
func (s Subscription) Extension() string { return s.extension }

// Topics are the topics the subscription asked for.
func (s Subscription) Topics() []string { return append([]string(nil), s.topics...) }

type subscriptionJSON struct {
	ID        string   `json:"id"`
	Extension string   `json:"extension"`
	Topics    []string `json:"topics"`
	Durable   bool     `json:"durable"`
	NextSeq   uint64   `json:"next_seq"`
	Delivered uint64   `json:"delivered"`
	Floor     uint64   `json:"floor"`
	Pending   []Record `json:"pending,omitempty"`
}

// MarshalJSON keeps the retained shape explicit without exported fields.
func (s Subscription) MarshalJSON() ([]byte, error) {
	return json.Marshal(subscriptionJSON{
		ID: s.id, Extension: s.extension, Topics: s.topics, Durable: s.durable,
		NextSeq: s.nextSeq, Delivered: s.delivered, Floor: s.floor, Pending: s.pending,
	})
}

// UnmarshalJSON reads the retained shape.
func (s *Subscription) UnmarshalJSON(raw []byte) error {
	var v subscriptionJSON
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*s = Subscription{
		id: v.ID, extension: v.Extension, topics: v.Topics, durable: v.Durable,
		nextSeq: v.NextSeq, delivered: v.Delivered, floor: v.Floor, pending: v.Pending,
	}
	return nil
}

// Store keeps durable subscriptions. Load returns every subscription's state;
// Save replaces one by ID; Delete forgets one. A store is called only for
// durable subscriptions, so a bus without one writes nothing.
type Store interface {
	Load(ctx context.Context) ([]Subscription, error)
	Save(ctx context.Context, s Subscription) error
	Delete(ctx context.Context, id string) error
}

// MemoryStore is an in-memory Store for tests and for a hub that does not
// persist durable subscriptions. writes counts Save calls, so a test can
// prove that a disabled subscription wrote nothing.
type MemoryStore struct {
	mu     sync.Mutex
	states map[string]Subscription
	writes atomic.Int64
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{states: map[string]Subscription{}}
}

// Load returns every subscription's state.
func (m *MemoryStore) Load(context.Context) ([]Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Subscription, 0, len(m.states))
	for _, s := range m.states {
		out = append(out, cloneSubscription(s))
	}
	return out, nil
}

// Save replaces the state of s.id.
func (m *MemoryStore) Save(_ context.Context, s Subscription) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.states == nil {
		m.states = map[string]Subscription{}
	}
	m.states[s.id] = cloneSubscription(s)
	m.writes.Add(1)
	return nil
}

// Delete forgets a subscription.
func (m *MemoryStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.states, id)
	return nil
}

func (m *MemoryStore) writeCount() int64 { return m.writes.Load() }

func (m *MemoryStore) state(id string) (Subscription, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[id]
	return cloneSubscription(s), ok
}

func cloneSubscription(s Subscription) Subscription {
	s.topics = append([]string(nil), s.topics...)
	s.pending = cloneRecords(s.pending)
	return s
}

// Settings is the hub's setting store, as the extension manager sees it.
type Settings interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// SettingsStore keeps every durable subscription under one setting key as a
// JSON array. It is the manager's adapter: reads happen only when durable
// state is asked for, and Save is called only for durable subscriptions.
type SettingsStore struct {
	settings Settings
	key      string
	mu       sync.Mutex
}

// NewSettingsStore returns a store over settings, kept under key (empty uses
// DefaultSettingsKey).
func NewSettingsStore(settings Settings, key string) *SettingsStore {
	return &SettingsStore{settings: settings, key: key}
}

// DefaultSettingsKey is where SettingsStore keeps its state when key is empty.
const DefaultSettingsKey = "extension_eventbus"

// Load reads the setting; absent state is empty, not an error.
func (s *SettingsStore) Load(ctx context.Context) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(ctx)
}

func (s *SettingsStore) loadLocked(ctx context.Context) ([]Subscription, error) {
	var all []Subscription
	ok, err := s.settings.Setting(ctx, s.settingKey(), &all)
	if err != nil || !ok {
		return nil, err
	}
	return all, nil
}

// Save replaces one subscription in the setting.
func (s *SettingsStore) Save(ctx context.Context, sub Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadLocked(ctx)
	if err != nil {
		return err
	}
	replaced := false
	for i, old := range all {
		if old.id == sub.id {
			all[i], replaced = sub, true
			break
		}
	}
	if !replaced {
		all = append(all, sub)
	}
	return s.settings.PutSetting(ctx, s.settingKey(), all)
}

// Delete forgets one subscription in the setting.
func (s *SettingsStore) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadLocked(ctx)
	if err != nil {
		return err
	}
	kept := all[:0]
	for _, old := range all {
		if old.id != id {
			kept = append(kept, old)
		}
	}
	return s.settings.PutSetting(ctx, s.settingKey(), kept)
}

func (s *SettingsStore) settingKey() string {
	if s.key == "" {
		return DefaultSettingsKey
	}
	return s.key
}
