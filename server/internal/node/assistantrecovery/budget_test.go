package assistantrecovery

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The budget-exhausted path must fail closed: when every candidate is used, unavailable, locked or too small, the pure
// selector returns ("", false) so the node shell finishes the turn on the failure card instead of inventing a model.
func TestNextModelBudgetExhaustedFailsClosed(t *testing.T) {
	list := proto.LauncherModels{Models: []proto.AgentModel{
		{ID: "a"}, {ID: "b"}, {ID: "c"},
	}}
	fit := NewFit(0, 0, nil)

	// All candidates already used.
	used := map[string]bool{"a": true, "b": true, "c": true}
	if got, ok := NextModel(list, "a", used, fit); ok || got != "" {
		t.Fatalf("all used: got %q,%v want \"\",false", got, ok)
	}

	// The current model plus every other entry is unavailable (recorded in the used set the shell builds).
	used = map[string]bool{"a": true, "b": true, "c": true}
	if _, ok := NextModel(list, "", used, fit); ok {
		t.Fatal("an empty current with everything used must not select")
	}

	// A locked launcher catalog never offers a fallback.
	locked := proto.LauncherModels{Locked: "claude", Models: list.Models}
	if _, ok := NextModel(locked, "a", map[string]bool{"a": true}, fit); ok {
		t.Fatal("a locked catalog must fail closed")
	}
}

func TestNextModelSkipsUnavailableAndWindowTooSmall(t *testing.T) {
	list, windows := recordedFallbackList()
	fit := NewFit(WindowNeed(193884), 1000000, windows)
	// Every model that can hold the conversation is marked used/unavailable; the remaining 272k entry is too small
	// for the 242k need once the 194k request is window-adjusted... (272k does hold it, so mark it too).
	used := map[string]bool{
		"big-1m": true, "wide-2m": true, "wide-2m-reasoning": true, "earlier-1m": true, "earlier-272k": true,
	}
	if got, ok := NextModel(list, "big-1m", used, fit); ok || got != "" {
		t.Fatalf("holding models exhausted: got %q,%v want fail-closed", got, ok)
	}
	// The same set without the 272k entry selects it because it still holds the adjusted need.
	used2 := map[string]bool{"big-1m": true, "wide-2m": true, "wide-2m-reasoning": true, "earlier-1m": true}
	if got, ok := NextModel(list, "big-1m", used2, fit); !ok || got != "earlier-272k" {
		t.Fatalf("the 272k entry should still hold the adjusted need: got %q,%v", got, ok)
	}
}

func TestUnavailableLookupFailClosed(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Minute)
	unavailable := map[string]time.Time{
		UnavailableKey("L", "gone"):     future,
		UnavailableKey("L", "expired"):  past,
		UnavailableKey("OTHER", "gone"): future,
		UnavailableKey("L", "gone[1m]"): future,
	}

	// The plain and [1m] spellings both resolve the same model.
	if ok, expired := UnavailableLookup(unavailable, "L", "gone", ContextMarkerSuffix, now); !ok {
		t.Fatal("an unexpired record for the model must be unavailable")
	} else if len(expired) != 0 {
		t.Fatalf("unexpected expired keys: %v", expired)
	}
	// A record on another launcher does not count.
	if ok, _ := UnavailableLookup(unavailable, "OTHER", "gone", ContextMarkerSuffix, now); !ok {
		t.Fatal("the OTHER launcher record should match OTHER")
	}
	if ok, _ := UnavailableLookup(unavailable, "L", "different", ContextMarkerSuffix, now); ok {
		t.Fatal("a model without a record is available")
	}
	// Expired records are reported for deletion and do not block.
	ok, expired := UnavailableLookup(unavailable, "L", "expired", ContextMarkerSuffix, now)
	if ok {
		t.Fatal("an expired record must not block selection")
	}
	if len(expired) != 1 || expired[0] != UnavailableKey("L", "expired") {
		t.Fatalf("want the expired key reported, got %v", expired)
	}
}

func TestDropUnavailableKeysIsPure(t *testing.T) {
	now := time.Now()
	unavailable := map[string]time.Time{
		UnavailableKey("L", "configured"): now.Add(time.Hour),
		UnavailableKey("L", "probe-from"): now.Add(time.Hour),
		UnavailableKey("L", "other"):      now.Add(time.Hour),
		UnavailableKey("M", "configured"): now.Add(time.Hour),
	}
	marker := &proto.ModelRecovery{From: "configured", ProbeFrom: "probe-from"}
	drop := DropUnavailableKeys(unavailable, "L", "configured", marker)
	want := map[string]bool{
		UnavailableKey("L", "configured"): true,
		UnavailableKey("L", "probe-from"): true,
	}
	if len(drop) != len(want) {
		t.Fatalf("drop %v, want %v", drop, want)
	}
	for _, k := range drop {
		if !want[k] {
			t.Fatalf("unexpected key %q", k)
		}
	}
	// The map is not mutated by the pure selection.
	if len(unavailable) != 4 {
		t.Fatalf("DropUnavailableKeys mutated the map: %d entries", len(unavailable))
	}
}
