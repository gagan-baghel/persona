package uiplacementshttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/uiplacements/uiplacementsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func muxBinder(mux *http.ServeMux) func(string, http.HandlerFunc) {
	return func(pattern string, handle http.HandlerFunc) { mux.Handle(pattern, handle) }
}

func uiPlacementRequest(mux http.Handler, method, path, hub, role string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set(assistantwire.UIPlacementHubHeader, hub)
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func response[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status %d, want %d: %s", w.Code, status, w.Body)
	}
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func setLimit(target assistantwire.UIPlacementRegionID, limit int) assistantwire.UIPlacementOp {
	return assistantwire.UIPlacementOp{
		Op: assistantwire.UIPlacementOpSetLimit, Limit: &limit,
		Target: &assistantwire.UIPlacementTarget{Scope: "global", RegionID: target},
	}
}

func TestUIPlacementsTwoDevicesCommitOneRevision(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	a, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	b, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	events := make(chan assistantwire.UIPlacementInvalidation, 2)
	publish := func(ctx context.Context, event assistantwire.UIPlacementInvalidation) {
		var committed assistantwire.UIPlacementLayout
		if ok, err := b.Setting(ctx, settingKey(event.Owner), &committed); err != nil || !ok || committed.Revision != event.Revision {
			t.Errorf("event arrived before its commit: row=%+v, found=%v, err=%v", committed, ok, err)
		}
		events <- event
	}
	var initializations atomic.Int32
	newDevice := func(store Store) *http.ServeMux {
		mux := http.NewServeMux()
		Routes(muxBinder(mux), "carrier", func() Store { return store }, publish, func() []assistantwire.UIPlacementBucket {
			initializations.Add(1)
			return publicRecommendation().Baseline
		})
		return mux
	}
	first, second := newDevice(a), newDevice(b)
	results := make(chan *httptest.ResponseRecorder, 2)
	requestTogether := func(method string, bodies ...[]byte) (*httptest.ResponseRecorder, *httptest.ResponseRecorder) {
		start := make(chan struct{})
		for i, device := range []*http.ServeMux{first, second} {
			go func() {
				<-start
				results <- uiPlacementRequest(device, method, assistantwire.UIPlacementsPath, "home-hub", "full", bodies[i])
			}()
		}
		close(start)
		return <-results, <-results
	}
	readA, readB := requestTogether(http.MethodGet, nil, nil)
	layoutA := response[assistantwire.UIPlacementState](t, readA, http.StatusOK).Layout
	layoutB := response[assistantwire.UIPlacementState](t, readB, http.StatusOK).Layout
	if layoutA.Revision == "" || layoutA.Revision != layoutB.Revision || initializations.Load() != 1 {
		t.Fatalf("first readers got %q and %q after %d initializations", layoutA.Revision, layoutB.Revision, initializations.Load())
	}
	body := func(limit int) []byte {
		return encode(t, assistantwire.UIPlacementPatch{
			Owner: layoutA.Owner, Revision: layoutA.Revision, Operations: []assistantwire.UIPlacementOp{setLimit(ConversationHeader, limit)},
		})
	}
	win, lose := requestTogether(http.MethodPatch, body(0), body(7))
	if win.Code == http.StatusConflict {
		win, lose = lose, win
	}
	receipt := response[assistantwire.UIPlacementReceipt](t, win, http.StatusOK)
	if rejection := response[assistantwire.UIPlacementRejection](t, lose, http.StatusConflict); rejection.Code != assistantwire.UIPlacementRejectCodeRevisionConflict || !rejection.Reread {
		t.Fatalf("losing write: %+v", rejection)
	}
	if len(events) != 1 {
		t.Fatalf("got %d invalidations for the committed edit", len(events))
	}
	event := <-events
	if event.Owner != layoutA.Owner || event.Revision != receipt.Layout.Revision || event.Revision == layoutA.Revision ||
		len(event.Scopes) != 1 || event.Scopes[0] != "global" {
		t.Fatalf("unexpected invalidation: %+v", event)
	}
}

func TestUIPlacementsPrivateTargetsAndHubScopes(t *testing.T) {
	store := &platformtest.MemStore{}
	muxFor := func(manager string) *http.ServeMux {
		mux := http.NewServeMux()
		Routes(muxBinder(mux), manager, func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) {}, nil)
		return mux
	}
	a, b := muxFor("a"), muxFor("b")
	const pathA = "/api/v1/managers/a/navigation/placements"
	const pathB = "/api/v1/managers/b/navigation/placements"
	read := func(mux http.Handler, path, hub string) assistantwire.UIPlacementLayout {
		w := uiPlacementRequest(mux, http.MethodGet, path, hub, "full", nil)
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("missing private response cache policy")
		}
		return response[assistantwire.UIPlacementState](t, w, http.StatusOK).Layout
	}
	layout := read(a, pathA, "first")
	other := read(b, pathB, "first")
	public := read(a, assistantwire.UIPlacementsPath, "first")
	anotherHub := read(a, pathA, "second")
	req := encode(t, assistantwire.UIPlacementPatch{
		Owner: layout.Owner, Revision: layout.Revision, Operations: []assistantwire.UIPlacementOp{setLimit(privateComposer, 2)},
	})
	patch := func(mux http.Handler, path, hub, role string) *httptest.ResponseRecorder {
		return uiPlacementRequest(mux, http.MethodPatch, path, hub, role, req)
	}
	for _, refused := range []*httptest.ResponseRecorder{
		patch(a, pathB, "first", "full"), patch(b, pathB, "first", "full"),
		patch(a, pathA, "second", "full"), patch(a, assistantwire.UIPlacementsPath, "first", "full"),
		patch(a, pathA, "first", "extension"),
		uiPlacementRequest(a, http.MethodGet, pathA, "first", "answer", nil),
	} {
		if refused.Code != http.StatusForbidden {
			t.Fatalf("cross-owner or restricted request: %d %s", refused.Code, refused.Body)
		}
	}
	saved := response[assistantwire.UIPlacementReceipt](t, patch(a, pathA, "first", "full"), http.StatusOK).Layout
	if saved.Owner != layout.Owner || saved.Revision == layout.Revision || *saved.Overrides[0].Limit != 2 {
		t.Fatalf("private placement did not commit: %+v", saved)
	}
	if read(b, pathB, "first").Revision != other.Revision || read(a, pathA, "second").Revision != anotherHub.Revision ||
		read(a, assistantwire.UIPlacementsPath, "first").Revision != public.Revision {
		t.Fatal("the private edit touched a different owner's row")
	}
}

