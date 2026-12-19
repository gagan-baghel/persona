package uiplacementshttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/saved"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPrivateSavedPromptPlacementInventoryFitsOneRow(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	Routes(muxBinder(mux), "assistant", func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil)
	call := func(method string, body []byte) *httptest.ResponseRecorder {
		return uiPlacementRequest(mux, method, "/api/v1/managers/assistant/navigation/placements", "example-hub", "full", body)
	}

	// A Manager running Phase 1 has already initialized the private layout without any registered entries.
	original := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	text := strings.Repeat("📝", saved.PromptTextMax)
	prompts := make([]saved.Prompt, saved.PromptsMax)
	for i := range prompts {
		prompts[i] = saved.Prompt{
			ID:   fmt.Sprintf("sp%d", 1_797_000_000_000_000_000+int64(i)),
			Name: fmt.Sprintf("private-prompt%018d", i),
			Text: text,
		}
	}
	if err := store.PutSetting(t.Context(), saved.PromptsKey, prompts); err != nil {
		t.Fatal(err)
	}
	previewResponse := call(http.MethodGet, nil)
	preview := response[assistantwire.UIPlacementState](t, previewResponse, http.StatusOK)
	recommendationBytes := len(encode(t, preview.Recommendation))
	if preview.Layout.Revision != original.Layout.Revision || len(preview.Effective[0].Entries) != 0 {
		t.Fatalf("recommendation changed the accepted layout: %+v", preview.Layout)
	}
	entries := preview.Recommendation.Baseline[0].Entries
	if len(entries) != saved.PromptsMax {
		t.Fatalf("recommendation has %d entries, want %d", len(entries), saved.PromptsMax)
	}
	targets := make([]assistantwire.UIPlacementConfirmation, len(entries))
	for i, entry := range entries {
		if entry.ID.String() != "saved-prompt/fill_draft/"+prompts[i].ID ||
			entry.Binding == nil || !slices.Equal(entry.Binding.Hosts, []string{"web", "android", "harmony", "ios", "macos"}) ||
			entry.Visibility != assistantwire.UIPlacementVisibilityMore {
			t.Fatalf("unexpected placement for %s: %+v", prompts[i].ID, entry)
		}
		targets[i] = assistantwire.UIPlacementConfirmation{
			Target: assistantwire.UIPlacementTarget{Scope: "global", RegionID: privateComposer, ID: entry.ID},
			Leaf:   assistantwire.UIPlacementLeafBinding,
		}
	}
	patch := func(revision assistantwire.UIPlacementRevision, ops ...assistantwire.UIPlacementOp) *httptest.ResponseRecorder {
		return call(http.MethodPatch, encode(t, assistantwire.UIPlacementPatch{Owner: preview.Layout.Owner, Revision: revision, Operations: ops}))
	}
	adopt := assistantwire.UIPlacementOp{
		Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: preview.Layout.Revision,
		RecommendationDigest: preview.Recommendation.Digest, Confirmed: targets,
	}
	revision := response[assistantwire.UIPlacementReceipt](t, patch(preview.Layout.Revision, adopt), http.StatusOK).Layout.Revision
	edits := make([]assistantwire.UIPlacementOp, len(targets))
	for i := range targets {
		edits[i] = assistantwire.UIPlacementOp{
			Op: assistantwire.UIPlacementOpSetVisibility, Target: &targets[i].Target,
			Visibility: assistantwire.UIPlacementVisibilityHidden,
		}
	}
	response[assistantwire.UIPlacementRejection](t, patch(revision, edits[:maxOperations+1]...), http.StatusBadRequest)
	for batch := range slices.Chunk(edits, maxOperations) {
		revision = response[assistantwire.UIPlacementReceipt](t, patch(revision, batch...), http.StatusOK).Layout.Revision
	}
	acceptedResponse := call(http.MethodGet, nil)
	accepted := response[assistantwire.UIPlacementState](t, acceptedResponse, http.StatusOK)
	if got := accepted.Effective[0].Entries; len(got) != len(entries) || slices.ContainsFunc(got, func(e assistantwire.UIPlacementEntry) bool {
		return e.Visibility != assistantwire.UIPlacementVisibilityHidden
	}) {
		t.Fatalf("the inventory and all of its overrides did not survive: %d entries", len(got))
	}
	row, _ := store.Raw(settingKey(preview.Layout.Owner))
	if len(row) == 0 || len(row) > maxRecordBytes {
		t.Fatalf("full inventory: setting %d bytes (budget %d)", len(row), maxRecordBytes)
	}
	for _, data := range [][]byte{row, previewResponse.Body.Bytes(), acceptedResponse.Body.Bytes()} {
		if bytes.Contains(data, []byte("private-prompt")) || bytes.Contains(data, []byte("📝")) {
			t.Fatal("placement data contained a prompt name or text")
		}
	}
	t.Logf("%d maximum-length prompts with %d hosts each and %d overrides: recommendation %d bytes, layout row %d bytes, GET %d bytes",
		len(prompts), len(entries[0].Binding.Hosts), len(edits), recommendationBytes, len(row), acceptedResponse.Body.Len())
}

