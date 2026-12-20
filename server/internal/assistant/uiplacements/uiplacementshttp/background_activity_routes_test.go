package uiplacementshttp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// backgroundRouteFixture wires the real Routes handler to a canonical fold bool through the bridge, mirroring the
// Service composition root without a database or full Assistant.
type backgroundRouteFixture struct {
	mux    *http.ServeMux
	store  *platformtest.MemStore
	owner  assistantwire.UIPlacementOwnerRef
	folded bool
	writes int
	bridge *BackgroundActivityBridge
}

func newBackgroundRouteFixture(t *testing.T) *backgroundRouteFixture {
	t.Helper()
	f := &backgroundRouteFixture{
		mux:    http.NewServeMux(),
		store:  &platformtest.MemStore{},
		folded: true,
		owner:  assistantwire.UIPlacementOwnerRef{Kind: assistantwire.UIPlacementOwnerKindHubPublic, HubScope: "example-hub", ManagerID: "carrier"},
	}
	f.bridge = NewBackgroundActivityBridge(
		func(context.Context) (bool, error) { return f.folded, nil },
		func(_ context.Context, folded bool) error { f.writes++; f.folded = folded; return nil },
	)
	Routes(muxBinder(f.mux), "carrier", func() Store { return f.store },
		func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil,
		WithBackgroundActivityBridge(f.bridge))
	return f
}

func (f *backgroundRouteFixture) get(t *testing.T, path string) assistantwire.UIPlacementState {
	t.Helper()
	return response[assistantwire.UIPlacementState](t, uiPlacementRequest(f.mux, http.MethodGet, path, f.owner.HubScope, "full", nil), http.StatusOK)
}

func (f *backgroundRouteFixture) patch(t *testing.T, path string, revision assistantwire.UIPlacementRevision, status int, ops ...assistantwire.UIPlacementOp) {
	t.Helper()
	body := encode(t, assistantwire.UIPlacementPatch{Owner: f.owner, Revision: revision, Operations: ops})
	w := uiPlacementRequest(f.mux, http.MethodPatch, path, f.owner.HubScope, "full", body)
	if status != http.StatusOK {
		response[assistantwire.UIPlacementRejection](t, w, status)
		return
	}
	response[assistantwire.UIPlacementReceipt](t, w, status)
}

// patchReceipt performs a successful PATCH and returns the receipt so grouped-adoption/undo flows can chain revisions.
func (f *backgroundRouteFixture) patchReceipt(t *testing.T, path string, revision assistantwire.UIPlacementRevision, ops ...assistantwire.UIPlacementOp) assistantwire.UIPlacementReceipt {
	t.Helper()
	body := encode(t, assistantwire.UIPlacementPatch{Owner: f.owner, Revision: revision, Operations: ops})
	w := uiPlacementRequest(f.mux, http.MethodPatch, path, f.owner.HubScope, "full", body)
	return response[assistantwire.UIPlacementReceipt](t, w, http.StatusOK)
}

func backgroundTarget() *assistantwire.UIPlacementTarget {
	return &assistantwire.UIPlacementTarget{Scope: "global", RegionID: messageProcessBlocks, ID: messageBackgroundActivity}
}

func backgroundOp(vis assistantwire.UIPlacementVisibility) assistantwire.UIPlacementOp {
	return assistantwire.UIPlacementOp{
		Op:         assistantwire.UIPlacementOpSetVisibility,
		Target:     backgroundTarget(),
		Visibility: vis,
	}
}

func backgroundClearOp() assistantwire.UIPlacementOp {
	return assistantwire.UIPlacementOp{
		Op:     assistantwire.UIPlacementOpClearOverride,
		Target: backgroundTarget(),
		Leaf:   assistantwire.UIPlacementLeafVisibility,
	}
}