func TestUIPlacementsRecommendHarmonyTopicsWithoutChangingTheAcceptedBaseline(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	legacy := []assistantwire.UIPlacementBucket{{
		Scope: "global", RegionID: ConversationHeader,
		Entries: []assistantwire.UIPlacementEntry{{
			ID: ConversationTasks, Binding: &assistantwire.UIPlacementBinding{Hosts: []string{"web"}},
			Visibility: assistantwire.UIPlacementVisibilityPinned,
		}},
	}}
	Routes(muxBinder(mux), "carrier", func() Store { return store }, nil,
		func() []assistantwire.UIPlacementBucket { return legacy })
	state := response[assistantwire.UIPlacementState](t,
		uiPlacementRequest(mux, http.MethodGet, assistantwire.UIPlacementsPath, "example-hub", "full", nil), http.StatusOK)
	if !reflect.DeepEqual(state.Layout.Baseline, legacy) {
		t.Fatalf("recommendation changed the accepted layout: %+v", state.Layout.Baseline)
	}
	for _, bucket := range state.Recommendation.Baseline {
		for _, entry := range bucket.Entries {
			if entry.ID == conversationTopics {
				if bucket.RegionID != ConversationHeader || entry.Visibility != assistantwire.UIPlacementVisibilityMore ||
					entry.Binding == nil || !slices.Equal(entry.Binding.Hosts, []string{"android", "harmony"}) {
					t.Fatalf("unexpected Topics placement: %+v in %s", entry, bucket.RegionID)
				}
				return
			}
		}
	}
	t.Fatal("the public recommendation did not include the HarmonyOS Topics binding")
}

