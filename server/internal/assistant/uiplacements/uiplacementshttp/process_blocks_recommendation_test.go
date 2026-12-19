package uiplacementshttp

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPublicProcessBlocksKeepAcceptedHostsAndAllowScopedOrder(t *testing.T) {
	const (
		hub                                        = "example-hub"
		region   assistantwire.UIPlacementRegionID = "core/message.process-blocks"
		thinking assistantwire.UIPlacementID       = "core/message.thinking-block"
		work     assistantwire.UIPlacementID       = "core/message.work-steps"
		answer   assistantwire.UIPlacementID       = "core/message.answer-body"
		sources  assistantwire.UIPlacementID       = "core/message.turn-sources"
		changes  assistantwire.UIPlacementID       = "core/message.turn-changes"
	)
	owner := assistantwire.UIPlacementOwnerRef{Kind: assistantwire.UIPlacementOwnerKindHubPublic, HubScope: hub, ManagerID: "carrier"}
	base := assistantwire.UIPlacementLayout{Owner: owner, Revision: "accepted-web-only", Baseline: []assistantwire.UIPlacementBucket{{
		Scope: "global", RegionID: region, Entries: []assistantwire.UIPlacementEntry{
			hostedPlacement(thinking, "pinned", "web"),
			hostedPlacement(work, "pinned", "web"),
			hostedPlacement(sources, "pinned", "web"),
			hostedPlacement(changes, "pinned", "web"),
		},
	}}}
	store := &platformtest.MemStore{}
	key, original := settingKey(owner), encode(t, base)
	store.SetRaw(key, original)
	mux := http.NewServeMux()
	Routes(muxBinder(mux), "carrier", func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil)
	get := func() assistantwire.UIPlacementState {
		t.Helper()
		return response[assistantwire.UIPlacementState](t,
			uiPlacementRequest(mux, http.MethodGet, assistantwire.UIPlacementsPath, hub, "full", nil), http.StatusOK)
	}
	patch := func(state assistantwire.UIPlacementState, ops ...assistantwire.UIPlacementOp) {
		t.Helper()
		req := assistantwire.UIPlacementPatch{Owner: owner, Revision: state.Layout.Revision, Operations: ops}
		response[assistantwire.UIPlacementReceipt](t,
			uiPlacementRequest(mux, http.MethodPatch, assistantwire.UIPlacementsPath, hub, "full", encode(t, req)), http.StatusOK)
	}
	check := func(state assistantwire.UIPlacementState, scope assistantwire.UIPlacementScope, host string, order ...assistantwire.UIPlacementID) {
		t.Helper()
		var want []string
		for _, id := range order {
			want = append(want, id.String()+"=pinned")
		}
		if got := placementsOn(state.Effective, scope, region, host); !slices.Equal(got, want) {
			t.Errorf("%s %s process blocks = %v, want %v", scope, host, got, want)
		}
	}

	before := get()
	if stored, _ := store.Raw(key); !bytes.Equal(stored, original) {
		t.Fatal("the new recommendation rewrote the accepted layout")
	}
	check(before, "regular", "web", thinking, work, sources, changes)
	check(before, "ios:compact", "ios")
	check(before, "macos:regular", "macos")

	var confirmed []assistantwire.UIPlacementConfirmation
	for _, id := range []assistantwire.UIPlacementID{thinking, work, answer, changes} {
		confirmed = append(confirmed, assistantwire.UIPlacementConfirmation{
			Target: assistantwire.UIPlacementTarget{Scope: "global", RegionID: region, ID: id}, Leaf: assistantwire.UIPlacementLeafBinding,
		})
	}
	confirmed = append(confirmed, assistantwire.UIPlacementConfirmation{
		Target: assistantwire.UIPlacementTarget{Scope: "global", RegionID: region, ID: answer}, Leaf: assistantwire.UIPlacementLeafOrder,
	})
	patch(before, assistantwire.UIPlacementOp{
		Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: before.Layout.Revision,
		RecommendationDigest: before.Recommendation.Digest, Confirmed: confirmed,
	})
	adopted := get()
	check(adopted, "global", "web", thinking, work, answer, sources, changes)
	check(adopted, "ios:compact", "ios", thinking, work, answer, changes)
	check(adopted, "ios:regular", "ios", thinking, work, answer, changes)
	check(adopted, "macos:regular", "macos", answer)
	for _, scope := range []assistantwire.UIPlacementScope{"android:regular", "harmony:regular"} {
		host, _, _ := strings.Cut(scope.String(), ":")
		check(adopted, scope, host)
	}

	move := func(scope assistantwire.UIPlacementScope, id, anchor assistantwire.UIPlacementID) assistantwire.UIPlacementOp {
		return assistantwire.UIPlacementOp{
			Op: assistantwire.UIPlacementOpMoveBefore, BeforeID: anchor,
			Target: &assistantwire.UIPlacementTarget{Scope: scope, RegionID: region, ID: id},
		}
	}
	patch(adopted, move("global", answer, work), move("ios:compact", answer, thinking), move("web:regular", work, answer))
	edited := get()
	check(edited, "global", "web", thinking, answer, work, sources, changes)
	check(edited, "web:compact", "web", thinking, answer, work, sources, changes)
	check(edited, "ios:regular", "ios", thinking, answer, work, changes)
	check(edited, "ios:compact", "ios", answer, thinking, work, changes)
	check(edited, "web:regular", "web", thinking, work, answer, sources, changes)
	check(edited, "macos:regular", "macos", answer)
}
