package assistantwire_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestExternalWatchRoutesAndEventWire(t *testing.T) {
	for _, route := range []string{
		assistantwire.ExternalWatchesListRoute,
		assistantwire.ExternalWatchesPauseRoute,
		assistantwire.ExternalWatchesResumeRoute,
		assistantwire.ExternalWatchesDeleteRoute,
	} {
		if !slices.Contains(assistantwire.Routes, route) {
			t.Errorf("assistantwire.Routes missing %q", route)
		}
	}

	evRaw, err := json.Marshal(assistantwire.ExternalWatchesChangedEvent{
		Type: assistantwire.EventExternalWatchesChanged,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(evRaw) != `{"type":"assistant_watches"}` {
		t.Fatalf("event JSON = %s, want %s", evRaw, `{"type":"assistant_watches"}`)
	}

	now := time.Date(2026, 12, 4, 8, 30, 0, 0, time.UTC)
	resp := assistantwire.ExternalWatchListResponse{
		Watches: []assistantwire.ExternalWatchView{{
			ID:              "watch_01",
			Title:           "Alice emails",
			Source:          "mail",
			SourceLabel:     "Mail",
			Senders:         []string{"alice@example.com"},
			MatchSummary:    "Mail · From alice@example.com",
			OnMatch:         assistantwire.ExternalWatchActionNotify,
			OnMatchLabel:    "Notify me directly",
			OneShot:         false,
			LifecycleLabel:  "Always on until turned off",
			Status:          assistantwire.ExternalWatchActive,
			StatusLabel:     "Watching",
			TriggerCount:    2,
			LastTriggeredAt: now,
			CreatedAt:       now,
			UpdatedAt:       now,
		}},
		Counts: assistantwire.ExternalWatchCounts{Active: 1, Total: 1},
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var decoded assistantwire.ExternalWatchListResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Watches) != 1 || decoded.Watches[0].ID != "watch_01" || decoded.Counts.Active != 1 || decoded.Counts.Total != 1 {
		t.Fatalf("round-trip mismatch: %+v", decoded)
	}
}
