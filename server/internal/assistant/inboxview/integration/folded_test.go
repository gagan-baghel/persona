package integration_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

const foldedListPath = "/api/v1/inbox?sources=all"

type foldedPage struct {
	Items   []json.RawMessage `json:"items"`
	Cursor  string            `json:"cursor"`
	Delta   bool              `json:"delta"`
	Removed []struct {
		ID string `json:"id"`
	} `json:"removed"`
}

func collectFoldedTestItems(t *testing.T, s *assistant.Service, items ...connectorwire.InboxThing) {
	t.Helper()
	if err := s.InboxCollected(t.Context(), w.InboxRound{Sources: []w.InboxSource{{
		ID: "example", Name: "Example", Things: items,
	}}}); err != nil {
		t.Fatal(err)
	}
}

func foldedTestItem(title string, tier connectorwire.Tier, at time.Time) connectorwire.InboxThing {
	return connectorwire.InboxThing{Thread: title, Title: title, Kind: "message", Last: "message-1", Tier: tier, At: at}
}

func readFoldedRow(t *testing.T, raw json.RawMessage) assistant.InboxItem {
	t.Helper()
	var item assistant.InboxItem
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestInboxFoldedOmitList(t *testing.T) {
	s := assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}})
	now := time.Now().UTC()
	collectFoldedTestItems(t, s, foldedTestItem("to file", connectorwire.TierNoise, now))
	get := func(query string) foldedPage {
		t.Helper()
		return request[foldedPage](t, s, "GET", foldedListPath+query, "", "", 200)
	}
	first := get("")
	if len(first.Items) != 1 {
		t.Fatalf("initial list: %s", first.Items)
	}
	filed := readFoldedRow(t, first.Items[0])
	request[assistant.InboxItem](t, s, "POST", "/api/v1/inbox/"+filed.ID+"/done", `{"done":true}`, "", 200)
	collectFoldedTestItems(t, s,
		foldedTestItem("noise", connectorwire.TierNoise, now),
		foldedTestItem("action", connectorwire.TierAction, now),
		foldedTestItem("fyi", connectorwire.TierFYI, now),
		foldedTestItem("untriaged", "", now),
	)

	full := get("")
	wantStatus := map[string]string{
		"noise": assistant.StatusNoise, "action": assistant.StatusAction, "fyi": assistant.StatusFYI,
		"untriaged": assistant.StatusAction, "to file": "",
	}
	var kept []json.RawMessage
	for _, raw := range full.Items {
		item := readFoldedRow(t, raw)
		if want, ok := wantStatus[item.Title]; !ok || item.Status != want {
			t.Fatalf("unexpected row %s", raw)
		}
		delete(wantStatus, item.Title)
		if item.Title == "noise" {
			if item.DoneAt != nil || item.Now != assistant.NowFolded {
				t.Fatalf("noise must be open and folded: %s", raw)
			}
			continue
		}
		if item.Title == "to file" && (item.DoneAt == nil || item.Tier != assistant.TierNoise) {
			t.Fatalf("done noise: %s", raw)
		}
		if item.Title == "untriaged" && item.Tier != "" {
			t.Fatalf("untriaged row: %s", raw)
		}
		kept = append(kept, raw)
	}
	if len(wantStatus) != 0 {
		t.Fatalf("missing from the default list: %v", wantStatus)
	}
	if omit := get("&folded=omit"); omit.Cursor != "" || !reflect.DeepEqual(omit.Items, kept) {
		t.Fatalf("omit list should keep the other rows byte-for-byte in order: %s", omit.Items)
	}
	if again := get(""); !reflect.DeepEqual(again, full) {
		t.Fatalf("omit request altered the default list: %s", again.Items)
	}
}

func TestInboxFoldedOmitKeepsHandoff(t *testing.T) {
	s := assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}})
	now := time.Now().UTC()
	handed := foldedTestItem("handed off", connectorwire.TierNoise, now)
	collectFoldedTestItems(t, s, handed, foldedTestItem("without handoff", connectorwire.TierNoise, now))

	full := request[foldedPage](t, s, "GET", foldedListPath, "", "", 200)
	var id string
	for _, raw := range full.Items {
		item := readFoldedRow(t, raw)
		if item.DoneAt != nil || item.Status != assistant.StatusNoise || item.Now != assistant.NowFolded || len(item.Handoffs) != 0 {
			t.Fatalf("expected open folded noise without a handoff: %s", raw)
		}
		if item.Title == handed.Title {
			id = item.ID
		}
	}
	if len(full.Items) != 2 || id == "" {
		t.Fatalf("expected both folded items in the full list: %s", full.Items)
	}

	const omit = foldedListPath + "&folded=omit"
	if before := request[foldedPage](t, s, "GET", omit, "", "", 200); len(before.Items) != 0 {
		t.Fatalf("expected both folded items to be omitted before handoff: %s", before.Items)
	}
	request[json.RawMessage](t, s, "POST", "/api/v1/inbox/"+id+"/handoff",
		`{"kind":"conversation","session":{"machine_id":"server","session_id":"main"}}`, "", 200)

	after := request[foldedPage](t, s, "GET", omit, "", "", 200)
	if len(after.Items) != 1 {
		t.Fatalf("expected one item after handoff: %s", after.Items)
	}
	item := readFoldedRow(t, after.Items[0])
	if item.ID != id || item.DoneAt != nil || item.Status != assistant.StatusNoise || item.Now != assistant.NowFolded ||
		len(item.Handoffs) != 1 || item.Handoffs[0].SessionID != "main" {
		t.Fatalf("expected the handed-off item to remain open folded noise: %s", after.Items[0])
	}
}

