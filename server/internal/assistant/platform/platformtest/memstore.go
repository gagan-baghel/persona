// Package platformtest is test support for the assistant's components: an in-memory platform.Store and a fake
// platform.Base, so a component's tests run without a hub, a database or the assistant's Service.
//
//persona:layer testkit
package platformtest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
)

// ErrNoPlans is what MemStore's task plan and feed methods fail with: like a hub without a database, it keeps neither.
var ErrNoPlans = errors.New("platformtest: no task_plans or assistant_feed here")

// MemStore keeps settings as JSON, like Postgres does; it has no task plans or feed. Its zero value is empty and ready.
// It also answers the narrow store interfaces the assistant asserts for settings (SettingsPrefix, PutSettings,
// UpdateSetting, TakeSetting).
type MemStore struct {
	mu        sync.Mutex
	vals      map[string][]byte
	revisions map[string]int64
	puts      int
	// failSetting fails every read; failPut every write (nothing is written then); failKeys the reads of one key.
	failSetting, failPut error
	failKeys             map[string]error
	routing              []db.ModelRoutingRow
	placements           map[string]db.PlacementRow
}

var _ platform.Store = (*MemStore)(nil)

// Raw is a copy of key's stored JSON; false when it was never written.
func (m *MemStore) Raw(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.vals[key]
	return slices.Clone(raw), ok
}

// SetRaw stores raw as key's JSON as it is (seeding corrupt JSON too), without counting a write.
func (m *MemStore) SetRaw(key string, raw []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setLocked(key, slices.Clone(raw))
}

// Every replacement advances the row revision, including writes outside a checked batch.
func (m *MemStore) setLocked(key string, raw []byte) {
	if m.vals == nil {
		m.vals = map[string][]byte{}
		m.revisions = map[string]int64{}
	}
	m.vals[key] = raw
	m.revisions[key]++
}

// RawPrefix is a copy of every setting stored under prefix ("": all of them), raw, whatever FailSettings and FailKey
// make reads fail with; never nil.
func (m *MemStore) RawPrefix(prefix string) map[string][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]byte{}
	for key, raw := range m.vals {
		if strings.HasPrefix(key, prefix) {
			out[key] = slices.Clone(raw)
		}
	}
	return out
}

// Puts is how many settings were written.
func (m *MemStore) Puts() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.puts
}

// PutsAndRaw are Puts and Raw(key) read together, so a write between the two is never half seen; raw is nil when key
// was never written.
func (m *MemStore) PutsAndRaw(key string) (puts int, raw []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.puts, slices.Clone(m.vals[key])
}

// Failures are what reading and writing settings fail with now (FailSettings, FailPuts; nil while they work), for a
// store that wraps MemStore and keeps tables of its own to fail alike.
func (m *MemStore) Failures() (read, write error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failSetting, m.failPut
}

// Stall blocks every read and write of the store until resume is called, as a database stuck behind a lock would.
func (m *MemStore) Stall() (resume func()) {
	m.mu.Lock()
	return sync.OnceFunc(m.mu.Unlock)
}

// FailSettings makes reading every setting fail with err from now on; nil reads them again.
func (m *MemStore) FailSettings(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failSetting = err
}

// FailPuts makes writing settings fail with err from now on, writing nothing; nil writes again.
func (m *MemStore) FailPuts(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// FailKey makes reading key fail with err from now on, the other keys still reading; nil reads it again.
func (m *MemStore) FailKey(key string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failKeys == nil {
		m.failKeys = map[string]error{}
	}
	if err == nil {
		delete(m.failKeys, key)
	} else {
		m.failKeys[key] = err
	}
}

// ModelRoutings are the model_routing rows written so far.
func (m *MemStore) ModelRoutings() []db.ModelRoutingRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.routing)
}

// SetModelRoutings replaces the model_routing rows written so far with rows (nil: none), seeding or clearing them.
func (m *MemStore) SetModelRoutings(rows []db.ModelRoutingRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routing = slices.Clone(rows)
}

// Placement is the placement row written for id; false when none was.
func (m *MemStore) Placement(id string) (db.PlacementRow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.placements[id]
	row.Decision = slices.Clone(row.Decision)
	return row, ok
}

// Placements are the placement rows written, by id.
func (m *MemStore) Placements() []db.PlacementRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]db.PlacementRow, 0, len(m.placements))
	for _, id := range slices.Sorted(maps.Keys(m.placements)) {
		row := m.placements[id]
		row.Decision = slices.Clone(row.Decision)
		rows = append(rows, row)
	}
	return rows
}

func (m *MemStore) Setting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := cmp.Or(m.failSetting, m.failKeys[key]); err != nil {
		return false, err
	}
	b, ok := m.vals[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, out)
}

func (m *MemStore) PutSetting(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return m.failPut
	}
	m.setLocked(key, b)
	m.puts++
	return nil
}

