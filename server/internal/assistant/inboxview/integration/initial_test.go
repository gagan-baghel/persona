package integration_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestInitialInboxCatchUp(t *testing.T) {
	s := assistant.New(assistant.Options{Hub: testHub{}, Modules: []modapi.Module{}})
	at := time.Now().UTC()
	var rows []connectorwire.InboxThing
	for i := 0; i < 60; i++ {
		rows = append(rows, foldedTestItem(fmt.Sprintf("update %02d", i), connectorwire.TierFYI, at))
	}
	// Older than any other item but still belongs on the first screen.
	action := foldedTestItem("approval", connectorwire.TierAction, at.Add(-time.Hour))
	rows = append(rows, action)
	collectFoldedTestItems(t, s, rows...)
	type page struct {
		foldedPage
		Partial bool `json:"partial"`
	}
	get := func(q string) page { return request[page](t, s, "GET", foldedListPath+q, "", "full", 200) }
	first := get("&since=0&first=50")
	if !first.Partial || first.Cursor == "" || first.Delta || len(first.Items) != 50 {
		t.Fatalf("first page partial=%v delta=%v rows=%d", first.Partial, first.Delta, len(first.Items))
	}
	snapshot := func(items []json.RawMessage) map[string]string {
		seen := map[string]string{}
		for _, raw := range items {
			id := readFoldedRow(t, raw).ID
			if seen[id] != "" {
				t.Fatal("duplicate item", id)
			}
			seen[id] = string(raw)
		}
		return seen
	}
	held := snapshot(first.Items)
	last := readFoldedRow(t, first.Items[49])
	if last.Title != "approval" {
		t.Fatalf("missing older action: %s", last.Title)
	}
	if !slices.EqualFunc(first.Items, get("&first=50&since=0").Items, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
		t.Fatal("unstable order at equal timestamps")
	}
	for _, q := range []string{"&since=0", "&since=&first=50", "&since=0&first=1", "&since=0&first=50&folded=omit", "&since=0&first=50&chain=last"} {
		if all := get(q); all.Partial || len(all.Items) != len(rows) {
			t.Fatalf("partial response for %s", q)
		}
	}
	request[assistant.InboxItem](t, s, "POST", "/api/v1/inbox/"+last.ID+"/done", `{"done":true}`, "full", 200)
	collectFoldedTestItems(t, s, foldedTestItem("new arrival", connectorwire.TierAction, at.Add(time.Minute)))
	follow := get("&since=" + first.Cursor)
	if follow.Partial || !follow.Delta || len(follow.Items) != 13 {
		t.Fatalf("unexpected catch-up partial=%v delta=%v rows=%d", follow.Partial, follow.Delta, len(follow.Items))
	}
	maps.Copy(held, snapshot(follow.Items))
	for _, rm := range follow.Removed {
		delete(held, rm.ID)
	}
	all := get("&since=0")
	if !maps.Equal(held, snapshot(all.Items)) || follow.Cursor != all.Cursor {
		t.Fatal("first + delta must equal a fresh full list")
	}
	if next := get("&since=" + follow.Cursor); !next.Delta || next.Partial || len(next.Items) != 0 {
		t.Fatal("unchanged list should return an empty delta")
	}
}

func TestInitialInboxWholeItemBudget(t *testing.T) {
	big := []byte(strings.Repeat("x", 251000))
	r := inboxview.StartRead(true)
	rowsByID := map[string]*bool{"large": new(false), "later": new(true)}
	inboxview.SelectInitial(r, rowsByID, func(*bool) bool { return true }, func(it *bool) (time.Time, bool) { return time.Time{}, *it })
	kept, _ := r.Fit([]string{"large", "later"}, [][]byte{big, []byte("later")})
	if !slices.Equal(kept, []string{"later"}) {
		t.Fatalf("lost first action: %v", kept)
	}
	ids, rows := inboxview.StartRead(true).Fit([]string{"large", "later"}, [][]byte{big, []byte("later")})
	if len(ids) != 1 || len(rows) != 1 || len(rows[0]) != len(big) {
		t.Fatal("an oversized first row must still be sent intact")
	}
}
