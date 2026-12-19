package memoryapp

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

// A bad dimension nulls only itself: the entry stays valid and the other two
// dimensions are mapped normally. Validation never reads the assembly switch,
// so this is the behavior with assistant.memory_applicability on or off.
func TestValidateReportedKeepsEntryAndOtherDimensions(t *testing.T) {
	w := wire.MemoryEntry{
		ID: "qa-independent", Text: "qa: independent dimensions", Status: "active",
		Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{
			{Kind: "project", ID: "bad\x00project"},
		}},
		Who:  &wire.MemoryWho{Mode: "limited", Executors: []string{"leader"}},
		When: &wire.MemoryWhen{Mode: "limited", Start: "2026-12-08"},
	}
	where, who, when, ok, drops := ValidateReported(w)
	if !ok || where != nil {
		t.Fatalf("ok=%v where=%+v, want the entry kept and where nil", ok, where)
	}
	if who == nil || len(who.Executors) != 1 || when == nil || when.Start != "2026-12-08" {
		t.Fatalf("other dimensions lost: who=%+v when=%+v", who, when)
	}
	if drops["where/place_id"] != 1 || len(drops) != 1 {
		t.Fatalf("drops = %v, want where/place_id=1", drops)
	}

	// Two bad dimensions are counted separately and the valid one survives.
	w.Who = &wire.MemoryWho{Mode: "limited", Executors: []string{"unknown-role"}}
	where, who, when, ok, drops = ValidateReported(w)
	if !ok || where != nil || who != nil || when == nil || len(drops) != 2 ||
		drops["where/place_id"] != 1 || drops["who/executor"] != 1 {
		t.Fatalf("two-dimension fallback: ok=%v where=%+v who=%+v when=%+v drops=%v", ok, where, who, when, drops)
	}
}

// An entry-base violation still drops the whole entry before dimensions matter.
func TestValidateReportedBaseRuleStillDropsEntry(t *testing.T) {
	w := wire.MemoryEntry{ID: "qa bad id", Text: "qa: base violation", Status: "active",
		Where: &wire.MemoryWhere{Mode: "any"}}
	if _, _, _, ok, drops := ValidateReported(w); ok || drops != nil {
		t.Fatalf("base violation: ok=%v drops=%v, want whole-entry drop", ok, drops)
	}
}

// Opaque place ids allow the characters real hub coordinates contain. The
// boundary stores the same placeCoord value matching uses.
func TestPlaceIDOpaqueAndNormalized(t *testing.T) {
	valid := []string{
		"persona", "main", "proj-alpha", "Demo App", "  Demo   App  ",
		"qa/project/one", "client@v2", "a+b-sandbox", "#topic", ".dotfiles", "_under",
		"\u793a\u4f8b\u9879\u76ee", strings.Repeat("x", 128),
	}
	for _, id := range valid {
		if !placeIDOK(id) {
			t.Errorf("place id %q should be valid", id)
		}
	}
	invalid := []string{"", "   ", "\u00a0\u2003", "bad\nid", "bad\tid", "bad\x00id", "bad\x7fid", "bad\u0085id",
		strings.Repeat("x", 129)}
	for _, id := range invalid {
		if placeIDOK(id) {
			t.Errorf("place id %q should be invalid", id)
		}
	}

	in := &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{
		Kind: "project", ID: wire.MemoryPlaceID("  Demo / Work@A+#1  "),
	}}}
	out, reason := whereOfReason(in)
	if reason != "" || out == nil || len(out.Places) != 1 {
		t.Fatalf("whereOfReason = %+v %q", out, reason)
	}
	if got := string(out.Places[0].ID); got != "demo / work@a+#1" {
		t.Fatalf("normalized id = %q, want demo / work@a+#1", got)
	}
	if placeCoord(string(out.Places[0].ID)) != "demo / work@a+#1" {
		t.Fatalf("stored id is not already placeCoord-normalized: %q", out.Places[0].ID)
	}
}

// Aggregate formatting is stable and contains only counters.
func TestFormatDropsSorted(t *testing.T) {
	got := FormatDrops(map[string]int{"who/mode": 2, "where/place_id": 3})
	if got != "where/place_id=3 who/mode=2" {
		t.Fatalf("FormatDrops = %q", got)
	}
	if PrefixDrops("qa-source", map[string]int{"where/mode": 1})["qa-source/where/mode"] != 1 {
		t.Fatalf("PrefixDrops did not include the source: %v", got)
	}
}