// SettingsPrefix is every setting under prefix, raw.
func (m *MemStore) SettingsPrefix(_ context.Context, prefix string) (map[string]json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSetting != nil {
		return nil, m.failSetting
	}
	values := map[string]json.RawMessage{}
	for key, raw := range m.vals {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if err := m.failKeys[key]; err != nil {
			return nil, err
		}
		values[key] = slices.Clone(raw)
	}
	return values, nil
}

// CompareSetting replaces key's JSON when the revision stored in it equals revision (0 when the document has none or
// is absent), the rule db.CompareSetting applies; false when another writer got there first.
func (m *MemStore) CompareSetting(_ context.Context, key string, revision int64, v any) (bool, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return false, m.failPut
	}
	var current struct {
		Revision int64 `json:"revision"`
	}
	if stored, ok := m.vals[key]; ok {
		_ = json.Unmarshal(stored, &current)
	}
	if current.Revision != revision {
		return false, nil
	}
	m.setLocked(key, b)
	m.puts++
	return true, nil
}

// SettingsWithRevisions reads the requested values and their row revisions under one lock.
func (m *MemStore) SettingsWithRevisions(ctx context.Context, out map[string]any) (map[string]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	revs := make(map[string]int64, len(out))
	for key, dst := range out {
		if err := cmp.Or(ctx.Err(), m.failSetting, m.failKeys[key]); err != nil {
			return nil, err
		}
		if raw, ok := m.vals[key]; ok {
			if err := json.Unmarshal(raw, dst); err != nil {
				return nil, err
			}
		}
		revs[key] = m.revisions[key]
	}
	return revs, nil
}

// PutSettings writes every value or, when one does not marshal or writes fail, none.
func (m *MemStore) PutSettings(ctx context.Context, values map[string]any) error {
	_, _, err := m.CompareSettingsRevisions(ctx, nil, values)
	return err
}

// CompareSettingsRevisions applies a batch only if every expected row revision still matches.
func (m *MemStore) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	encoded := make(map[string][]byte, len(values))
	for key, value := range values {
		b, err := json.Marshal(value)
		if err != nil {
			return nil, false, err
		}
		encoded[key] = b
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := cmp.Or(ctx.Err(), m.failPut); err != nil {
		return nil, false, err
	}
	revs := make(map[string]int64, len(values))
	for key, want := range expected {
		if want >= 0 && m.revisions[key] != want {
			return nil, false, nil
		}
		revs[key] = m.revisions[key]
	}
	for key, raw := range encoded {
		m.setLocked(key, raw)
		revs[key] = m.revisions[key]
	}
	m.puts += len(encoded)
	return revs, true, nil
}

// UpdateSetting replaces key's JSON with what edit makes of it, under the store's lock; edit returning nil leaves it.
func (m *MemStore) UpdateSetting(ctx context.Context, key string, edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := cmp.Or(ctx.Err(), m.failSetting, m.failKeys[key]); err != nil {
		return nil, err
	}
	current := m.vals[key]
	next, err := edit(slices.Clone(current))
	if err != nil || next == nil {
		return slices.Clone(current), err
	}
	if m.failPut != nil {
		return nil, m.failPut
	}
	m.setLocked(key, slices.Clone(next))
	m.puts++
	return next, nil
}

// TakeSetting reads key into out and deletes it; false when it was never written.
func (m *MemStore) TakeSetting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return false, m.failPut
	}
	raw, ok := m.vals[key]
	if !ok {
		return false, nil
	}
	delete(m.vals, key)
	delete(m.revisions, key)
	return true, json.Unmarshal(raw, out)
}

// PutPlacement keeps the row, and its decision as the setting placement.<id>, as the database does.
func (m *MemStore) PutPlacement(ctx context.Context, p db.PlacementRow) error {
	if err := m.PutSetting(ctx, "placement."+p.ID, p.Decision); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.placements == nil {
		m.placements = map[string]db.PlacementRow{}
	}
	p.Decision = slices.Clone(p.Decision)
	m.placements[p.ID] = p
	return nil
}

func (m *MemStore) PutModelRouting(_ context.Context, r db.ModelRoutingRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routing = append(m.routing, r)
	return nil
}

func (m *MemStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error { return ErrNoPlans }
func (m *MemStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, ErrNoPlans
}
func (m *MemStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, ErrNoPlans
}
func (m *MemStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) { return nil, nil }
func (m *MemStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, ErrNoPlans
}
func (m *MemStore) AppendFeed(context.Context, db.FeedRow) error { return ErrNoPlans }
func (m *MemStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, ErrNoPlans
}
func (m *MemStore) FeedItem(context.Context, string) (*db.FeedRow, error) { return nil, ErrNoPlans }
func (m *MemStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, ErrNoPlans
}
func (m *MemStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, ErrNoPlans
}
