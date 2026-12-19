package integration_test

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// releaseMemStore keeps only the inbox rows these lifecycle tests restart with. The platform settings come from
// platformtest.MemStore; no Postgres, hub or model is involved.
type releaseMemStore struct {
	*platformtest.MemStore
	mu   sync.Mutex
	rows map[string]releaseRow
}

type releaseRow struct {
	raw       []byte
	updatedAt time.Time
	doneAt    *time.Time
}

func newReleaseMemStore() *releaseMemStore {
	return &releaseMemStore{MemStore: &platformtest.MemStore{}, rows: map[string]releaseRow{}}
}

func (m *releaseMemStore) PutInboxItem(_ context.Context, id string, data []byte, updatedAt time.Time, doneAt *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[id] = releaseRow{raw: slices.Clone(data), updatedAt: updatedAt, doneAt: doneAt}
	return nil
}

func (m *releaseMemStore) InboxItems(_ context.Context, doneSince time.Time, each func(raw []byte) error) error {
	m.mu.Lock()
	rows := make([]releaseRow, 0, len(m.rows))
	for _, row := range m.rows {
		if row.doneAt == nil || !row.doneAt.Before(doneSince) {
			rows = append(rows, row)
		}
	}
	m.mu.Unlock()
	for _, row := range rows {
		if err := each(row.raw); err != nil {
			return err
		}
	}
	return nil
}

func (m *releaseMemStore) StoredInboxSources(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, row := range m.rows {
		var item assistant.InboxItem
		if json.Unmarshal(row.raw, &item) == nil && item.Source != "" {
			seen[item.Source] = true
		}
	}
	out := make([]string, 0, len(seen))
	for source := range seen {
		out = append(out, source)
	}
	slices.Sort(out)
	return out, nil
}

func (m *releaseMemStore) StoredInboxSourceLabels(context.Context) ([]db.InboxSourceLabel, error) {
	return nil, nil
}

func (m *releaseMemStore) DoneInboxItems(context.Context, db.InboxDoneQuery) ([]db.InboxRow, error) {
	return nil, nil
}
func (m *releaseMemStore) DoneInboxDays(context.Context, string, bool) ([]db.InboxDay, error) {
	return nil, nil
}
func (m *releaseMemStore) DoneInboxItemsByID(context.Context, []string) ([][]byte, error) {
	return nil, nil
}
func (m *releaseMemStore) PurgeInboxItems(context.Context, time.Time) (int64, error) { return 0, nil }
func (m *releaseMemStore) DeleteInboxSource(_ context.Context, source string, ids []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := []string{}
	for _, id := range ids {
		if row, ok := m.rows[id]; ok {
			var item assistant.InboxItem
			if json.Unmarshal(row.raw, &item) == nil && item.Source == source {
				delete(m.rows, id)
				deleted = append(deleted, id)
			}
		}
	}
	return deleted, nil
}

func newReleaseService(st *releaseMemStore) *assistant.Service {
	if st == nil {
		st = newReleaseMemStore()
	}
	return assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}, Store: func() assistant.Store { return st }})
}

func collectRelease(t *testing.T, s *assistant.Service, source string, things ...connector.InboxThing) {
	t.Helper()
	wireThings := make([]connectorwire.InboxThing, len(things))
	for i, thing := range things {
		wireThings[i] = connectorwire.InboxThing(thing)
	}
	if err := s.InboxCollected(t.Context(), w.InboxRound{Sources: []w.InboxSource{{ID: source, Name: source, Things: wireThings}}}); err != nil {
		t.Fatal(err)
	}
}

func releaseThing(thread, last string, at time.Time) connector.InboxThing {
	return connector.InboxThing{Thread: thread, Last: last, At: at, Kind: "release", Title: "Example release", Context: last,
		Tier: connector.TierFYI, CanReply: true, ReplyTo: "Source reply",
		ReleaseEntity: &connectorwire.ReleaseEntity{Platform: "example", Site: "region-a", Scope: "workspace", ID: "0009007199254740993"}}
}

func releaseItem(t *testing.T, s *assistant.Service, id string) assistant.InboxItem {
	t.Helper()
	raw, ok := s.InboxItemJSON(t.Context(), id)
	if !ok {
		t.Fatalf("item %s not found", id)
	}
	var item assistant.InboxItem
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	return item
}

func openReleaseMatters(t *testing.T, s *assistant.Service) int {
	t.Helper()
	n := 0
	for _, item := range releaseList(t, s) {
		if item.DoneAt == nil {
			n++
		}
	}
	return n
}

func releaseList(t *testing.T, s *assistant.Service) []assistant.InboxItem {
	t.Helper()
	page := request[struct {
		Items []json.RawMessage `json:"items"`
	}](t, s, "GET", "/api/v1/inbox?sources=all", "", "", 200)
	out := make([]assistant.InboxItem, 0, len(page.Items))
	for _, raw := range page.Items {
		var item assistant.InboxItem
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		out = append(out, item)
	}
	return out
}