func TestUIPlacementsPreserveOpenScopeIDs(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	var invalidation assistantwire.UIPlacementInvalidation
	Routes(muxBinder(mux), "carrier", func() Store { return store }, func(_ context.Context, event assistantwire.UIPlacementInvalidation) {
		invalidation = event
	}, nil)
	call := func(method string, body []byte) *httptest.ResponseRecorder {
		return uiPlacementRequest(mux, method, assistantwire.UIPlacementsPath, "example-hub", "full", body)
	}
	state := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	clientLimit, futureLimit := 1, 3
	const clientScope assistantwire.UIPlacementScope = "web:regular"
	const futureScope assistantwire.UIPlacementScope = "future:wide"
	scoped := []assistantwire.UIPlacementBucket{
		{Scope: clientScope, RegionID: ConversationHeader, Limit: &clientLimit},
		{Scope: futureScope, RegionID: ConversationHeader, Limit: &futureLimit},
	}
	state.Layout.Overrides = scoped
	key := settingKey(state.Layout.Owner)
	store.SetRaw(key, encode(t, state.Layout))

	patchLimit := func(revision assistantwire.UIPlacementRevision, scope assistantwire.UIPlacementScope, limit int) *httptest.ResponseRecorder {
		op := setLimit(ConversationHeader, limit)
		op.Target.Scope = scope
		return call(http.MethodPatch, encode(t, assistantwire.UIPlacementPatch{
			Owner: state.Layout.Owner, Revision: revision, Operations: []assistantwire.UIPlacementOp{op},
		}))
	}
	receipt := response[assistantwire.UIPlacementReceipt](t, patchLimit(state.Layout.Revision, "regular", 2), http.StatusOK)
	reread := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	if len(reread.Layout.Overrides) != 3 || !reflect.DeepEqual(reread.Layout.Overrides[:2], scoped) {
		t.Fatalf("PATCH of the shared form factor lost scope data: %+v", reread.Layout.Overrides)
	}
	if slices.ContainsFunc(reread.Effective, func(b assistantwire.UIPlacementBucket) bool { return b.Scope == futureScope }) {
		t.Fatal("the GET projected a scope the domain does not recognize")
	}

	raw, _ := store.Raw(key)
	_, projectErr := uiplacementsadapt.Project(uiplacementsadapt.Record{Stored: raw}, state.Recommendation, clientScope)
	if projectErr != nil {
		// Before the domain gains client scopes, they survive in the layout and cannot be edited.
		response[assistantwire.UIPlacementRejection](t, patchLimit(receipt.Layout.Revision, clientScope, 5), http.StatusBadRequest)
		if !slices.Equal(invalidation.Scopes, []assistantwire.UIPlacementScope{"regular"}) {
			t.Fatalf("the rejected edit published %#v", invalidation)
		}
		return
	}

	requireLimit := func(buckets []assistantwire.UIPlacementBucket, scope assistantwire.UIPlacementScope, want int) {
		t.Helper()
		i := slices.IndexFunc(buckets, func(b assistantwire.UIPlacementBucket) bool {
			return b.Scope == scope && b.RegionID == ConversationHeader
		})
		if i == -1 || buckets[i].Limit == nil || *buckets[i].Limit != want {
			t.Fatalf("expected limit %d in %q, got %+v", want, scope, buckets)
		}
	}
	requireLimit(reread.Effective, clientScope, clientLimit)
	receipt = response[assistantwire.UIPlacementReceipt](t, patchLimit(receipt.Layout.Revision, clientScope, 5), http.StatusOK)
	if invalidation.Revision != receipt.Layout.Revision || !slices.Equal(invalidation.Scopes, []assistantwire.UIPlacementScope{clientScope}) {
		t.Fatalf("client-scoped invalidation: %+v", invalidation)
	}
	reread = response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	requireLimit(reread.Effective, clientScope, 5)
	requireLimit(reread.Effective, "regular", 2)
	requireLimit(reread.Layout.Overrides, futureScope, futureLimit)
}