func backgroundAdoptOp(state assistantwire.UIPlacementState) assistantwire.UIPlacementOp {
	return assistantwire.UIPlacementOp{
		Op:                   assistantwire.UIPlacementOpAdoptRecommendation,
		Revision:             state.Layout.Revision,
		RecommendationDigest: state.Recommendation.Digest,
		Confirmed: []assistantwire.UIPlacementConfirmation{{
			Target: *backgroundTarget(), Leaf: assistantwire.UIPlacementLeafVisibility,
		}},
	}
}

// backgroundPinnedThenExpanded drives the canonical bool to expanded through a direct leaf write and returns the fresh
// read state carrying the current revision.
func (f *backgroundRouteFixture) backgroundExpanded(t *testing.T) assistantwire.UIPlacementState {
	t.Helper()
	state := f.get(t, legacyPath)
	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, backgroundOp(pinned))
	if f.folded != false {
		t.Fatalf("setup pinned did not expand canonical: folded=%v", f.folded)
	}
	return f.get(t, legacyPath)
}

func TestBackgroundActivityBridgeRoutesConverge(t *testing.T) {
	f := newBackgroundRouteFixture(t)

	// First GET initializes the row; canonical default folded=true projects hidden and adds no synthetic override.
	state := f.get(t, legacyPath)
	if got := composerEntry(composerBucket(state.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != hidden {
		t.Fatalf("default effective visibility = %q, want hidden", got)
	}
	for _, bucket := range state.Layout.Overrides {
		if bucket.RegionID == messageProcessBlocks {
			t.Fatalf("default folded read must not add overrides: %+v", bucket)
		}
	}

	// Settings side flips the canonical bool to expanded; the next placement read converges to pinned.
	f.folded = false
	state = f.get(t, legacyPath)
	if got := composerEntry(composerBucket(state.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != pinned {
		t.Fatalf("expanded effective visibility = %q, want pinned", got)
	}
	var foundGlobal bool
	for _, bucket := range state.Layout.Overrides {
		if bucket.Scope == "global" && bucket.RegionID == messageProcessBlocks &&
			composerEntry(bucket, messageBackgroundActivity).Visibility == pinned {
			foundGlobal = true
		}
	}
	if !foundGlobal {
		t.Fatalf("expanded read must synthesize a global pinned override: %+v", state.Layout.Overrides)
	}

	// Workbench PATCH hidden writes the canonical bool back to folded=true.
	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, backgroundOp(hidden))
	if f.writes != 1 || f.folded != true {
		t.Fatalf("bridge writes=%d folded=%v, want 1/true", f.writes, f.folded)
	}
	state = f.get(t, legacyPath)
	if got := composerEntry(composerBucket(state.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != hidden {
		t.Fatalf("after hidden patch effective = %q, want hidden", got)
	}

	// PATCH pinned through the negotiated presentation view also converges and is accepted by the closed choice set.
	f.patch(t, presentationPath, state.Layout.Revision, http.StatusOK, backgroundOp(pinned))
	if f.folded != false {
		t.Fatalf("presentation pinned did not write canonical false: %v", f.folded)
	}

	// The three-state "more" is rejected on both views.
	f.patch(t, legacyPath, state.Layout.Revision, http.StatusBadRequest, backgroundOp(more))
	f.patch(t, presentationPath, state.Layout.Revision, http.StatusBadRequest, backgroundOp(more))
	if f.folded != false {
		t.Fatalf("rejected more must not mutate canonical bool: %v", f.folded)
	}

	// An unrelated op still flows without touching the bridge.
}

// A canonical profile write failure after the placement row commits must surface as 503 so the workbench can retry;
// it must not report success for a toggle that did not reach the canonical fold setting.
func TestBackgroundActivityRouteWriteFailureReturnsUnavailable(t *testing.T) {
	mux := http.NewServeMux()
	store := &platformtest.MemStore{}
	owner := assistantwire.UIPlacementOwnerRef{Kind: assistantwire.UIPlacementOwnerKindHubPublic, HubScope: "example-hub", ManagerID: "carrier"}
	bridge := NewBackgroundActivityBridge(
		func(context.Context) (bool, error) { return true, nil },
		func(context.Context, bool) error { return errors.New("settings revision conflict") },
	)
	Routes(muxBinder(mux), "carrier", func() Store { return store },
		func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil,
		WithBackgroundActivityBridge(bridge))

	state := response[assistantwire.UIPlacementState](t, uiPlacementRequest(mux, http.MethodGet, legacyPath, owner.HubScope, "full", nil), http.StatusOK)
	body := encode(t, assistantwire.UIPlacementPatch{Owner: owner, Revision: state.Layout.Revision,
		Operations: []assistantwire.UIPlacementOp{backgroundOp(pinned)}})
	w := uiPlacementRequest(mux, http.MethodPatch, legacyPath, owner.HubScope, "full", body)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("bridge write failure status = %d, want 503: %s", w.Code, w.Body.String())
	}
}

// clear_override must converge the canonical fold bool from the committed result, not only direct set_visibility.
func TestBackgroundActivityClearOverrideSyncsCanonical(t *testing.T) {
	f := newBackgroundRouteFixture(t)
	state := f.backgroundExpanded(t)
	writes := f.writes

	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, backgroundClearOp())
	if f.writes != writes+1 || f.folded != true {
		t.Fatalf("clear sync writes=%d (base %d) folded=%v, want +1/true", f.writes, writes, f.folded)
	}
	// The next read must stay folded rather than being overwritten by the stale canonical value.
	after := f.get(t, legacyPath)
	if got := composerEntry(composerBucket(after.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != hidden {
		t.Fatalf("post-clear effective = %q, want hidden", got)
	}
}

// adopt_recommendation must sync the canonical bool to the adopted committed visibility.
func TestBackgroundActivityAdoptRecommendationSyncsCanonical(t *testing.T) {
	f := newBackgroundRouteFixture(t)
	state := f.backgroundExpanded(t)
	writes := f.writes

	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, backgroundAdoptOp(state))
	if f.writes != writes+1 || f.folded != true {
		t.Fatalf("adopt sync writes=%d (base %d) folded=%v, want +1/true", f.writes, writes, f.folded)
	}
	after := f.get(t, legacyPath)
	if got := composerEntry(composerBucket(after.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != hidden {
		t.Fatalf("post-adopt effective = %q, want hidden", got)
	}
}

// undo_grouped_adoption restores the pre-adoption (expanded) row and must sync canonical back to expanded.
func TestBackgroundActivityUndoGroupedAdoptionSyncsCanonical(t *testing.T) {
	f := newBackgroundRouteFixture(t)
	state := f.backgroundExpanded(t)

	adopted := f.patchReceipt(t, legacyPath, state.Layout.Revision, backgroundAdoptOp(state))
	if f.folded != true {
		t.Fatalf("adopt should fold to hidden: folded=%v", f.folded)
	}
	if adopted.ProtectedUndo == nil || adopted.ProtectedUndo.Revision != adopted.Layout.Revision {
		t.Fatalf("adoption receipt must carry a protected undo: %+v", adopted.ProtectedUndo)
	}

	writes := f.writes
	undo := assistantwire.UIPlacementOp{
		Op:       assistantwire.UIPlacementOpUndoGroupedAdoption,
		Revision: adopted.Layout.Revision,
	}
	f.patch(t, legacyPath, adopted.Layout.Revision, http.StatusOK, undo)
	if f.writes != writes+1 || f.folded != false {
		t.Fatalf("undo sync writes=%d (base %d) folded=%v, want +1/false", f.writes, writes, f.folded)
	}
	after := f.get(t, legacyPath)
	if got := composerEntry(composerBucket(after.Effective, "global", messageProcessBlocks), messageBackgroundActivity).Visibility; got != pinned {
		t.Fatalf("post-undo effective = %q, want pinned", got)
	}
}

// A reorder (move_before) that merely targets the background leaf must not sync the canonical fold bool. When the
// canonical value was changed out of band after the stored visibility override went stale, a predicate that matched
// any op carrying the leaf target would write the stale stored visibility back and clobber the out-of-band choice.
func TestBackgroundActivityReorderDoesNotClobberOutOfBandCanonical(t *testing.T) {
	f := newBackgroundRouteFixture(t)
	state := f.backgroundExpanded(t) // stored leaf + canonical both pinned/expanded (folded=false)

	// Another surface folds canonical to hidden without updating the stored pinned override.
	f.folded = true
	writes := f.writes

	reorder := assistantwire.UIPlacementOp{
		Op:       assistantwire.UIPlacementOpMoveBefore,
		Target:   backgroundTarget(),
		BeforeID: "core/message.thinking-block",
	}
	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, reorder)

	if f.writes != writes {
		t.Fatalf("reorder triggered %d bridge writes, want 0", f.writes-writes)
	}
	if f.folded != true {
		t.Fatalf("reorder clobbered out-of-band canonical fold to %v, want true", f.folded)
	}
}

// The intent predicate must distinguish explicit visibility choices from merely targeting the managed leaf.
func TestBackgroundActivityVisibilityTouchedClassification(t *testing.T) {
	bg := backgroundTarget()
	other := &assistantwire.UIPlacementTarget{Scope: "global", RegionID: messageProcessBlocks, ID: "core/message.thinking-block"}
	cases := []struct {
		name string
		op   assistantwire.UIPlacementOp
		want bool
	}{
		{"set visibility on leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpSetVisibility, Target: bg, Visibility: hidden}, true},
		{"set visibility on other leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpSetVisibility, Target: other, Visibility: hidden}, false},
		{"clear visibility leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpClearOverride, Target: bg, Leaf: assistantwire.UIPlacementLeafVisibility}, true},
		{"clear whole override", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpClearOverride, Target: bg}, true},
		{"clear order leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpClearOverride, Target: bg, Leaf: assistantwire.UIPlacementLeafOrder}, false},
		{"clear slot leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpClearOverride, Target: bg, Leaf: assistantwire.UIPlacementLeafSlot}, false},
		{"move before leaf", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpMoveBefore, Target: bg, BeforeID: "core/message.thinking-block"}, false},
		{"adopt visibility confirmation", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpAdoptRecommendation, Confirmed: []assistantwire.UIPlacementConfirmation{{Target: *bg, Leaf: assistantwire.UIPlacementLeafVisibility}}}, true},
		{"adopt order confirmation", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpAdoptRecommendation, Confirmed: []assistantwire.UIPlacementConfirmation{{Target: *bg, Leaf: assistantwire.UIPlacementLeafOrder}}}, false},
		{"adopt other target visibility", assistantwire.UIPlacementOp{Op: assistantwire.UIPlacementOpAdoptRecommendation, Confirmed: []assistantwire.UIPlacementConfirmation{{Target: *other, Leaf: assistantwire.UIPlacementLeafVisibility}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := backgroundActivityVisibilityTouched([]assistantwire.UIPlacementOp{tc.op}); got != tc.want {
				t.Fatalf("backgroundActivityVisibilityTouched = %v, want %v", got, tc.want)
			}
		})
	}
}

// An unrelated layout edit must not write the canonical fold bool, even when canonical was changed out of band and
// the stored placement leaf still shows the default.
func TestBackgroundActivityUnrelatedOpDoesNotSyncCanonical(t *testing.T) {
	f := newBackgroundRouteFixture(t)
	state := f.get(t, legacyPath)
	// Another surface expanded the canonical bool without a stored leaf override.
	f.folded = false
	writes := f.writes

	thinking := assistantwire.UIPlacementOp{
		Op:         assistantwire.UIPlacementOpSetVisibility,
		Target:     &assistantwire.UIPlacementTarget{Scope: "global", RegionID: messageProcessBlocks, ID: "core/message.thinking-block"},
		Visibility: hidden,
	}
	f.patch(t, legacyPath, state.Layout.Revision, http.StatusOK, thinking)
	if f.writes != writes {
		t.Fatalf("unrelated op triggered %d bridge writes, want 0", f.writes-writes)
	}
	if f.folded != false {
		t.Fatalf("unrelated op clobbered canonical fold to %v, want false", f.folded)
	}
}