func TestPrivateSavedPromptPlacementKeepsAcceptedWebBinding(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	Routes(muxBinder(mux), "assistant", func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil)
	const id assistantwire.UIPlacementID = "saved-prompt/fill_draft/sp1"
	const path = "/api/v1/managers/assistant/navigation/placements"
	const hub = "example-hub"
	if err := store.PutSetting(t.Context(), saved.PromptsKey, []saved.Prompt{{ID: "sp1", Name: "Draft", Text: "Write a draft."}}); err != nil {
		t.Fatal(err)
	}
	legacy := assistantwire.UIPlacementLayout{
		Owner:    assistantwire.UIPlacementOwnerRef{Kind: assistantwire.UIPlacementOwnerKindAssistantPrivate, HubScope: hub, ManagerID: "assistant"},
		Revision: "accepted-before-upgrade",
		Baseline: []assistantwire.UIPlacementBucket{{Scope: "global", RegionID: privateComposer, Entries: []assistantwire.UIPlacementEntry{{
			ID: id, Binding: &assistantwire.UIPlacementBinding{Hosts: []string{"web"}}, Visibility: "more",
		}}}},
		Overrides: []assistantwire.UIPlacementBucket{{Scope: "web:regular", RegionID: privateComposer, Entries: []assistantwire.UIPlacementEntry{{
			ID: id, Visibility: "pinned",
		}}}},
	}
	key, original := settingKey(legacy.Owner), encode(t, legacy)
	store.SetRaw(key, original)
	read := func() assistantwire.UIPlacementState {
		return response[assistantwire.UIPlacementState](t, uiPlacementRequest(mux, http.MethodGet, path, hub, "full", nil), http.StatusOK)
	}
	before := read()
	if raw, _ := store.Raw(key); !bytes.Equal(raw, original) || before.Layout.Revision != legacy.Revision {
		t.Fatal("the expanded recommendation rewrote the accepted private layout")
	}
	requireWebOnly := func(state assistantwire.UIPlacementState) {
		t.Helper()
		for _, host := range []string{"android", "harmony", "ios", "macos"} {
			if got := placementsOn(state.Effective, "regular", privateComposer, host); len(got) != 0 {
				t.Fatalf("the accepted regular binding expanded to %s: %v", host, got)
			}
		}
		if got := placementsOn(state.Effective, "web:regular", privateComposer, "web"); !slices.Equal(got, []string{id.String() + "=pinned"}) {
			t.Fatalf("the existing Web override changed: %v", got)
		}
	}
	requireWebOnly(before)
	req := assistantwire.UIPlacementPatch{
		Owner: legacy.Owner, Revision: legacy.Revision,
		Operations: []assistantwire.UIPlacementOp{{
			Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: legacy.Revision, RecommendationDigest: before.Recommendation.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{
				Target: assistantwire.UIPlacementTarget{Scope: "ios:compact", RegionID: privateComposer, ID: id},
				Leaf:   assistantwire.UIPlacementLeafBinding,
			}},
		}},
	}
	response[assistantwire.UIPlacementReceipt](t, uiPlacementRequest(mux, http.MethodPatch, path, hub, "full", encode(t, req)), http.StatusOK)
	after := read()
	requireWebOnly(after)
	if got := placementsOn(after.Effective, "ios:compact", privateComposer, "ios"); !slices.Equal(got, []string{id.String() + "=more"}) {
		t.Fatalf("the adopted iOS binding = %v, want More", got)
	}
}

func TestPrivateSavedPromptPlacementLookupFailureKeepsTheLayout(t *testing.T) {
	store := &platformtest.MemStore{}
	store.FailKey(saved.PromptsKey, errors.New("prompt library read failed"))
	mux := http.NewServeMux()
	Routes(muxBinder(mux), "assistant", func() Store { return store }, nil, nil)
	const path = "/api/v1/managers/assistant/navigation/placements"
	const hub = "example-hub"
	const role = "full"
	requireUnavailable := func(method string, body []byte) {
		t.Helper()
		if w := uiPlacementRequest(mux, method, path, hub, role, body); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s returned %d, want 503", method, w.Code)
		}
	}
	requireUnavailable(http.MethodGet, nil)
	if len(store.RawPrefix("ui_placements/")) != 0 {
		t.Fatal("a failed library read initialized a layout")
	}
	response[assistantwire.UIPlacementState](t, uiPlacementRequest(mux, http.MethodGet, assistantwire.UIPlacementsPath, hub, role, nil), http.StatusOK)
	store.FailKey(saved.PromptsKey, nil)
	state := response[assistantwire.UIPlacementState](t, uiPlacementRequest(mux, http.MethodGet, path, hub, role, nil), http.StatusOK)
	key := settingKey(state.Layout.Owner)
	row, _ := store.Raw(key)
	store.FailKey(saved.PromptsKey, errors.New("prompt library read failed"))
	requireUnavailable(http.MethodPatch, encode(t, assistantwire.UIPlacementPatch{
		Owner: state.Layout.Owner, Revision: state.Layout.Revision, Operations: []assistantwire.UIPlacementOp{setLimit(privateComposer, 1)},
	}))
	if current, _ := store.Raw(key); !bytes.Equal(current, row) {
		t.Fatal("a failed library read changed the committed private layout")
	}
}
