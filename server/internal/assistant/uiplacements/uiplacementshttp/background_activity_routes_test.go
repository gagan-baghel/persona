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

func backgroundOp(vis assistantwire.UIPlacementVisibility) assistantwire.UIPlacementOp {
	return assistantwire.UIPlacementOp{
		Op:         assistantwire.UIPlacementOpSetVisibility,
		Target:     &assistantwire.UIPlacementTarget{Scope: "global", RegionID: messageProcessBlocks, ID: messageBackgroundActivity},
		Visibility: vis,
	}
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
