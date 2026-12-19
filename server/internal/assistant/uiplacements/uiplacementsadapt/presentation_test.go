package uiplacementsadapt_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/uiplacements/uiplacementsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func presentationCatalog() assistantwire.UIPlacementRecommendation {
	return assistantwire.UIPlacementRecommendation{
		Digest: "preview",
		Baseline: []assistantwire.UIPlacementBucket{{
			Scope: "global", RegionID: "core/actions", Variant: "dense",
			Entries: []assistantwire.UIPlacementEntry{{
				ID: "core/item", Binding: &assistantwire.UIPlacementBinding{Hosts: []string{"web"}},
				Visibility: "pinned", Slot: "bottom", Variant: "bar",
			}},
		}},
		EntryChoices: []assistantwire.UIPlacementEntryChoices{{
			Scope: "web:regular", RegionID: "core/actions", ID: "core/item",
			Slots:        []assistantwire.UIPlacementSlotID{"bottom", "inline"},
			Variants:     []assistantwire.UIPlacementEntryVariantID{"bar", "ring"},
			Visibilities: []assistantwire.UIPlacementVisibility{"pinned", "more"},
		}},
	}
}

func TestPresentationBatchAdoptsOnlyConfirmedLeaves(t *testing.T) {
	rec := presentationCatalog()
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", nil)
	if err != nil {
		t.Fatal(err)
	}
	current.EntryPresentation = true
	target := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: "core/actions", ID: "core/item"}
	adopt := func(revision assistantwire.UIPlacementRevision, leaf assistantwire.UIPlacementLeaf) assistantwire.UIPlacementOp {
		return assistantwire.UIPlacementOp{Op: "adopt_recommendation", Revision: revision, RecommendationDigest: rec.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{Target: target, Leaf: leaf}}}
	}
	var variant assistantwire.UIPlacementOp
	if err := json.Unmarshal([]byte(`{"op":"set_entry_variant","target":{"scope":"web:regular","region_id":"core/actions","id":"core/item"},"variant":"ring"}`), &variant); err != nil {
		t.Fatal(err)
	}
	edited := patchLayout(t, current, rec, "second", adopt("first", "binding"),
		assistantwire.UIPlacementOp{Op: "set_slot", Target: &target, Slot: "inline"}, variant,
		assistantwire.UIPlacementOp{Op: "set_visibility", Target: &target, Visibility: "more"})
	entry := edited.Receipt.Layout.Baseline[0].Entries[0]
	if entry.Binding == nil || entry.Visibility != "pinned" || entry.Slot != "" || entry.Variant != "" {
		t.Fatalf("binding adopted unrelated leaves: %+v", entry)
	}
	if got := edited.Receipt.Layout.Overrides[0].Entries[0]; got.Slot != "inline" || got.Variant != "ring" || got.Visibility != "more" {
		t.Fatalf("incomplete edit: %+v", got)
	}
	slot := patchLayout(t, edited, rec, "third", adopt("second", "slot"))
	base, override := slot.Receipt.Layout.Baseline[0].Entries[0], slot.Receipt.Layout.Overrides[0].Entries[0]
	if base.Slot != "bottom" || base.Variant != "" || override.Slot != "" || override.Variant != "ring" || override.Visibility != "more" {
		t.Fatalf("slot adoption changed another leaf: %s", slot.Stored)
	}
	style := patchLayout(t, slot, rec, "fourth", adopt("third", "entry_variant"), adopt("third", "binding"))
	base, override = style.Receipt.Layout.Baseline[0].Entries[0], style.Receipt.Layout.Overrides[0].Entries[0]
	if base.Slot != "bottom" || base.Variant != "bar" || override.Variant != "" || override.Visibility != "more" || style.Receipt.Layout.Baseline[0].Variant != "" {
		t.Fatalf("entry variant adoption changed another leaf: %s", style.Stored)
	}
}