func TestAndroidFindCanBeAdoptedWithoutChangingOtherHosts(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	// An existing layout was saved before Find had an Android implementation.
	Routes(muxBinder(mux), "carrier", func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) {}, func() []assistantwire.UIPlacementBucket {
		return []assistantwire.UIPlacementBucket{{
			Scope: "global", RegionID: ConversationHeader, Entries: []assistantwire.UIPlacementEntry{{
				ID: ConversationTasks, Binding: &assistantwire.UIPlacementBinding{Hosts: []string{"web"}},
				Visibility: assistantwire.UIPlacementVisibilityPinned,
			}},
		}}
	})
	call := func(method string, body []byte) *httptest.ResponseRecorder {
		return uiPlacementRequest(mux, method, assistantwire.UIPlacementsPath, "example-hub", "full", body)
	}
	find := func(state assistantwire.UIPlacementState, scope assistantwire.UIPlacementScope) (assistantwire.UIPlacementEntry, bool) {
		for _, bucket := range state.Effective {
			if bucket.Scope == scope && bucket.RegionID == ConversationHeader {
				for _, entry := range bucket.Entries {
					if entry.ID == conversationFind {
						return entry, true
					}
				}
			}
		}
		return assistantwire.UIPlacementEntry{}, false
	}

	before := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	if _, exists := find(before, "compact"); exists {
		t.Fatal("recommendation alone added Find to the accepted layout")
	}
	target := &assistantwire.UIPlacementTarget{Scope: "android:compact", RegionID: ConversationHeader, ID: conversationFind}
	req := assistantwire.UIPlacementPatch{Owner: before.Layout.Owner, Revision: before.Layout.Revision, Operations: []assistantwire.UIPlacementOp{{
		Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: before.Layout.Revision,
		RecommendationDigest: before.Recommendation.Digest,
		Confirmed:            []assistantwire.UIPlacementConfirmation{{Target: *target, Leaf: assistantwire.UIPlacementLeafBinding}},
	}, {
		Op: assistantwire.UIPlacementOpSetVisibility, Target: target, Visibility: assistantwire.UIPlacementVisibilityPinned,
	}}}
	response[assistantwire.UIPlacementReceipt](t, call(http.MethodPatch, encode(t, req)), http.StatusOK)
	after := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	entry, exists := find(after, "android:compact")
	if !exists || entry.Binding == nil || !slices.Equal(entry.Binding.Hosts, []string{"web", "android"}) ||
		entry.Visibility != assistantwire.UIPlacementVisibilityPinned {
		t.Fatalf("Android compact Find: %+v", entry)
	}
	for _, scope := range []assistantwire.UIPlacementScope{"global", "compact", "regular", "ios:compact", "android:regular"} {
		if _, exists := find(after, scope); exists {
			t.Fatalf("Android compact adoption reached %q", scope)
		}
	}
}

