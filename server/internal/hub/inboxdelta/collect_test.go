package inboxdelta

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCollectReplacesOnlyDeltasAndStopsOnFailure(t *testing.T) {
	ids := []string{"a", "b", "c"}
	held := map[string]string{"a": "1", "b": "2", "c": "3"}
	sequence := []string{"a1", "b2", "c3", "a", "c"}
	for failAt := 0; failAt <= len(sequence); failAt++ {
		var calls []string
		heads, delta := Collect(ids, held, func(i int, since string) (assistantwire.InboxSinceHead, bool) {
			calls = append(calls, ids[i]+since)
			return assistantwire.InboxSinceHead{
				Cursor: ids[i] + since,
				Delta:  since != "" && i != 1,
			}, len(calls) != failAt
		})
		if delta {
			t.Fatal("a full reply may never be merged as a delta")
		}
		if failAt != 0 {
			if heads != nil || !slices.Equal(calls, sequence[:failAt]) {
				t.Fatalf("failed call %d: got %v and %+v", failAt, calls, heads)
			}
			continue
		}
		if !slices.Equal(calls, sequence) || len(heads) != 3 || heads[0].Cursor != "a" || heads[1].Cursor != "b2" || heads[2].Cursor != "c" {
			t.Fatalf("calls %v, headers %+v", calls, heads)
		}
	}
}

func TestStampIgnoresInvalidRemovalRecords(t *testing.T) {
	head := assistantwire.InboxSinceHead{Cursor: "base", Delta: true, Removed: []json.RawMessage{
		json.RawMessage("null"), json.RawMessage("false"), json.RawMessage(`{"id":"gone"}`),
	}}
	top := map[string]json.RawMessage{}
	Stamp(top, []string{"a"}, []assistantwire.InboxSinceHead{head}, false, true)
	if string(top["removed"]) != `[{"id":"gone","manager":"a"}]` {
		t.Fatalf("removed: %s", top["removed"])
	}
}