func TestClearPresentationPreservesUnknownFieldsByID(t *testing.T) {
	rec := presentationCatalog()
	current := uiplacementsadapt.Record{EntryPresentation: true, Stored: json.RawMessage(`{
		"owner":{"kind":"hub_public","hub_scope":"example-hub","manager_id":"layout-manager"},"revision":"first",
		"baseline":[{"scope":"global","region_id":"core/actions","entries":[{"id":"core/item","binding":{"hosts":["web"],"future":1},"visibility":"pinned","slot":"bottom","variant":"bar"}]}],
		"overrides":[{"scope":"web:regular","region_id":"core/actions","variant":"dense","entries":[
			{"id":"core/item","slot":"inline","variant":"ring","future":{"payload":42}}, {"id":"core/other","future":"other"}]}]}`)}
	target := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: "core/actions", ID: "core/item"}
	clearSlot := assistantwire.UIPlacementOp{Op: "clear_override", Target: &target, Leaf: "slot"}
	clearVariant := assistantwire.UIPlacementOp{Op: "clear_override", Target: &target, Leaf: "entry_variant"}
	first := patchLayout(t, current, rec, "second", clearSlot)
	want := rec.Baseline[0]
	want.Entries = slices.Clone(want.Entries)
	want.Scope = target.Scope
	want.Entries[0].Variant = "ring"
	projectionFixture{Scope: target.Scope, Projection: []assistantwire.UIPlacementBucket{want}}.check(t, first, rec)
	second := patchLayout(t, first, rec, "third", clearVariant)
	state, err := uiplacementsadapt.Read(second, rec)
	if err != nil || !reflect.DeepEqual(state.Layout, second.Receipt.Layout) {
		t.Fatalf("receipt differs from stored layout: %+v, %v", state.Layout, err)
	}
	matchJSON(t, second.Stored, json.RawMessage(`{
		"owner":{"kind":"hub_public","hub_scope":"example-hub","manager_id":"layout-manager"},"revision":"third",
		"baseline":[{"scope":"global","region_id":"core/actions","entries":[{"id":"core/item","binding":{"hosts":["web"],"future":1},"visibility":"pinned","slot":"bottom","variant":"bar"}]}],
		"overrides":[{"scope":"web:regular","region_id":"core/actions","variant":"dense","entries":[
			{"id":"core/item","future":{"payload":42}}, {"id":"core/other","future":"other"}]}]}`))
	plain, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", rec.Baseline)
	if err != nil {
		t.Fatal(err)
	}
	plain.EntryPresentation = true
	reset := patchLayout(t, plain, rec, "second",
		assistantwire.UIPlacementOp{Op: "set_slot", Target: &target, Slot: "inline"},
		assistantwire.UIPlacementOp{Op: "set_visibility", Target: &target, Visibility: "more"}, clearSlot,
		assistantwire.UIPlacementOp{Op: "clear_override", Target: &target, Leaf: "visibility"})
	for _, bucket := range reset.Receipt.Layout.Overrides {
		if len(bucket.Entries) != 0 {
			t.Fatalf("clear left an ID-only entry: %s", reset.Stored)
		}
	}
}

func TestInvalidEntryChoicesDoNotCreateAnAmbiguousCatalog(t *testing.T) {
	rec := presentationCatalog()
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", rec.Baseline)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []assistantwire.UIPlacementEntryChoices{
		rec.EntryChoices[0],
		{Scope: "global", RegionID: "core/actions"},
		{Scope: "global", RegionID: "core/actions", ID: "core/item", Slots: []assistantwire.UIPlacementSlotID{""}},
		{Scope: "global", RegionID: "core/actions", ID: "core/item", Variants: []assistantwire.UIPlacementEntryVariantID{""}},
	} {
		catalog := rec
		catalog.EntryChoices = append(rec.EntryChoices, invalid)
		if _, err := uiplacementsadapt.Read(current, catalog); err == nil {
			t.Errorf("accepted invalid declaration: %+v", invalid)
		}
	}
}

