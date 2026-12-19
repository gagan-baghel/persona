package uiplacementshttp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPublicWebRecommendationKeepsAcceptedLayoutUntilScopedAdoption(t *testing.T) {
	const (
		hub                                             = "example-hub"
		conversations assistantwire.UIPlacementRegionID = "core/navigation.sidebar-conversations"
		hoverCard     assistantwire.UIPlacementRegionID = "core/navigation.sidebar-hover-card"
		processBlocks assistantwire.UIPlacementRegionID = "core/message.process-blocks"
		regular       assistantwire.UIPlacementScope    = "web:regular"
		compact       assistantwire.UIPlacementScope    = "web:compact"
		create        assistantwire.UIPlacementID       = "core/navigation.conversation-create"
		display       assistantwire.UIPlacementID       = "core/navigation.conversation-display"
	)
	accepted := assistantwire.UIPlacementLayout{
		Owner:    assistantwire.UIPlacementOwnerRef{Kind: assistantwire.UIPlacementOwnerKindHubPublic, HubScope: hub, ManagerID: "carrier"},
		Revision: "accepted-before-web-expansion",
		Baseline: []assistantwire.UIPlacementBucket{
			{Scope: "global", RegionID: conversations, Limit: new(5), Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement(display, "pinned", "web"),
				hostedPlacement(create, "pinned", "web"),
				hostedPlacement("core/navigation.conversation-status-counts", "pinned", "web"),
				hostedPlacement("core/navigation.conversation-hover-card", "pinned", "web"),
				hostedPlacement("core/navigation.conversation-view-all", "pinned", "web"),
			}},
			{Scope: "global", RegionID: ConversationHeader, Limit: new(4), Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement(conversationFiles, "pinned", "web", "android", "ios"),
			}},
		},
		Overrides: []assistantwire.UIPlacementBucket{{
			Scope: regular, RegionID: conversations, Limit: new(3),
			Entries: []assistantwire.UIPlacementEntry{{ID: create, Visibility: "hidden"}},
			Order:   []assistantwire.UIPlacementID{create, display},
		}},
	}
	store := &platformtest.MemStore{}
	key := settingKey(accepted.Owner)
	original := encode(t, accepted)
	store.SetRaw(key, original)
	mux := http.NewServeMux()
	var published []assistantwire.UIPlacementInvalidation
	Routes(muxBinder(mux), "carrier", func() Store { return store }, func(_ context.Context, event assistantwire.UIPlacementInvalidation) {
		published = append(published, event)
	}, nil)
	get := func() assistantwire.UIPlacementState {
		t.Helper()
		return response[assistantwire.UIPlacementState](t,
			uiPlacementRequest(mux, http.MethodGet, assistantwire.UIPlacementsPath, hub, "full", nil), http.StatusOK)
	}
	checkOriginal := func() {
		t.Helper()
		if raw, _ := store.Raw(key); !bytes.Equal(raw, original) {
			t.Fatal("the accepted layout was rewritten")
		}
	}

	before := get()
	checkOriginal()
	patch := assistantwire.UIPlacementPatch{Owner: accepted.Owner, Revision: accepted.Revision, Operations: []assistantwire.UIPlacementOp{{
		Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: accepted.Revision, RecommendationDigest: recommendation(accepted.Baseline).Digest,
		Confirmed: []assistantwire.UIPlacementConfirmation{
			{Target: assistantwire.UIPlacementTarget{Scope: regular, RegionID: conversations, ID: "core/navigation.conversation-row-machine"}, Leaf: assistantwire.UIPlacementLeafBinding},
			{Target: assistantwire.UIPlacementTarget{Scope: compact, RegionID: hoverCard, ID: "core/navigation.hover-preview"}, Leaf: assistantwire.UIPlacementLeafBinding},
			{Target: assistantwire.UIPlacementTarget{Scope: compact, RegionID: processBlocks, ID: "core/message.work-steps"}, Leaf: assistantwire.UIPlacementLeafBinding},
		},
	}}}
	send := func() *httptest.ResponseRecorder {
		t.Helper()
		return uiPlacementRequest(mux, http.MethodPatch, assistantwire.UIPlacementsPath, hub, "full", encode(t, patch))
	}
	rejected := response[assistantwire.UIPlacementRejection](t, send(), http.StatusConflict)
	if rejected.Code != assistantwire.UIPlacementRejectCodeRecommendationConflict || !rejected.Reread || len(published) != 0 {
		t.Fatalf("stale recommendation produced rejection %+v and %d invalidations", rejected, len(published))
	}
	checkOriginal()

	patch.Operations[0].RecommendationDigest = before.Recommendation.Digest
	receipt := response[assistantwire.UIPlacementReceipt](t, send(), http.StatusOK)
	after := get()
	if after.Layout.Revision == before.Layout.Revision || after.Layout.Revision != receipt.Layout.Revision ||
		len(published) != 1 || published[0].Revision != after.Layout.Revision ||
		!slices.Equal(published[0].Scopes, []assistantwire.UIPlacementScope{regular, compact}) {
		t.Fatalf("adoption did not commit and invalidate the confirmed scopes: revision %q, receipt %q, invalidations %+v",
			after.Layout.Revision, receipt.Layout.Revision, published)
	}
	if !reflect.DeepEqual(after.Layout.Overrides, accepted.Overrides) {
		t.Fatal("adoption changed the saved visibility, order or limit overrides")
	}

	oldOrder := []string{
		"core/navigation.conversation-create=hidden", "core/navigation.conversation-display=pinned",
		"core/navigation.conversation-status-counts=pinned", "core/navigation.conversation-hover-card=pinned",
		"core/navigation.conversation-view-all=pinned",
	}
	for _, tc := range []struct {
		scope         assistantwire.UIPlacementScope
		region        assistantwire.UIPlacementRegionID
		before, after []string
	}{
		{regular, conversations, oldOrder, append(slices.Clone(oldOrder), "core/navigation.conversation-row-machine=pinned")},
		{compact, hoverCard, nil, []string{"core/navigation.hover-preview=pinned"}},
		{compact, processBlocks, nil, []string{"core/message.work-steps=pinned"}},
	} {
		if got := placementsOn(before.Effective, tc.scope, tc.region, "web"); !slices.Equal(got, tc.before) {
			t.Errorf("%s %s before adoption = %v, want %v", tc.scope, tc.region, got, tc.before)
		}
		if got := placementsOn(after.Effective, tc.scope, tc.region, "web"); !slices.Equal(got, tc.after) {
			t.Errorf("%s %s after adoption = %v, want %v", tc.scope, tc.region, got, tc.after)
		}
	}
	unconfirmed := func(buckets []assistantwire.UIPlacementBucket) []assistantwire.UIPlacementBucket {
		return slices.DeleteFunc(slices.Clone(buckets), func(bucket assistantwire.UIPlacementBucket) bool {
			return (bucket.Scope == regular && bucket.RegionID == conversations) ||
				(bucket.Scope == compact && (bucket.RegionID == hoverCard || bucket.RegionID == processBlocks))
		})
	}
	if !reflect.DeepEqual(unconfirmed(before.Effective), unconfirmed(after.Effective)) {
		t.Error("adoption changed the projection outside the confirmed buckets")
	}
}
