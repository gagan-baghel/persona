package uiplacementshttp

import (
	"bytes"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const indentRegion = "core/navigation.sidebar-conversations"

func TestNegotiatedIndentChoices(t *testing.T) {
	client := composerFixture(t)
	state := client.get(t, presentationPath)
	choices := state.Recommendation.IndentChoices
	if len(choices) != 2 {
		t.Fatalf("expected two Web indentation choices, got %+v", choices)
	}
	for index, scope := range []assistantwire.UIPlacementScope{"web:compact", "web:regular"} {
		want := assistantwire.UIPlacementIndentChoices{
			Scope: scope, RegionID: indentRegion, MaxHeadingUnits: 4, DefaultHeadingUnits: 3,
			MaxRowUnits: 8, DefaultRowUnits: 6, Anchors: []assistantwire.UIPlacementIndentAnchor{"disclosure", "dot"}, DefaultAnchor: "disclosure",
		}
		if !reflect.DeepEqual(choices[index], want) || composerBucket(state.Effective, scope, indentRegion).Indent != nil {
			t.Fatalf("unexpected choices or materialized default for %s: %+v", scope, choices[index])
		}
	}
	reordered := state.Recommendation
	reordered.Digest = ""
	reordered.IndentChoices = slices.Clone(choices)
	slices.Reverse(reordered.IndentChoices)
	if got := withDigest(reordered); !reflect.DeepEqual(got, state.Recommendation) {
		t.Fatal("declaration order changed the recommendation")
	}
	reordered.IndentChoices[0].DefaultRowUnits++
	if withDigest(reordered).Digest == state.Recommendation.Digest {
		t.Fatal("indentation defaults did not invalidate the preview")
	}
}

func TestIndentWritesAndLegacyDowngrade(t *testing.T) {
	client := composerFixture(t)
	state := client.get(t, presentationPath)
	target := assistantwire.UIPlacementTarget{Scope: "web:compact", RegionID: indentRegion}
	set := assistantwire.UIPlacementOp{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{HeadingUnits: new(0), Anchor: "dot"}}
	clear := assistantwire.UIPlacementOp{Op: "clear_override", Target: &target, Leaf: "indent"}
	for _, invalid := range []assistantwire.UIPlacementOp{
		{Op: "set_indent", Target: &target},
		{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{}},
		{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{HeadingUnits: new(5)}},
		{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{RowUnits: new(-1)}},
		{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{RowUnits: new(9)}},
		{Op: "set_indent", Target: &target, Indent: &assistantwire.UIPlacementIndent{Anchor: "future"}},
		{Op: "set_indent", Target: &assistantwire.UIPlacementTarget{Scope: "compact", RegionID: indentRegion}, Indent: set.Indent},
		{Op: "set_indent", Target: &assistantwire.UIPlacementTarget{Scope: target.Scope, RegionID: actionsRegion}, Indent: set.Indent},
		{Op: "set_indent", Target: &assistantwire.UIPlacementTarget{Scope: target.Scope, RegionID: indentRegion, ID: "core/item"}, Indent: set.Indent},
	} {
		client.patch(t, presentationPath, state.Layout.Revision, http.StatusBadRequest, set, invalid)
	}
	if len(client.events) != 0 {
		t.Fatal("an invalid batch triggered an invalidation")
	}
	client.patch(t, legacyPath, state.Layout.Revision, http.StatusBadRequest, set)
	edited := client.patch(t, presentationPath, state.Layout.Revision, http.StatusOK, set)
	client.patch(t, legacyPath, edited.Revision, http.StatusBadRequest, clear)
	legacy := client.get(t, legacyPath)
	if bytes.Contains(encode(t, legacy), []byte(`"indent`)) {
		t.Fatal("legacy GET exposed indentation")
	}
	limit := assistantwire.UIPlacementOp{Op: "set_limit", Target: &target, Limit: new(2)}
	old := client.patch(t, legacyPath, edited.Revision, http.StatusOK, limit)
	if composerBucket(old.Overrides, target.Scope, indentRegion).Indent != nil {
		t.Fatal("legacy receipt exposed indentation")
	}
	view := client.get(t, presentationPath)
	if !reflect.DeepEqual(composerBucket(view.Effective, target.Scope, indentRegion).Indent, set.Indent) {
		t.Fatal("legacy write erased indentation")
	}
	reset := client.patch(t, presentationPath, old.Revision, http.StatusOK, clear)
	bucket := composerBucket(reset.Overrides, target.Scope, indentRegion)
	if bucket.Indent != nil || bucket.Limit == nil || *bucket.Limit != 2 {
		t.Fatalf("reset changed another leaf: %+v", bucket)
	}
}
