package keptwatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type testItem struct {
	ID           int64     `json:"-"`
	From         string    `json:"from,omitempty"`
	Tool         string    `json:"tool,omitempty"`
	OnceID       string    `json:"once_id,omitempty"`
	Text         string    `json:"text,omitempty"`
	QueuedAt     time.Time `json:"queued_at,omitzero"`
	DeferredWake bool      `json:"deferred_wake,omitempty"`
	LookBy       time.Time `json:"look_by,omitzero"`
	LookByTold   bool      `json:"look_by_told,omitempty"`
}

type testSend struct {
	At    time.Time  `json:"at"`
	Text  string     `json:"text,omitempty"`
	Items []testItem `json:"items,omitempty"`
}

// memLaterStore implements LaterStore in memory with exact per-operation write telemetry.
type memLaterStore struct {
	mu       sync.Mutex
	nextID   int64
	items    map[int64]db.RelayLaterRow
	byLegacy map[string]int64
	sends    map[string]db.RelayLaterSendRow

	failLoad   error
	failAppend error
	failSend   error
	failSettle error
	failImport error
	failUpdate error
	failDelete error

	appendCalls int
	sendCalls   int
	settleCalls int
	importCalls int
	updateCalls int
	deleteCalls int

	lastWriteBytes  int
	totalWriteBytes int
	lastTouchedConv []string
}

func newMemLaterStore() *memLaterStore {
	return &memLaterStore{
		items:    map[int64]db.RelayLaterRow{},
		byLegacy: map[string]int64{},
		sends:    map[string]db.RelayLaterSendRow{},
	}
}

