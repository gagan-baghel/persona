package intaketest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ItemsSetting is the stored item list and its revision.
type ItemsSetting struct {
	Items    []string `json:"items"`
	Revision int64    `json:"revision"`
}

// ItemsState is the part of the items response used in these checks.
type ItemsState struct {
	ItemsSetting
	Saved bool `json:"saved"`
}

const itemsPath = "/api/v1/assistant/health/items"

func itemsReply(t *testing.T, w *httptest.ResponseRecorder) ItemsState {
	t.Helper()
	var v ItemsState
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("items: %d %s, want 200", w.Code, w.Body)
	}
	return v
}

// ReadItems fetches the list as a full device.
func ReadItems(t *testing.T, s http.Handler) ItemsState {
	t.Helper()
	return itemsReply(t, request(s, "GET", itemsPath, ""))
}

// PutItems updates the list at the supplied revision.
func PutItems(t *testing.T, s http.Handler, items []string, revision int64) {
	t.Helper()
	b, err := json.Marshal(ItemsSetting{Items: items, Revision: revision})
	if err != nil {
		t.Fatal(err)
	}
	itemsReply(t, request(s, "PUT", itemsPath, string(b)))
}

type service interface {
	http.Handler
	Tool(context.Context, assistantwire.HealthToolCall) (string, error)
}

// CheckStoredFutureIDs verifies that reads hide unknown items and writes preserve them across versions.
func CheckStoredFutureIDs(t *testing.T, s service, st Store) {
	ctx := t.Context()
	stored := ItemsSetting{Items: []string{"future-one", "water", "water", "future-two", "protein", "future-one"}, Revision: 7}
	if err := st.PutSetting(ctx, "health.items", stored); err != nil {
		t.Fatal(err)
	}
	checkStored := func(items []string, revision int64) {
		t.Helper()
		var got ItemsSetting
		if found, err := st.Setting(ctx, "health.items", &got); err != nil || !found || got.Revision != revision || !slices.Equal(got.Items, items) {
			t.Fatalf("stored items: %+v, found=%v err=%v", got, found, err)
		}
	}
	w := request(s, "GET", itemsPath, "")
	v := itemsReply(t, w)
	if !v.Saved || v.Revision != 7 || !slices.Equal(v.Items, []string{"water", "protein"}) || strings.Contains(w.Body.String(), "future-") {
		t.Fatalf("future IDs leaked or blocked the read: %s", w.Body)
	}
	checkStored(stored.Items, 7) // Reading filters without rewriting anything.
	w = request(s, "GET", "/api/v1/assistant/health/intake", "")
	var intake struct{ Items []string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &intake) != nil || !slices.Equal(intake.Items, v.Items) {
		t.Fatalf("intake blocked by future IDs: %d %s", w.Code, w.Body)
	}
	PutItems(t, s, []string{"trends", "water"}, 7)
	checkStored([]string{"trends", "water", "future-one", "future-two", "future-one"}, 8)
	if _, err := s.Tool(ctx, assistantwire.HealthToolCall{Name: assistantwire.CapabilityHealthIntake, Args: json.RawMessage(`{"action":"add_item","item":"protein"}`)}); err != nil {
		t.Fatal(err)
	}
	checkStored([]string{"trends", "water", "protein", "future-one", "future-two", "future-one"}, 9)
	v = ReadItems(t, s)
	if !slices.Equal(v.Items, []string{"trends", "water", "protein"}) || v.Revision != 9 {
		t.Fatalf("add_item read: %+v", v)
	}
	if w := request(s, "PUT", itemsPath, `{"items":["future-one"],"revision":9}`); w.Code != 400 {
		t.Fatalf("unknown PUT input accepted: %d %s", w.Code, w.Body)
	}
	checkStored([]string{"trends", "water", "protein", "future-one", "future-two", "future-one"}, 9)
	// Unknown-only saved lists stay explicitly empty, never become fresh-owner defaults.
	if err := st.PutSetting(ctx, "health.items", ItemsSetting{Items: []string{"future-only", "future-only"}, Revision: 10}); err != nil {
		t.Fatal(err)
	}
	v = ReadItems(t, s)
	if !v.Saved || v.Items == nil || len(v.Items) != 0 || v.Revision != 10 {
		t.Fatalf("unknown-only saved list: %+v", v)
	}
	PutItems(t, s, []string{}, 10)
	checkStored([]string{"future-only", "future-only"}, 11)
}
