package connectorwire

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestHistoryEmptyRetryWithoutCursorsIsNotStart(t *testing.T) {
	// The source is still resolving the requested range. It has no page to deliver yet.
	var page HistoryPage
	if err := json.Unmarshal([]byte(`{"messages":[],"more":false,"deferred":true,"retry":true,"remaining":13}`), &page); err != nil {
		t.Fatal(err)
	}
	if !page.Deferred || !page.Retry || page.Remaining != 13 || page.AtStart() {
		t.Fatalf("empty retry mistaken for the start: %+v", page)
	}
	if page.Advances(HistoryQuery{Before: "9000"}) || page.Advances(HistoryQuery{After: "9000"}) {
		t.Fatal("a retry without cursors must repeat the same query")
	}
}

func TestHistoryRetrySDKContract(t *testing.T) {
	lo, hi := int64(0), int64(1<<40)
	want := wire.ConnectorHistoryPage{Deferred: true, DeferredReason: "incomplete", Fill: "local", Retry: true, Remaining: 1 << 40, ProvenLo: &lo, ProvenHi: &hi}
	if err := wire.Validate("ConnectorHistoryPage", want); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var page HistoryPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if page.ProvenLo == nil || *page.ProvenLo != 0 || page.ProvenHi == nil || *page.ProvenHi != hi || !page.Deferred || !page.Retry || page.Remaining != 1<<40 || page.Fill != "local" || page.DeferredReason != "incomplete" || page.AtStart() {
		t.Fatalf("lost SDK fields: %+v", page)
	}
	if raw, err := json.Marshal(HistoryPage{}); err != nil || string(raw) != "{}" {
		t.Fatalf("legacy page %s: %v", raw, err)
	}
}

func TestHistoryEmptyPageAdvance(t *testing.T) {
	page := HistoryPage{More: true, Older: "older"}
	if page.AtStart() || !page.Advances(HistoryQuery{Before: "newer"}) || page.Advances(HistoryQuery{Before: "older"}) {
		t.Fatal("advancing and stuck empty pages must differ")
	}
	for _, reason := range []string{"local_gap", "unknown-newest-topic", "visibility_excluded"} {
		blocked := HistoryPage{Deferred: true, DeferredReason: reason, More: true, Older: "40", Newer: "60"}
		if blocked.AtStart() || blocked.Advances(HistoryQuery{Before: "50"}) || blocked.Advances(HistoryQuery{After: "50"}) {
			t.Fatalf("message cursors cannot override %q", reason)
		}
	}
	page.Deferred, page.DeferredReason = true, "history_cursor_unknown"
	if !page.Advances(HistoryQuery{}) || page.Advances(HistoryQuery{Around: "5"}) {
		t.Fatal("unproved range")
	}
	page.Retry = true
	if page.Advances(HistoryQuery{}) {
		t.Fatal("a retry must keep its cursor")
	}
	if !(HistoryPage{More: true}).AtStart() {
		t.Fatal("legacy empty page without a cursor")
	}
}

func TestHistoryOptionalWireHints(t *testing.T) {
	for _, order := range []string{"", "desc", "asc", "unknown"} {
		err := wire.Validate("ConnectorHistoryAnchors", HistoryAnchors{MonotonicOrder: order})
		if (err != nil) != (order == "unknown") {
			t.Fatalf("order %q: %v", order, err)
		}
	}
	for _, limit := range []int{-1, 0, 90, 200, 201} {
		m := wire.ConnectorManifest{Protocol: 2, ID: "example", Name: "Example", Capabilities: []string{}, HistoryPageLimit: limit}
		if err := wire.Validate("ConnectorManifest", m); (err != nil) != (limit < 0 || limit > HistoryMost) {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	if wire.Validate("ConnectorHistoryPage", HistoryPage{LocalOnly: true}) != nil ||
		wire.ValidateJSON("ConnectorHistoryPage", []byte(`{"local_only":"true"}`)) == nil {
		t.Fatal("local_only must be a boolean")
	}
}