func TestUIPlacementsValidationAndFailedCommit(t *testing.T) {
	store := &platformtest.MemStore{}
	mux := http.NewServeMux()
	events := 0
	Routes(muxBinder(mux), "carrier", func() Store { return store }, func(context.Context, assistantwire.UIPlacementInvalidation) { events++ }, nil)
	const hub = "example-hub"
	path := assistantwire.UIPlacementsPath
	call := func(method string, body []byte) *httptest.ResponseRecorder {
		return uiPlacementRequest(mux, method, path, hub, "full", body)
	}
	state := response[assistantwire.UIPlacementState](t, call(http.MethodGet, nil), http.StatusOK)
	key := settingKey(state.Layout.Owner)
	before, _ := store.Raw(key)
	limit := setLimit(ConversationHeader, 5)
	adopt := assistantwire.UIPlacementOp{
		Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: state.Layout.Revision, RecommendationDigest: "old-preview",
		Confirmed: []assistantwire.UIPlacementConfirmation{{
			Target: assistantwire.UIPlacementTarget{Scope: "compact", RegionID: ConversationHeader, ID: ConversationTasks},
			Leaf:   assistantwire.UIPlacementLeafVisibility,
		}},
	}
	encodeOps := func(ops ...assistantwire.UIPlacementOp) []byte {
		return encode(t, assistantwire.UIPlacementPatch{Owner: state.Layout.Owner, Revision: state.Layout.Revision, Operations: ops})
	}
	conflict := response[assistantwire.UIPlacementRejection](t, call(http.MethodPatch, encodeOps(limit, adopt)), http.StatusConflict)
	if conflict.Code != assistantwire.UIPlacementRejectCodeRecommendationConflict || !conflict.Reread {
		t.Fatalf("stale recommendation: %+v", conflict)
	}
	adopt.RecommendationDigest, adopt.Revision = state.Recommendation.Digest, "another-layout"
	conflict = response[assistantwire.UIPlacementRejection](t, call(http.MethodPatch, encodeOps(limit, adopt)), http.StatusConflict)
	if conflict.Code != assistantwire.UIPlacementRejectCodeRevisionConflict || !conflict.Reread {
		t.Fatalf("stale adoption revision: %+v", conflict)
	}
	unknown := response[assistantwire.UIPlacementRejection](t, call(http.MethodPatch, encodeOps(limit, assistantwire.UIPlacementOp{Op: "future"})), http.StatusBadRequest)
	if unknown.Code != assistantwire.UIPlacementRejectCodeUnknownOperation {
		t.Fatalf("unknown edit: %+v", unknown)
	}
	tooMany := encodeOps(make([]assistantwire.UIPlacementOp, maxOperations+1)...)
	if code := call(http.MethodPatch, tooMany).Code; code != http.StatusBadRequest {
		t.Fatalf("operation cap: %d", code)
	}
	tooManyLeaves := adopt
	tooManyLeaves.Revision = state.Layout.Revision
	tooManyLeaves.Confirmed = slices.Repeat(adopt.Confirmed, maxConfirmedLeaves+1)
	if code := call(http.MethodPatch, encodeOps(tooManyLeaves)).Code; code != http.StatusBadRequest {
		t.Fatalf("confirmed leaf cap: %d", code)
	}
	tooBig := append(encodeOps(limit), []byte(strings.Repeat(" ", assistantwire.UIPlacementBodyMax))...)
	if code := call(http.MethodPatch, tooBig).Code; code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body cap: %d", code)
	}
	store.FailPuts(errors.New("writer lease lost"))
	if code := call(http.MethodPatch, encodeOps(limit)).Code; code != http.StatusServiceUnavailable {
		t.Fatalf("failed commit: %d", code)
	}
	store.FailPuts(nil)
	if got, _ := store.Raw(key); !bytes.Equal(got, before) || events != 0 {
		t.Fatalf("rejected edits changed the row or published an event: %s, events=%d", got, events)
	}
	large := append(bytes.Clone(before[:len(before)-1]), []byte(`,"future":"`+strings.Repeat("a", maxRecordBytes)+`"}`)...)
	store.SetRaw(key, large)
	if code := call(http.MethodPatch, encodeOps(limit)).Code; code != http.StatusRequestEntityTooLarge {
		t.Fatalf("record cap: %d", code)
	}
	if got, _ := store.Raw(key); !bytes.Equal(got, large) || events != 0 {
		t.Fatal("record cap discarded future data or published an event")
	}
	store.SetRaw(key, before)
	adopt.Revision = state.Layout.Revision
	response[assistantwire.UIPlacementReceipt](t, call(http.MethodPatch, encodeOps(adopt)), http.StatusOK)
	if events != 1 {
		t.Fatalf("valid adoption published %d events", events)
	}
}
