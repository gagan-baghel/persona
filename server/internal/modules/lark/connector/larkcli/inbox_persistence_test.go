package larkcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

const persistenceThread = "larkcli:chat:oc_example"

func persistencePollFixture(t *testing.T) (*Connector, *inboxStateStore, adapter.Message) {
	t.Helper()
	message := adapter.Message{
		MessageID: "om_initial", ChatID: "oc_example", ChatType: "p2p", MsgType: "text",
		CreateTime: "2030-01-01T00:00:00Z", Sender: adapter.Sender{ID: "ou_example_peer"},
		Content: json.RawMessage(`"An initial message"`),
	}
	c := followupConnector(t, []adapter.Message{message}, []adapter.Message{message})
	store := &inboxStateStore{}
	c.SetStateStore(store)
	if moved, err := c.Poll(t.Context()); err != nil || !moved {
		t.Fatalf("initial poll: moved=%v err=%v", moved, err)
	}
	assertInboxWrites(t, store, inboxThingsKey, inboxStateKey)
	return c, store, message
}

func replacePersistenceSearch(t *testing.T, message adapter.Message) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"ok": true, "data": adapter.MessagePage{Messages: []adapter.Message{message}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("LARKCLI_FAKE_SEARCH"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func assertInboxWrites(t *testing.T, store *inboxStateStore, want ...string) {
	t.Helper()
	if !slices.Equal(store.puts, want) {
		t.Fatalf("PutSetting keys = %v, want %v", store.puts, want)
	}
	store.puts = nil
}

func readInboxSetting[T any](t *testing.T, store *inboxStateStore, key string) T {
	t.Helper()
	var value T
	if ok, err := store.Setting(t.Context(), key, &value); err != nil || !ok {
		t.Fatalf("Setting(%q) = %v, %v", key, ok, err)
	}
	return value
}

func TestInboxSplitWritesOnlyChangedSettings(t *testing.T) {
	c, store, message := persistencePollFixture(t)
	message.MessageID, message.MsgType, message.CreateTime = "om_system", "system", "2030-01-01T00:02:00Z"
	replacePersistenceSearch(t, message)

	if moved, err := c.Poll(t.Context()); err != nil || moved {
		t.Fatalf("progress-only poll: moved=%v err=%v", moved, err)
	}
	assertInboxWrites(t, store, inboxStateKey)
	state := readInboxSetting[persistedInboxState](t, store, inboxStateKey)
	if state.Cursor != "2029-12-31T23:52:00Z" || !slices.Equal(state.Seen, []string{"om_initial", "om_system"}) {
		t.Fatalf("cursor or seen ids did not advance: %+v", state)
	}

	if moved, err := c.Poll(t.Context()); err != nil || moved {
		t.Fatalf("unchanged poll: moved=%v err=%v", moved, err)
	}
	assertInboxWrites(t, store)

	// A content-only change with the same thread count and Last also needs a write.
	thing := c.inboxThings[persistenceThread]
	thing.Preview = "Updated preview"
	c.inboxThingsForWriteLocked()[persistenceThread] = thing
	if _, err := c.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertInboxWrites(t, store, inboxThingsKey)
	if got := readInboxSetting[persistedInboxThings](t, store, inboxThingsKey).Things[persistenceThread]; got.Preview != thing.Preview {
		t.Fatalf("preview was not persisted: %+v", got)
	}

	restarted := inboxTestConnector(t, "inbox_followup")
	restarted.SetStateStore(store)
	if moved, err := restarted.Poll(t.Context()); err != nil || moved {
		t.Fatalf("unchanged poll after restart: moved=%v err=%v", moved, err)
	}
	assertInboxWrites(t, store)
	if got := inboxThings(t, restarted)[persistenceThread]; !reflect.DeepEqual(got, thing) {
		t.Fatalf("restarted thread = %+v, want %+v", got, thing)
	}
}

func TestInboxSplitMigratesLegacyState(t *testing.T) {
	ctx := t.Context()
	// Use the old wire format, including its lexical ordering for seen ids.
	original := json.RawMessage(`{
		"cursor":"2030-01-01T00:00:00Z","page_token":"example-page","topics_seeded":true,
		"seen":["om_a","om_z"],"topics":["omt_example_a","omt_example_b"],
		"promise_owner":"example-owner","promise_since":{"oc_example":"2030-01-01T00:01:00Z"},
		"things":{"one":{"thread":"one","last":"om_first"},"two":{"thread":"two","last":"om_second","done":"read"}}
	}`)
	store := &inboxStateStore{raw: map[string]json.RawMessage{"connector.larkcli.inbox": original}}
	var old legacyInboxState
	if err := json.Unmarshal(original, &old); err != nil {
		t.Fatal(err)
	}

	c := &Connector{}
	c.SetStateStore(store)
	if err := c.loadInboxStateLocked(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.inboxState, old.persistedInboxState) ||
		!reflect.DeepEqual(c.inboxThings, old.Things) ||
		!reflect.DeepEqual(c.inboxSeen, map[string]struct{}{"om_a": {}, "om_z": {}}) ||
		!reflect.DeepEqual(c.inboxTopics, map[string]struct{}{"omt_example_a": {}, "omt_example_b": {}}) {
		t.Fatalf("legacy state loaded incompletely: %+v, things=%+v seen=%v topics=%v",
			c.inboxState, c.inboxThings, c.inboxSeen, c.inboxTopics)
	}
	assertInboxWrites(t, store)
	if err := c.saveInboxStateLocked(ctx); err != nil {
		t.Fatal(err)
	}
	assertInboxWrites(t, store, inboxStateKey)
	stored := readInboxSetting[legacyInboxState](t, store, inboxStateKey)
	if stored.Things != nil || !reflect.DeepEqual(stored.persistedInboxState, old.persistedInboxState) {
		t.Fatalf("separate progress = %+v, want all legacy progress and no things", stored)
	}

	// The old embedded progress is stale once the first separate write succeeds.
	c.markSeen("om_new")
	c.inboxState.PageToken = "next-page"
	if err := c.saveInboxStateLocked(ctx); err != nil {
		t.Fatal(err)
	}
	assertInboxWrites(t, store, inboxStateKey)
	restarted := &Connector{}
	restarted.SetStateStore(store)
	if err := restarted.loadInboxStateLocked(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restarted.inboxState, c.inboxState) ||
		!reflect.DeepEqual(restarted.inboxThings, c.inboxThings) ||
		!reflect.DeepEqual(restarted.inboxSeen, c.inboxSeen) ||
		!reflect.DeepEqual(restarted.inboxTopics, c.inboxTopics) {
		t.Fatalf("split state did not round-trip: state=%+v things=%+v", restarted.inboxState, restarted.inboxThings)
	}

	// Simulate an old reader after the split rewrites the original key.
	delete(restarted.inboxThings, "two")
	if err := restarted.saveInboxStateLocked(ctx); err != nil {
		t.Fatal(err)
	}
	assertInboxWrites(t, store, inboxThingsKey)
	oldReader := readInboxSetting[legacyInboxState](t, store, "connector.larkcli.inbox")
	if !reflect.DeepEqual(oldReader.Things, restarted.inboxThings) || oldReader.Cursor != "" {
		t.Fatalf("legacy reader got unexpected retained threads or progress: %+v", oldReader)
	}
}

func TestInboxSplitLoadsProgressOnly(t *testing.T) {
	store := &inboxStateStore{raw: map[string]json.RawMessage{
		inboxStateKey: json.RawMessage(`{"cursor":"2030-01-01T00:00:00Z","seen":["om_example"]}`),
	}}
	c := &Connector{}
	c.SetStateStore(store)
	if err := c.loadInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(c.inboxThings) != 0 || c.inboxState.Cursor != "2030-01-01T00:00:00Z" ||
		!slices.Equal(c.inboxSeenOrder, []string{"om_example"}) {
		t.Fatalf("progress-only load: state=%+v things=%v", c.inboxState, c.inboxThings)
	}
	assertInboxWrites(t, store)
	if err := c.saveInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertInboxWrites(t, store)
}

func TestInboxSplitRetriesFailedWritesBeforePublishing(t *testing.T) {
	for _, failKey := range []string{inboxThingsKey, inboxStateKey} {
		t.Run(failKey, func(t *testing.T) {
			c, store, message := persistencePollFixture(t)
			before := readInboxSetting[persistedInboxState](t, store, inboxStateKey)
			message.MessageID, message.CreateTime = "om_next", "2030-01-01T00:03:00Z"
			replacePersistenceSearch(t, message)
			store.failKey, store.writeErr = failKey, errors.New("example write failure")

			if moved, err := c.Poll(t.Context()); moved || !errors.Is(err, store.writeErr) {
				t.Fatalf("failed poll: moved=%v err=%v", moved, err)
			}
			wantSavedLast := "om_initial"
			if failKey == inboxThingsKey {
				assertInboxWrites(t, store, inboxThingsKey)
			} else {
				assertInboxWrites(t, store, inboxThingsKey, inboxStateKey)
				wantSavedLast = message.MessageID
			}
			if got := readInboxSetting[persistedInboxThings](t, store, inboxThingsKey).Things[persistenceThread].Last; got != wantSavedLast {
				t.Fatalf("durable Last = %q, want %q", got, wantSavedLast)
			}
			if got := readInboxSetting[persistedInboxState](t, store, inboxStateKey); !reflect.DeepEqual(got, before) {
				t.Fatalf("progress advanced after failed write: %+v", got)
			}
			if got := inboxThings(t, c)[persistenceThread].Last; got != "om_initial" {
				t.Fatalf("published Last = %q, want the previous thread", got)
			}

			store.failKey = ""
			if moved, err := c.Poll(t.Context()); !moved || err != nil {
				t.Fatalf("retry poll: moved=%v err=%v", moved, err)
			}
			if failKey == inboxThingsKey {
				assertInboxWrites(t, store, inboxThingsKey, inboxStateKey)
			} else {
				assertInboxWrites(t, store, inboxStateKey)
			}
			if got := inboxThings(t, c)[persistenceThread].Last; got != message.MessageID {
				t.Fatalf("published Last = %q after retry, want %q", got, message.MessageID)
			}
			if got := readInboxSetting[persistedInboxState](t, store, inboxStateKey); !slices.Contains(got.Seen, message.MessageID) {
				t.Fatalf("retry lost seen id: %+v", got)
			}
		})
	}
}

func TestInboxSplitRetainsLegacyProgressAfterPartialSave(t *testing.T) {
	store := &inboxStateStore{raw: map[string]json.RawMessage{
		inboxThingsKey: json.RawMessage(`{"page_token":"old-page","seen":["om_old"],"things":{"one":{"thread":"one","last":"om_old"}}}`),
	}, failKey: inboxStateKey, writeErr: errors.New("example write failure")}
	c := &Connector{}
	c.SetStateStore(store)
	if err := c.loadInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.inboxThings["one"] = connectorwire.InboxThing{Thread: "one", Last: "om_new"}
	c.markSeen("om_new")
	c.inboxState.PageToken = "new-page"
	if err := c.saveInboxStateLocked(t.Context()); !errors.Is(err, store.writeErr) {
		t.Fatalf("save error = %v", err)
	}
	assertInboxWrites(t, store, inboxThingsKey, inboxStateKey)

	restarted := &Connector{}
	restarted.SetStateStore(store)
	if err := restarted.loadInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	if restarted.inboxThings["one"].Last != "om_new" || restarted.inboxState.PageToken != "old-page" ||
		!slices.Equal(restarted.inboxSeenOrder, []string{"om_old"}) {
		t.Fatalf("partial migration lost durable state: state=%+v things=%+v", restarted.inboxState, restarted.inboxThings)
	}
}

func TestInboxSeenEvictsOldestAndPersistsInsertionOrder(t *testing.T) {
	c := &Connector{}
	store := &inboxStateStore{}
	c.SetStateStore(store)
	ids := make([]string, inboxSeenLimit)
	for i := range ids {
		ids[i] = fmt.Sprintf("om_z%04d", inboxSeenLimit-i)
		c.markSeen(ids[i])
	}
	c.markSeen(ids[0]) // a duplicate does not refresh insertion order
	c.markSeen("om_marked")
	if _, seen := c.inboxSeen[ids[0]]; seen || len(c.inboxSeen) != inboxSeenLimit ||
		!slices.Equal(c.inboxSeenOrder, append(slices.Clone(ids[1:]), "om_marked")) {
		t.Fatal("markSeen did not drop the oldest id")
	}

	batch := []adapter.Message{{MessageID: "om_b"}, {MessageID: ids[1]}, {MessageID: "om_a"}, {MessageID: "om_b"}}
	if got := c.dedupMessages(batch); len(got) != 2 || got[0].MessageID != "om_b" || got[1].MessageID != "om_a" {
		t.Fatalf("dedup admitted repeated messages: %+v", got)
	}
	want := append(slices.Clone(ids[3:]), "om_marked", "om_b", "om_a")
	if len(c.inboxSeen) != inboxSeenLimit || !slices.Equal(c.inboxSeenOrder, want) {
		t.Fatal("dedup did not retain the newest ids in order")
	}
	for _, id := range want {
		if _, seen := c.inboxSeen[id]; !seen {
			t.Fatalf("newer id %q was evicted", id)
		}
	}
	if err := c.saveInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := readInboxSetting[persistedInboxState](t, store, inboxStateKey); !slices.Equal(got.Seen, want) {
		t.Fatal("persisted seen ids are out of insertion order")
	}

	restarted := &Connector{}
	restarted.SetStateStore(store)
	if err := restarted.loadInboxStateLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted.markSeen("om_after_restart")
	if got := restarted.inboxSeenOrder; !slices.Equal(got, append(want[1:], "om_after_restart")) {
		t.Fatal("reload changed the seen eviction order")
	}
}