func (m *memLaterStore) LoadRelayLater(context.Context) ([]db.RelayLaterRow, []db.RelayLaterSendRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failLoad != nil {
		return nil, nil, m.failLoad
	}
	items := make([]db.RelayLaterRow, 0, len(m.items))
	for _, r := range m.items {
		r.Payload = slices.Clone(r.Payload)
		items = append(items, r)
	}
	slices.SortFunc(items, func(a, b db.RelayLaterRow) int {
		if a.ConversationID != b.ConversationID {
			return strings.Compare(a.ConversationID, b.ConversationID)
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	sends := make([]db.RelayLaterSendRow, 0, len(m.sends))
	for _, r := range m.sends {
		r.Payload = slices.Clone(r.Payload)
		sends = append(sends, r)
	}
	slices.SortFunc(sends, func(a, b db.RelayLaterSendRow) int {
		return strings.Compare(a.CarryKey, b.CarryKey)
	})
	return items, sends, nil
}

func (m *memLaterStore) AppendRelayLater(_ context.Context, row db.RelayLaterRow, evictIDs []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failAppend != nil {
		return 0, m.failAppend
	}
	for _, id := range evictIDs {
		if cur, ok := m.items[id]; ok && cur.ConversationID == row.ConversationID {
			delete(m.items, id)
			if cur.LegacyKey != "" {
				delete(m.byLegacy, cur.LegacyKey)
			}
		}
	}
	m.nextID++
	row.ID = m.nextID
	row.Payload = slices.Clone(row.Payload)
	m.items[row.ID] = row
	m.appendCalls++
	m.lastWriteBytes = len(row.Payload)
	m.totalWriteBytes += len(row.Payload)
	m.lastTouchedConv = []string{row.ConversationID}
	return row.ID, nil
}

func (m *memLaterStore) PutRelayLaterSend(_ context.Context, row db.RelayLaterSendRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSend != nil {
		return m.failSend
	}
	row.Payload = slices.Clone(row.Payload)
	m.sends[row.CarryKey] = row
	m.sendCalls++
	m.lastWriteBytes = len(row.Payload)
	m.totalWriteBytes += len(row.Payload)
	m.lastTouchedConv = []string{row.ConversationID}
	return nil
}

func (m *memLaterStore) SettleRelayLater(_ context.Context, conversationID string, deleteItemIDs []int64, dropCarryKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSettle != nil {
		return m.failSettle
	}
	for _, id := range deleteItemIDs {
		if cur, ok := m.items[id]; ok && cur.ConversationID == conversationID {
			delete(m.items, id)
			if cur.LegacyKey != "" {
				delete(m.byLegacy, cur.LegacyKey)
			}
		}
	}
	if dropCarryKey != "" {
		delete(m.sends, dropCarryKey)
	}
	m.settleCalls++
	m.lastWriteBytes = 0
	m.lastTouchedConv = []string{conversationID}
	return nil
}

func (m *memLaterStore) UpdateRelayLaterItems(_ context.Context, updates []db.RelayLaterRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failUpdate != nil {
		return m.failUpdate
	}
	bytes := 0
	var convs []string
	for _, u := range updates {
		if cur, ok := m.items[u.ID]; ok && cur.ConversationID == u.ConversationID {
			cur.DeferredWake = u.DeferredWake
			cur.LookBy = u.LookBy
			cur.LookByTold = u.LookByTold
			cur.Payload = slices.Clone(u.Payload)
			m.items[u.ID] = cur
			bytes += len(u.Payload)
			convs = append(convs, u.ConversationID)
		}
	}
	m.updateCalls++
	m.lastWriteBytes = bytes
	m.totalWriteBytes += bytes
	m.lastTouchedConv = convs
	return nil
}

func (m *memLaterStore) DeleteRelayLaterItems(_ context.Context, deleteItemIDs []int64, dropCarryKeys []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDelete != nil {
		return m.failDelete
	}
	for _, id := range deleteItemIDs {
		if cur, ok := m.items[id]; ok {
			delete(m.items, id)
			if cur.LegacyKey != "" {
				delete(m.byLegacy, cur.LegacyKey)
			}
		}
	}
	for _, key := range dropCarryKeys {
		delete(m.sends, key)
	}
	m.deleteCalls++
	return nil
}

func (m *memLaterStore) ImportLegacyRelayLater(_ context.Context, items []db.RelayLaterRow, sends []db.RelayLaterSendRow) ([]db.RelayLaterRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failImport != nil {
		return nil, m.failImport
	}
	out := make([]db.RelayLaterRow, 0, len(items))
	bytes := 0
	for _, r := range items {
		if r.LegacyKey != "" {
			if existingID, ok := m.byLegacy[r.LegacyKey]; ok {
				r.ID = existingID
				out = append(out, r)
				continue
			}
		}
		m.nextID++
		r.ID = m.nextID
		r.Payload = slices.Clone(r.Payload)
		m.items[r.ID] = r
		if r.LegacyKey != "" {
			m.byLegacy[r.LegacyKey] = r.ID
		}
		bytes += len(r.Payload)
		out = append(out, r)
	}
	for _, s := range sends {
		if _, exists := m.sends[s.CarryKey]; exists {
			continue
		}
		s.Payload = slices.Clone(s.Payload)
		m.sends[s.CarryKey] = s
		bytes += len(s.Payload)
	}
	m.importCalls++
	m.lastWriteBytes = bytes
	m.totalWriteBytes += bytes
	return out, nil
}

func decodeTestItem(r db.RelayLaterRow) (testItem, error) {
	var m testItem
	if err := json.Unmarshal(r.Payload, &m); err != nil {
		return testItem{}, err
	}
	m.ID, m.DeferredWake, m.LookBy, m.LookByTold = r.ID, r.DeferredWake, r.LookBy, r.LookByTold
	return m, nil
}

func encodeTestItem(conv string, m testItem, legacyKey string) (db.RelayLaterRow, error) {
	return EncodeLaterRow(m.ID, conv, m.Tool, m.OnceID, m.DeferredWake, m.QueuedAt, m.LookBy, m.LookByTold, legacyKey, m)
}

func TestLoadAndMigrateLosslessIdempotentAndCrashSafe(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

	t.Run("empty_db_no_side_effects", func(t *testing.T) {
		ms := newMemLaterStore()
		cleared := 0
		later, sends, ok := LoadAndMigrate(ctx, ms, nil, nil,
			decodeTestItem, encodeTestItem, func(s testSend) time.Time { return s.At },
			24*time.Hour, 7*24*time.Hour,
			func(context.Context) (map[string][]testItem, map[string]testSend, error) {
				cleared++
				return nil, nil, nil
			}, nil, nil)
		if !ok || len(later) != 0 || len(sends) != 0 || ms.importCalls != 0 || cleared != 0 {
			t.Fatalf("empty load had side effects: ok=%v later=%d sends=%d imports=%d cleared=%d",
				ok, len(later), len(sends), ms.importCalls, cleared)
		}
	})

	t.Run("crash_after_import_before_settings_clear_is_idempotent", func(t *testing.T) {
		ms := newMemLaterStore()
		legacyLater := map[string][]testItem{
			"conv1": {
				{From: "lead", Tool: "conversation_send", Text: "first", QueuedAt: now},
				{From: "external:cli", Tool: "external_quiet_note", OnceID: "ext-1", Text: "second", QueuedAt: now.Add(time.Minute)},
			},
			"conv2": {
				{From: "lead", Tool: "conversation_send", Text: "other", QueuedAt: now, DeferredWake: true},
			},
		}
		legacySends := map[string]testSend{
			CarryKey("conv1", "once-1"):            {At: now, Text: strings.Repeat("x", 4096)},
			CarryKey("conv2", OwnerOnce("msg-99")): {At: now, Text: "owner carry"},
		}

		// Attempt 1: ImportLegacyRelayLater commits, then clearing settings fails.
		_, _, ok := LoadAndMigrate(ctx, ms, legacyLater, legacySends,
			decodeTestItem, encodeTestItem, func(s testSend) time.Time { return s.At },
			24*time.Hour, 7*24*time.Hour,
			func(context.Context) (map[string][]testItem, map[string]testSend, error) {
				return nil, nil, errors.New("simulated crash before settings clear")
			}, nil, nil)
		if ok {
			t.Fatal("expected first load to fail closed when clearing legacy settings fails")
		}
		if len(ms.items) != 3 || len(ms.sends) != 2 {
			t.Fatalf("expected imported rows preserved before retry: items=%d sends=%d", len(ms.items), len(ms.sends))
		}

		// Attempt 2: Retry imports idempotently (zero duplicates) and clears legacy settings cleanly.
		cleared := 0
		later, sends, ok := LoadAndMigrate(ctx, ms, legacyLater, legacySends,
			decodeTestItem, encodeTestItem, func(s testSend) time.Time { return s.At },
			24*time.Hour, 7*24*time.Hour,
			func(context.Context) (map[string][]testItem, map[string]testSend, error) {
				cleared++
				return nil, nil, nil
			}, nil, nil)
		if !ok || cleared != 1 {
			t.Fatalf("retry migration failed: ok=%v cleared=%d", ok, cleared)
		}
		if len(ms.items) != 3 || len(ms.sends) != 2 {
			t.Fatalf("duplicate rows created on retry: items=%d sends=%d", len(ms.items), len(ms.sends))
		}
		if len(later["conv1"]) != 2 || later["conv1"][0].Text != "first" || later["conv1"][1].Text != "second" {
			t.Fatalf("conv1 order/content not preserved: %+v", later["conv1"])
		}
		if len(later["conv2"]) != 1 || !later["conv2"][0].DeferredWake {
			t.Fatalf("conv2 deferred wake not preserved: %+v", later["conv2"])
		}
		if len(sends) != 2 || len(sends[CarryKey("conv1", "once-1")].Text) != 4096 {
			t.Fatalf("legacy sends not preserved: %+v", sends)
		}
		if !ms.sends[CarryKey("conv2", OwnerOnce("msg-99"))].OwnerScoped {
			t.Fatal("owner-scoped carry key lost OwnerScoped metadata during migration")
		}

		// Attempt 3: Reloading after settings cleared performs zero imports or settings clears.
		importsBefore := ms.importCalls
		later2, sends2, ok := LoadAndMigrate(ctx, ms, nil, nil,
			decodeTestItem, encodeTestItem, func(s testSend) time.Time { return s.At },
			24*time.Hour, 7*24*time.Hour,
			func(context.Context) (map[string][]testItem, map[string]testSend, error) {
				cleared++
				return nil, nil, nil
			}, nil, nil)
		if !ok || ms.importCalls != importsBefore || cleared != 1 {
			t.Fatalf("post-migration reload wrote unnecessarily: ok=%v imports=%d->%d cleared=%d",
				ok, importsBefore, ms.importCalls, cleared)
		}
		if len(later2["conv1"]) != 2 || len(sends2) != 2 {
			t.Fatalf("post-migration reload lost data: later=%+v sends=%d", later2, len(sends2))
		}
	})

	t.Run("concurrent_legacy_arrival_during_clear_is_also_migrated", func(t *testing.T) {
		ms := newMemLaterStore()
		legacyLater := map[string][]testItem{
			"conv1": {{From: "lead", Tool: "conversation_send", Text: "v1", QueuedAt: now}},
		}
		rounds := 0
		later, _, ok := LoadAndMigrate(ctx, ms, legacyLater, nil,
			decodeTestItem, encodeTestItem, func(s testSend) time.Time { return s.At },
			24*time.Hour, 7*24*time.Hour,
			func(context.Context) (map[string][]testItem, map[string]testSend, error) {
				rounds++
				if rounds == 1 {
					return map[string][]testItem{
						"conv2": {{From: "lead", Tool: "conversation_send", Text: "concurrent-old-writer", QueuedAt: now}},
					}, nil, nil
				}
				return nil, nil, nil
			}, nil, nil)
		if !ok || rounds != 2 {
			t.Fatalf("expected 2 migration rounds for concurrent arrival: ok=%v rounds=%d", ok, rounds)
		}
		if len(later["conv1"]) != 1 || len(later["conv2"]) != 1 || later["conv2"][0].Text != "concurrent-old-writer" {
			t.Fatalf("concurrent arrival lost: %+v", later)
		}
	})
}

func TestImportLegacyAndMergeLoadedLater(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	idOf := func(m testItem) int64 { return m.ID }
	sendAt := func(s testSend) time.Time { return s.At }

	ms := newMemLaterStore()
	seedRow, err := encodeTestItem("conv1", testItem{From: "lead", Tool: "conversation_send", Text: "already-in-table", QueuedAt: now}, "")
	if err != nil {
		t.Fatal(err)
	}
	seedID, err := ms.AppendRelayLater(ctx, seedRow, nil)
	if err != nil {
		t.Fatal(err)
	}
	curLater := map[string][]testItem{
		"conv1": {{ID: seedID, From: "lead", Tool: "conversation_send", Text: "already-in-table", QueuedAt: now}},
	}
	curSends := map[string]testSend{
		CarryKey("conv1", "existing"): {At: now, Text: "keep-existing"},
	}
	legacyLater := map[string][]testItem{
		"conv1": {{From: "lead", Tool: "conversation_send", Text: "from-old-manager", QueuedAt: now}},
		"conv2": {{From: "lead", Tool: "conversation_send", Text: "other-conv", QueuedAt: now}},
	}
	legacySends := map[string]testSend{
		CarryKey("conv1", "existing"): {At: now.Add(time.Minute), Text: "must-not-overwrite"},
		CarryKey("conv2", "old-once"): {At: now, Text: "from-old-send"},
	}

	// 1. Fail-closed on importer write error without mutating input maps.
	ms.failImport = errors.New("db write error")
	if _, _, err := ImportLegacy(ctx, ms, legacyLater, legacySends, curLater, curSends,
		idOf, decodeTestItem, encodeTestItem, sendAt, 24*time.Hour, 7*24*time.Hour, nil, nil); err == nil {
		t.Fatal("expected ImportLegacy to fail closed on store error")
	}
	if len(curLater["conv1"]) != 1 || len(curSends) != 1 {
		t.Fatalf("failed ImportLegacy mutated inputs: later=%+v sends=%+v", curLater, curSends)
	}
	ms.failImport = nil

	// 2. Successful import assigns positive row IDs, preserves existing entries, and does not mutate caller maps.
	mergedLater, mergedSends, err := ImportLegacy(ctx, ms, legacyLater, legacySends, curLater, curSends,
		idOf, decodeTestItem, encodeTestItem, sendAt, 24*time.Hour, 7*24*time.Hour, nil, nil)
	if err != nil {
		t.Fatalf("ImportLegacy: %v", err)
	}
	if len(curLater["conv1"]) != 1 || len(curSends) != 1 {
		t.Fatalf("ImportLegacy mutated caller input maps: later=%+v sends=%+v", curLater, curSends)
	}
	if len(mergedLater["conv1"]) != 2 || mergedLater["conv1"][0].ID != seedID || mergedLater["conv1"][1].ID <= 0 {
		t.Fatalf("conv1 merge missing positive ID: %+v", mergedLater["conv1"])
	}
	if len(mergedLater["conv2"]) != 1 || mergedLater["conv2"][0].ID <= 0 {
		t.Fatalf("conv2 merge missing positive ID: %+v", mergedLater["conv2"])
	}
	if mergedSends[CarryKey("conv1", "existing")].Text != "keep-existing" || mergedSends[CarryKey("conv2", "old-once")].Text != "from-old-send" {
		t.Fatalf("sends merge mismatch: %+v", mergedSends)
	}

	// 3. Re-importing the same legacy payload is idempotent and deduplicates by row ID.
	reMergedLater, reMergedSends, err := ImportLegacy(ctx, ms, legacyLater, legacySends, mergedLater, mergedSends,
		idOf, decodeTestItem, encodeTestItem, sendAt, 24*time.Hour, 7*24*time.Hour, nil, nil)
	if err != nil {
		t.Fatalf("re-ImportLegacy: %v", err)
	}
	if len(reMergedLater["conv1"]) != 2 || len(reMergedLater["conv2"]) != 1 || len(reMergedSends) != 2 || len(ms.items) != 3 {
		t.Fatalf("re-import duplicated entries: conv1=%d conv2=%d sends=%d dbItems=%d",
			len(reMergedLater["conv1"]), len(reMergedLater["conv2"]), len(reMergedSends), len(ms.items))
	}
}

func TestApplyQuotaExternalSubQuotaIsolationAndOverflow(t *testing.T) {
	isExt := func(m testItem) bool { return m.Tool == "external_quiet_note" }
	idOf := func(m testItem) int64 { return m.ID }

	var q []testItem
	// Seed 10 internal items (IDs 1..10) and 10 external items (IDs 11..20).
	for i := 1; i <= 10; i++ {
		q = append(q, testItem{ID: int64(i), Tool: "conversation_send", Text: fmt.Sprintf("int-%d", i)})
	}
	for i := 11; i <= 20; i++ {
		q = append(q, testItem{ID: int64(i), Tool: "external_quiet_note", Text: fmt.Sprintf("ext-%d", i)})
	}

	// Appending an 11th external item evicts only the oldest external item (ID 11), never an internal item.
	next, evicted, full := ApplyQuota(q, testItem{Tool: "external_quiet_note", Text: "ext-21"}, 20, 10, isExt, idOf, nil)
	if full || len(next) != 20 || !slices.Equal(evicted, []int64{11}) {
		t.Fatalf("external sub-quota eviction: full=%v len=%d evicted=%v", full, len(next), evicted)
	}

	// Appending an internal item when full evicts the oldest external item (ID 12) before FIFO.
	overflowed := 0
	next2, evicted2, full2 := ApplyQuota(next, testItem{Tool: "conversation_send", Text: "int-11"}, 20, 10, isExt, idOf, func(testItem) {
		overflowed++
	})
	if full2 || len(next2) != 20 || !slices.Equal(evicted2, []int64{12}) || overflowed != 0 {
		t.Fatalf("internal eviction should evict external before FIFO: full=%v len=%d evicted=%v overflow=%d",
			full2, len(next2), evicted2, overflowed)
	}

	// When all 20 slots are internal, an external append returns full=true without evicting any internal item.
	allInternal := make([]testItem, 20)
	for i := range 20 {
		allInternal[i] = testItem{ID: int64(i + 1), Tool: "conversation_send", Text: fmt.Sprintf("int-%d", i+1)}
	}
	_, evicted3, full3 := ApplyQuota(allInternal, testItem{Tool: "external_quiet_note", Text: "blocked"}, 20, 10, isExt, idOf, nil)
	if !full3 || len(evicted3) != 0 {
		t.Fatalf("external append on full internal queue: full=%v evicted=%v", full3, evicted3)
	}

	// Appending an internal item to a full internal queue evicts FIFO oldest (ID 1) and fires onOverflow.
	var dropped []int64
	next4, evicted4, full4 := ApplyQuota(allInternal, testItem{Tool: "conversation_send", Text: "int-21"}, 20, 10, isExt, idOf, func(m testItem) {
		dropped = append(dropped, m.ID)
	})
	if full4 || len(next4) != 20 || !slices.Equal(evicted4, []int64{1}) || !slices.Equal(dropped, []int64{1}) {
		t.Fatalf("internal FIFO overflow: full=%v len=%d evicted=%v dropped=%v", full4, len(next4), evicted4, dropped)
	}
}

func TestPruneTTLAndPerConversationIsolation(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	later := map[string][]testItem{
		"conv1": {
			{ID: 1, QueuedAt: now.Add(-8 * 24 * time.Hour), Text: "expired-conv1"},
			{ID: 2, QueuedAt: now.Add(-time.Hour), Text: "fresh-conv1"},
		},
		"conv2": {
			{ID: 3, QueuedAt: now.Add(-8 * 24 * time.Hour), Text: "expired-conv2"},
		},
	}
	// Pruning conv1 only must not touch conv2.
	ids, noted := PruneConv(later, "conv1", now, 7*24*time.Hour,
		func(m testItem) time.Time { return m.QueuedAt },
		func(m testItem) int64 { return m.ID },
		func(testItem) bool { return true })
	if !slices.Equal(ids, []int64{1}) || !noted {
		t.Fatalf("PruneConv(conv1): ids=%v noted=%v", ids, noted)
	}
	if len(later["conv1"]) != 1 || len(later["conv2"]) != 1 {
		t.Fatalf("PruneConv touched unrelated conversation: %+v", later)
	}

	ownerStale := CarryKey("conv1", OwnerOnce("stale"))
	ownerFresh := CarryKey("conv1", OwnerOnce("fresh"))
	managerOld := CarryKey("conv1", "mgr-old")
	sends := map[string]testSend{
		ownerStale: {At: now.Add(-25 * time.Hour)},
		ownerFresh: {At: now.Add(-23 * time.Hour)},
		managerOld: {At: now.Add(-25 * time.Hour)},
	}
	allIDs, allKeys, _ := PruneAll(later, sends, now, 7*24*time.Hour, 24*time.Hour, 7*24*time.Hour,
		func(m testItem) time.Time { return m.QueuedAt },
		func(m testItem) int64 { return m.ID },
		func(s testSend) time.Time { return s.At },
		nil)
	if !slices.Equal(allIDs, []int64{3}) || !slices.Equal(allKeys, []string{ownerStale}) {
		t.Fatalf("PruneAll: ids=%v keys=%v", allIDs, allKeys)
	}
	if _, ok := sends[ownerFresh]; !ok {
		t.Fatal("fresh owner carry expired early")
	}
	if _, ok := sends[managerOld]; !ok {
		t.Fatal("manager once_id carry expired before 7d")
	}
}

func TestMemLaterStoreConcurrentRaceAndIsolation(t *testing.T) {
	ctx := context.Background()
	ms := newMemLaterStore()
	now := time.Now().UTC()

	const workers = 16
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			conv := fmt.Sprintf("conv-%d", idx)
			carryKey := CarryKey(conv, OwnerOnce(fmt.Sprintf("msg-%d", idx)))
			for j := range 20 {
				row, err := EncodeLaterRow(0, conv, "external_quiet_note", fmt.Sprintf("k-%d-%d", idx, j),
					false, now, time.Time{}, false, "", testItem{Text: "note"})
				if err != nil {
					t.Errorf("encode later: %v", err)
					return
				}
				id, err := ms.AppendRelayLater(ctx, row, nil)
				if err != nil {
					t.Errorf("append: %v", err)
					return
				}
				srow, err := EncodeSendWithTTL(carryKey, testSend{At: now, Text: "carry"}, now, 24*time.Hour, 7*24*time.Hour)
				if err != nil {
					t.Errorf("encode send: %v", err)
					return
				}
				if err := ms.PutRelayLaterSend(ctx, srow); err != nil {
					t.Errorf("put send: %v", err)
					return
				}
				if err := ms.SettleRelayLater(ctx, conv, []int64{id}, carryKey); err != nil {
					t.Errorf("settle: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	items, sends, err := ms.LoadRelayLater(ctx)
	if err != nil {
		t.Fatalf("LoadRelayLater: %v", err)
	}
	if len(items) != 0 || len(sends) != 0 {
		t.Fatalf("expected all settled items/sends cleared, got items=%d sends=%d", len(items), len(sends))
	}
}