func entryVariantPointer(value assistantwire.UIPlacementEntryVariantID) *assistantwire.UIPlacementEntryVariantID {
	return &value
}

func TestPresentationRejectsEntireBatch(t *testing.T) {
	rec := presentationCatalog()
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", rec.Baseline)
	if err != nil {
		t.Fatal(err)
	}
	entry := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: "core/actions", ID: "core/item"}
	region := assistantwire.UIPlacementTarget{Scope: entry.Scope, RegionID: entry.RegionID}
	other := assistantwire.UIPlacementTarget{Scope: "ios:regular", RegionID: entry.RegionID, ID: entry.ID}
	valid := assistantwire.UIPlacementOp{Op: "set_slot", Target: &entry, Slot: "inline"}
	for name, invalid := range map[string]assistantwire.UIPlacementOp{
		"protected visibility":   {Op: "set_visibility", Target: &entry, Visibility: "hidden"},
		"unlisted slot":          {Op: "set_slot", Target: &entry, Slot: "outside"},
		"empty slot":             {Op: "set_slot", Target: &entry},
		"unlisted variant":       {Op: "set_entry_variant", Target: &entry, EntryVariant: entryVariantPointer("dense")},
		"missing variant":        {Op: "set_entry_variant", Target: &entry},
		"empty variant":          {Op: "set_entry_variant", Target: &entry, EntryVariant: entryVariantPointer("")},
		"region slot":            {Op: "set_slot", Target: &region, Slot: "inline"},
		"entry as region":        {Op: "set_variant", Target: &entry, Variant: "dense"},
		"region as entry":        {Op: "set_entry_variant", Target: &region, EntryVariant: entryVariantPointer("ring")},
		"region clear with ID":   {Op: "clear_override", Target: &entry, Leaf: "variant"},
		"entry clear without ID": {Op: "clear_override", Target: &region, Leaf: "entry_variant"},
		"inapplicable clear":     {Op: "clear_override", Target: &other, Leaf: "slot"},
		"inapplicable adoption": {Op: "adopt_recommendation", Revision: "first", RecommendationDigest: rec.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{Target: other, Leaf: "entry_variant"}}},
		"entry adoption without ID": {Op: "adopt_recommendation", Revision: "first", RecommendationDigest: rec.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{Target: region, Leaf: "slot"}}},
	} {
		t.Run(name, func(t *testing.T) {
			request := assistantwire.UIPlacementPatch{Owner: presentationOwner(), Revision: "first", Operations: []assistantwire.UIPlacementOp{valid, invalid}}
			result, err := uiplacementsadapt.Patch(current, rec, request, "second")
			if err != nil || result.Rejection == nil || result.Rejection.Code != "invalid_operation" || result.Receipt != nil || result.Stored != nil {
				t.Fatalf("expected atomic rejection, got %+v, %v", result, err)
			}
		})
	}
}

func TestEntryChoicesInheritPerLeafAndHonorExplicitEmptyLists(t *testing.T) {
	rec := presentationCatalog()
	rec.EntryChoices[0].Scope = "global"
	rec.EntryChoices = append(rec.EntryChoices, assistantwire.UIPlacementEntryChoices{
		Scope: "web:regular", RegionID: "core/actions", ID: "core/item", Variants: []assistantwire.UIPlacementEntryVariantID{},
	})
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", rec.Baseline)
	if err != nil {
		t.Fatal(err)
	}
	state, err := uiplacementsadapt.Read(current, rec)
	if err != nil || !reflect.DeepEqual(state.Recommendation, rec) || !slices.ContainsFunc(state.Effective, func(bucket assistantwire.UIPlacementBucket) bool {
		return bucket.Scope == "web:regular" && bucket.RegionID == "core/actions"
	}) {
		t.Fatalf("missing choice-only scope or choices: %+v, %v", state, err)
	}
	target := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: "core/actions", ID: "core/item"}
	patchLayout(t, current, rec, "second", assistantwire.UIPlacementOp{Op: "set_slot", Target: &target, Slot: "inline"})
	for _, operation := range []assistantwire.UIPlacementOp{
		{Op: "set_entry_variant", Target: &target, EntryVariant: entryVariantPointer("ring")},
		{Op: "set_visibility", Target: &target, Visibility: "hidden"},
		{Op: "adopt_recommendation", Revision: "first", RecommendationDigest: rec.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{Target: target, Leaf: "entry_variant"}}},
	} {
		request := assistantwire.UIPlacementPatch{Owner: presentationOwner(), Revision: "first", Operations: []assistantwire.UIPlacementOp{operation}}
		result, err := uiplacementsadapt.Patch(current, rec, request, "second")
		if err != nil || result.Rejection == nil || result.Rejection.Code != "invalid_operation" {
			t.Errorf("%s bypassed scoped restrictions: %+v, %v", operation.Op, result, err)
		}
	}
}

