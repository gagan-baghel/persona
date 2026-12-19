package uiplacementshttp

import (
	"bytes"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestEntryChoicesHaveStableEncodingAndAffectDigest(t *testing.T) {
	baseline := []assistantwire.UIPlacementBucket{{Scope: "global", RegionID: "core/actions", Entries: []assistantwire.UIPlacementEntry{
		web("core/first", pinned), web("core/second", more),
	}}}
	choices := []assistantwire.UIPlacementEntryChoices{
		{Scope: "web:regular", RegionID: "core/actions", ID: "core/second",
			Slots: []assistantwire.UIPlacementSlotID{"right", "left"}, Variants: []assistantwire.UIPlacementEntryVariantID{"ring", "bar"},
			Visibilities: []assistantwire.UIPlacementVisibility{pinned, more}},
		{Scope: "web:regular", RegionID: "core/actions", ID: "core/first", Variants: []assistantwire.UIPlacementEntryVariantID{}},
		{Scope: "global", RegionID: "core/actions", ID: "core/first", Visibilities: []assistantwire.UIPlacementVisibility{pinned}},
	}
	original := encode(t, choices)
	first := recommendation(baseline, choices...)
	if !bytes.Equal(original, encode(t, choices)) {
		t.Fatal("building the recommendation reordered its input")
	}
	if first.Digest == recommendation(baseline).Digest || len(first.EntryChoices) != len(choices) {
		t.Fatal("entry choices did not contribute to the recommendation")
	}
	slices.Reverse(choices[0].Slots)
	slices.Reverse(choices[0].Variants)
	slices.Reverse(choices[0].Visibilities)
	slices.Reverse(choices)
	second := recommendation(baseline, choices...)
	if !bytes.Equal(encode(t, first), encode(t, second)) {
		t.Fatal("declaration order changed the encoded recommendation or its digest")
	}
	for name, change := range map[string]func(*assistantwire.UIPlacementEntryChoices){
		"slot":       func(choice *assistantwire.UIPlacementEntryChoices) { choice.Slots = choice.Slots[:1] },
		"variant":    func(choice *assistantwire.UIPlacementEntryChoices) { choice.Variants = choice.Variants[:1] },
		"visibility": func(choice *assistantwire.UIPlacementEntryChoices) { choice.Visibilities = choice.Visibilities[:1] },
	} {
		changed := slices.Clone(choices)
		change(&changed[2])
		if first.Digest == recommendation(baseline, changed...).Digest {
			t.Errorf("changing a %s choice did not invalidate the preview", name)
		}
	}
	choices[1].Variants = nil
	if first.Digest == recommendation(baseline, choices...).Digest {
		t.Fatal("explicitly empty choices and inherited choices must differ")
	}
}
