package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/uiplacements/uiplacementshttp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

// navigationHub keeps what the service broadcasts, whole.
type navigationHub struct {
	Hub  Hub
	mu   sync.Mutex
	sent []map[string]any
}

func (h *navigationHub) broadcast(ctx context.Context, b Broadcast) {
	var m map[string]any
	_ = json.Unmarshal(b.Message, &m)
	h.mu.Lock()
	h.sent = append(h.sent, m)
	h.mu.Unlock()
	h.Hub.Broadcast(ctx, b)
}

func (h *navigationHub) take() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.sent
	h.sent = nil
	return out
}

func navigationService(t *testing.T, st Store) (*Service, *navigationHub) {
	t.Helper()
	h := &navigationHub{Hub: &fakeHub{}}
	o := Options{Hub: &hubOver{Hub: h.Hub, broadcast: h.broadcast}, Logf: testLogf(t)}
	if st != nil {
		o.Store = func() Store { return st }
	}
	return New(o), h
}

func TestUIPlacementsLegacyNavigationDoesNotChangeTheNewRow(t *testing.T) {
	store := &platformtest.MemStore{}
	existing := []byte(`{"start":"inbox","tabs":[],"layout_mode":"retired_sidebar","overview":[{"section":"needs_you","hidden":true}]}`)
	store.SetRaw(navigationKey, existing)
	s, hub := navigationService(t, store)
	call := func(method, path string, data []byte) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		r.Header.Set(assistantwire.UIPlacementHubHeader, "example-hub")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	path := assistantwire.UIPlacementsPath
	var initial assistantwire.UIPlacementState
	if err := json.Unmarshal(call(http.MethodGet, path, nil), &initial); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Raw(navigationKey); !bytes.Equal(got, existing) {
		t.Fatalf("initialization changed the legacy setting: %s", got)
	}
	if len(initial.Layout.Baseline) != 2 {
		t.Fatalf("unexpected upgrade baseline: %+v", initial.Layout.Baseline)
	}
	for _, scope := range []assistantwire.UIPlacementScope{"regular", "compact"} {
		want := assistantwire.UIPlacementVisibilityPinned
		if scope == "compact" {
			want = assistantwire.UIPlacementVisibilityMore
		}
		index := slices.IndexFunc(initial.Effective, func(bucket assistantwire.UIPlacementBucket) bool { return bucket.Scope == scope })
		if index < 0 || len(initial.Effective[index].Entries) != 1 || initial.Effective[index].Entries[0].ID != uiplacementshttp.ConversationTasks ||
			initial.Effective[index].Entries[0].Visibility != want {
			t.Fatalf("upgrade baseline does not reproduce the shipped %s header: %+v", scope, initial.Effective)
		}
	}
	rows := store.RawPrefix("ui_placements/")
	if len(rows) != 1 {
		t.Fatalf("first GET stored %d placements rows", len(rows))
	}
	var key string
	for key = range rows {
	}
	// A newer producer wrote extra nested fields in the entry and its binding, along with unknown entries and an enum.
	future := []byte(`{
		"owner":{"kind":"hub_public","hub_scope":"example-hub","manager_id":"assistant"},
		"revision":"previewed",
		"baseline":[{"scope":"global","region_id":"core/conversation.header",
			"order":["core/future.b","core/conversation.tasks","core/future.a"],
			"entries":[{"id":"core/future.b","visibility":"on-hover"},
				{"id":"core/conversation.tasks","binding":{"hosts":["web"],"future":{"mode":"follow-system"}},
				 "visibility":"pinned","future":{"icon":{"tone":"accent"}}},
				{"id":"core/future.a","visibility":"hidden"}]}],
		"overrides":[]
	}`)
	store.SetRaw(key, future)
	patch := assistantwire.UIPlacementPatch{
		Owner: initial.Layout.Owner, Revision: "previewed",
		Operations: []assistantwire.UIPlacementOp{{
			Op: assistantwire.UIPlacementOpAdoptRecommendation, Revision: "previewed", RecommendationDigest: initial.Recommendation.Digest,
			Confirmed: []assistantwire.UIPlacementConfirmation{{
				Target: assistantwire.UIPlacementTarget{
					ID: uiplacementshttp.ConversationTasks, Scope: "global", RegionID: uiplacementshttp.ConversationHeader,
				},
				Leaf: assistantwire.UIPlacementLeafBinding,
			}},
		}},
	}
	req, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	call(http.MethodPatch, path, req)
	written, _ := store.Raw(key)
	compare := func(raw []byte) map[string]any {
		t.Helper()
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	before, after := compare(future), compare(written)
	if before["revision"] == after["revision"] || !reflect.DeepEqual(before["baseline"], after["baseline"]) {
		t.Fatalf("current HTTP writer failed to preserve nested data and order: %s", written)
	}
	if sent := hub.take(); len(sent) != 1 || sent[0]["type"] != assistantwire.UIPlacementChangedType {
		t.Fatalf("expected only the committed edit notification: %v", sent)
	}
	// This is the original client's whole navigation PUT, including the explicit empty phone pins.
	legacy := call(http.MethodPut, "/api/v1/navigation", []byte(`{
		"start":"todos","pages":{"order":["todos"],"shown":["todos"],"hidden":[]},
		"overview":[{"extension":"example","id":"summary"}],"tabs":[]
	}`))
	nav := compare(legacy)
	if nav["start"] != "todos" || !reflect.DeepEqual(nav["tabs"], []any{}) || len(nav["overview"].([]any)) != 2 {
		t.Fatalf("legacy navigation PUT changed meaning: %s", legacy)
	}
	if got, _ := store.Raw(key); !bytes.Equal(got, written) {
		t.Fatalf("legacy PUT rewrote the placements setting: %s", got)
	}
	if sent := hub.take(); len(sent) != 1 || sent[0]["type"] != "navigation" || !reflect.DeepEqual(sent[0]["tabs"], []any{}) {
		t.Fatalf("legacy PUT changed the navigation broadcast: %v", sent)
	}
	var reread assistantwire.UIPlacementState
	if err := json.Unmarshal(call(http.MethodGet, path, nil), &reread); err != nil {
		t.Fatal(err)
	}
	if string(reread.Layout.Revision) != after["revision"] {
		t.Fatalf("GET reinitialized an accepted row: revision %s", reread.Layout.Revision)
	}
}

type legacyPlaceSource struct{ extmgr.Pages }

func (legacyPlaceSource) Places(context.Context, i18n.Lang, string, bool) []extmgr.UIPlace {
	return []extmgr.UIPlace{
		{Extension: extmgr.PagesExtension, ID: "existing-card", Placement: "overview_card"},
		{Extension: extmgr.PagesExtension, ID: "new-card", Placement: "overview_card", DefaultHidden: true},
		{Extension: extmgr.PagesExtension, ID: "existing-page", Placement: "nav_page"},
		{Extension: extmgr.PagesExtension, ID: "new-page", Placement: "nav_page", DefaultHidden: true},
	}
}

func TestUIPlacementsLegacyFeedsFilterAtExport(t *testing.T) {
	ext := extmgr.New(extmgr.Options{
		Dir: t.TempDir(), Pages: legacyPlaceSource{}, LegacyUIPlaces: legacyUIPlacementFeed,
		Config: &extmgr.Config{}, Logf: testLogf(t),
	})
	runCtx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- ext.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Error("extensions Manager did not stop")
		}
	})
	ctx, timeout := context.WithTimeout(runCtx, 5*time.Second)
	defer timeout()
	for _, path := range []string{"/api/v1/extensions/-/ui", "/api/v1/plugins/-/ui"} {
		r, w := httptest.NewRequest(http.MethodGet, path+"?pages_overview=1", nil).WithContext(ctx), httptest.NewRecorder()
		r.Header.Set(assistantwire.RoleHeader, "full") // as the hub relays a full device: no role is no authority (#32077)
		ext.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("legacy feed %s: %d %s", path, w.Code, w.Body)
		}
		var feed struct {
			UI []struct {
				Extension string `json:"extension"`
				Plugin    string `json:"plugin"`
				ID        string `json:"id"`
			} `json:"ui"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, place := range feed.UI {
			if place.Extension == extmgr.PagesExtension || place.Plugin == extmgr.PagesExtension {
				ids = append(ids, place.ID)
			}
		}
		if !slices.Equal(ids, []string{"existing-card", "existing-page"}) {
			t.Fatalf("%s published %v", path, ids)
		}
	}
}