func presentationOwner() assistantwire.UIPlacementOwnerRef {
	return assistantwire.UIPlacementOwnerRef{Kind: "hub_public", HubScope: "example-hub", ManagerID: "layout-manager"}
}

func patchLayout(t *testing.T, current uiplacementsadapt.Record, rec assistantwire.UIPlacementRecommendation, next assistantwire.UIPlacementRevision, operations ...assistantwire.UIPlacementOp) uiplacementsadapt.Record {
	t.Helper()
	var layout assistantwire.UIPlacementLayout
	if err := json.Unmarshal(current.Stored, &layout); err != nil {
		t.Fatal(err)
	}
	request := assistantwire.UIPlacementPatch{Owner: layout.Owner, Revision: layout.Revision, Operations: operations}
	updated, err := uiplacementsadapt.Patch(current, rec, request, next)
	if err != nil || updated.Receipt == nil || updated.Rejection != nil {
		t.Fatalf("patch: rejection %v, error %v", updated.Rejection, err)
	}
	return updated
}

func TestIndentInheritsAcrossSheetsAndClearsOnlyTheLocalGrid(t *testing.T) {
	const region = "core/actions"
	target := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: region}
	rec := assistantwire.UIPlacementRecommendation{
		Digest: "preview", Baseline: []assistantwire.UIPlacementBucket{{Scope: "global", RegionID: region}},
		IndentChoices: []assistantwire.UIPlacementIndentChoices{{
			Scope: target.Scope, RegionID: region, MaxHeadingUnits: 4, DefaultHeadingUnits: 3,
			MaxRowUnits: 8, DefaultRowUnits: 6, Anchors: []assistantwire.UIPlacementIndentAnchor{"disclosure", "dot"}, DefaultAnchor: "disclosure",
		}},
	}
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "initial", []assistantwire.UIPlacementBucket{
		{Scope: "global", RegionID: region, Indent: &assistantwire.UIPlacementIndent{HeadingUnits: new(1), RowUnits: new(2), Anchor: "disclosure"}},
		{Scope: "regular", RegionID: region, Indent: &assistantwire.UIPlacementIndent{RowUnits: new(5)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	current.EntryPresentation = true
	set := func(indent assistantwire.UIPlacementIndent) assistantwire.UIPlacementOp {
		return assistantwire.UIPlacementOp{Op: "set_indent", Target: &target, Indent: &indent}
	}
	updated := patchLayout(t, current, rec, "edited", set(assistantwire.UIPlacementIndent{HeadingUnits: new(0)}), set(assistantwire.UIPlacementIndent{Anchor: "dot"}))
	if got := updated.Receipt.Layout.Overrides[0].Indent; got == nil || got.RowUnits != nil {
		t.Fatalf("materialized inherited row units: %+v", got)
	}
	check := func(record uiplacementsadapt.Record, scope assistantwire.UIPlacementScope, heading, row int, anchor assistantwire.UIPlacementIndentAnchor) {
		t.Helper()
		projectionFixture{Scope: scope, Projection: []assistantwire.UIPlacementBucket{{Scope: scope, RegionID: region,
			Indent: &assistantwire.UIPlacementIndent{HeadingUnits: &heading, RowUnits: &row, Anchor: anchor},
		}}}.check(t, record, rec)
	}
	check(updated, "web:regular", 0, 5, "dot")
	check(updated, "web:compact", 1, 2, "disclosure")
	updated.Stored = bytes.Replace(updated.Stored, []byte(`"anchor":"dot"`), []byte(`"anchor":"dot","future":true`), 1)
	reset := patchLayout(t, updated, rec, "reset", assistantwire.UIPlacementOp{Op: "clear_override", Target: &target, Leaf: "indent"})
	if !bytes.Contains(reset.Stored, []byte(`"future":true`)) || reset.Receipt.Layout.Overrides[0].Indent != nil {
		t.Fatalf("lost a newer field or leaked an empty grid: %s", reset.Stored)
	}
	check(reset, "web:regular", 1, 5, "disclosure")
	adopted := patchLayout(t, reset, rec, "adopted", assistantwire.UIPlacementOp{Op: "adopt_recommendation", Revision: "reset", RecommendationDigest: rec.Digest,
		Confirmed: []assistantwire.UIPlacementConfirmation{{Target: target, Leaf: "indent"}}})
	check(adopted, "web:regular", 3, 6, "disclosure")
}

func TestEntryPresentationInheritsEachLeafAcrossSheets(t *testing.T) {
	rec := presentationCatalog()
	baseline := append(rec.Baseline, assistantwire.UIPlacementBucket{
		Scope: "regular", RegionID: "core/actions", Entries: []assistantwire.UIPlacementEntry{{ID: "core/item", Variant: "ring"}},
	})
	current, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, presentationOwner(), "first", baseline)
	if err != nil {
		t.Fatal(err)
	}
	var stored assistantwire.UIPlacementLayout
	if err := json.Unmarshal(current.Stored, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Baseline, baseline) {
		t.Fatalf("initial baseline lost presentation: %s", current.Stored)
	}
	stored.Overrides = []assistantwire.UIPlacementBucket{{
		Scope: "web:regular", RegionID: "core/actions", Entries: []assistantwire.UIPlacementEntry{{ID: "core/item", Slot: "inline"}},
	}}
	current.Stored, err = json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	target := assistantwire.UIPlacementTarget{Scope: "web:regular", RegionID: "core/actions", ID: "core/item"}
	updated := patchLayout(t, current, rec, "second", assistantwire.UIPlacementOp{Op: "set_visibility", Target: &target, Visibility: "more"})
	if entry := updated.Receipt.Layout.Overrides[0].Entries[0]; entry.Variant != "" || entry.Slot != "" || entry.Visibility != "more" {
		t.Fatalf("legacy receipt exposed a presentation leaf: %+v", entry)
	}
	updated.EntryPresentation = true
	for _, sample := range []struct {
		scope      assistantwire.UIPlacementScope
		slot       assistantwire.UIPlacementSlotID
		variant    assistantwire.UIPlacementEntryVariantID
		visibility assistantwire.UIPlacementVisibility
	}{
		{"global", "bottom", "bar", "pinned"},
		{"regular", "bottom", "ring", "pinned"},
		{"web:regular", "inline", "ring", "more"},
	} {
		want := rec.Baseline[0].Entries[0]
		want.Slot, want.Variant, want.Visibility = sample.slot, sample.variant, sample.visibility
		projectionFixture{Scope: sample.scope, Projection: []assistantwire.UIPlacementBucket{{
			Scope: sample.scope, RegionID: target.RegionID, Variant: "dense", Entries: []assistantwire.UIPlacementEntry{want},
		}}}.check(t, updated, rec)
	}
	state, err := uiplacementsadapt.Read(updated, rec)
	if err != nil {
		t.Fatal(err)
	}
	if entry := state.Layout.Overrides[0].Entries[0]; entry.Variant != "" || entry.Slot != "inline" {
		t.Fatalf("old write materialized or erased a leaf: %+v", entry)
	}
}