func TestInboxFoldedOmitDelta(t *testing.T) {
	s := assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}})
	now := time.Now().UTC()
	in := foldedTestItem("moves into noise", connectorwire.TierAction, now)
	out := foldedTestItem("moves out of noise", connectorwire.TierNoise, now)
	collectFoldedTestItems(t, s, in, out)
	get := func(omit, since string) foldedPage {
		t.Helper()
		return request[foldedPage](t, s, "GET", foldedListPath+omit+"&since="+since, "", "", 200)
	}
	const omit = "&folded=omit"
	first, full := get(omit, "0"), get("", "0")
	if first.Delta || full.Delta || first.Cursor == "" || full.Cursor == "" || first.Cursor == full.Cursor ||
		len(first.Items) != 1 || len(full.Items) != 2 {
		t.Fatalf("initial shapes: omit %+v, full %+v", first, full)
	}
	visible := readFoldedRow(t, first.Items[0])
	if visible.Title != in.Title {
		t.Fatalf("initial visible row: %s", first.Items[0])
	}

	in.Tier, out.Tier = connectorwire.TierNoise, connectorwire.TierFYI
	collectFoldedTestItems(t, s, in, out)
	delta := get(omit, first.Cursor)
	if !delta.Delta || len(delta.Removed) != 1 || delta.Removed[0].ID != visible.ID || len(delta.Items) != 1 {
		t.Fatalf("folding delta: %+v", delta)
	}
	if added := readFoldedRow(t, delta.Items[0]); added.Title != out.Title || added.DoneAt != nil || added.Status != assistant.StatusFYI {
		t.Fatalf("unfolded row: %s", delta.Items[0])
	}
	if next := get(omit, full.Cursor); next.Delta || len(next.Removed) != 0 || next.Cursor != delta.Cursor || !reflect.DeepEqual(next.Items, delta.Items) {
		t.Fatalf("full cursor used for omit: %+v", next)
	}
	if next := get("", delta.Cursor); next.Delta || len(next.Removed) != 0 || next.Cursor == "" || len(next.Items) != 2 {
		t.Fatalf("omit cursor used for full: %+v", next)
	}
}

// A tab showing the Inbox reads every new folded row. The sidebar in another tab
// keeps getting the same attention list, so its cursor should stay hot.
func TestInboxFoldedOmitDeltaSurvivesFullListChurn(t *testing.T) {
	s := assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}})
	now := time.Now().UTC()
	collectFoldedTestItems(t, s, foldedTestItem("action", connectorwire.TierAction, now))
	get := func(shape, cursor string) foldedPage {
		t.Helper()
		return request[foldedPage](t, s, "GET", foldedListPath+shape+"&since="+cursor, "", "", 200)
	}
	const omit = "&folded=omit"
	first := get(omit, "0")
	if first.Cursor == "" || len(first.Items) != 1 {
		t.Fatalf("missing initial attention list: %+v", first)
	}
	oldest := get("", "0")
	full := oldest
	for i := range inboxview.SnapshotsMax {
		collectFoldedTestItems(t, s, foldedTestItem(fmt.Sprintf("noise-%d", i), connectorwire.TierNoise, now))
		full = get("", full.Cursor)
		if !full.Delta || len(full.Items) != 1 {
			t.Fatalf("round %d: expected one new folded row, got %+v", i, full)
		}
		if d := get(omit, first.Cursor); !d.Delta || d.Cursor != first.Cursor || len(d.Items)+len(d.Removed) != 0 {
			t.Fatalf("round %d: reused attention cursor returned delta=%v, items=%d", i, d.Delta, len(d.Items))
		}
	}
	// Capacity is still bounded. A cold cursor must yield a full, usable replacement.
	replaced := get("", oldest.Cursor)
	if replaced.Delta || replaced.Cursor != full.Cursor || !reflect.DeepEqual(replaced.Items, get("", "0").Items) {
		t.Fatal("evicted cursor did not return the current full list")
	}
	if d := get("", replaced.Cursor); !d.Delta || len(d.Items)+len(d.Removed) != 0 {
		t.Fatal("replacement cursor did not resume deltas")
	}
}
