package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type sidebarDerivedTestHub struct {
	*fleetTestHub
	evMu   sync.Mutex
	events []string
}

func (h *sidebarDerivedTestHub) Broadcast(_ context.Context, b assistant.Broadcast) {
	h.evMu.Lock()
	defer h.evMu.Unlock()
	var header struct {
		Type string `json:"type"`
	}
	if len(b.Message) > 0 && json.Unmarshal(b.Message, &header) == nil && header.Type != "" {
		h.events = append(h.events, header.Type)
	}
}

func (h *sidebarDerivedTestHub) recordedEvents() []string {
	h.evMu.Lock()
	defer h.evMu.Unlock()
	return append([]string(nil), h.events...)
}

func TestSidebarDerivedNavSettingsHTTPAndTool(t *testing.T) {
	store := newFleetTestStore()
	seedGuidedOwner(t, store, "conv1")
	hub := &sidebarDerivedTestHub{
		fleetTestHub: newFleetTestHub(true, assistant.Device{ID: "server", Kind: "Computer", Online: true}),
	}
	hub.sessions["server"] = []proto.Session{{SessionID: "conv1", MachineID: "server", Assistant: true}}
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})

	type profileState struct {
		SidebarDerivedNav bool `json:"sidebar_derived_nav"`
	}
	req := func(method, manager, role, body string) (*httptest.ResponseRecorder, profileState) {
		t.Helper()
		url := "/api/v1/assistant"
		if manager != "" {
			url += "?manager=" + manager
		}
		r := httptest.NewRequest(method, url, strings.NewReader(body)).WithContext(t.Context())
		if role != "" {
			r.Header.Set(assistant.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var state profileState
		_ = json.Unmarshal(w.Body.Bytes(), &state)
		return w, state
	}
	put := func(manager, role, body string, status int) string {
		t.Helper()
		w, _ := req(http.MethodPut, manager, role, body)
		if w.Code != status {
			t.Fatalf("PUT %s (manager=%q role=%q): got %d, want %d: %s", body, manager, role, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}

	// Default is false.
	w, state := req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK || state.SidebarDerivedNav {
		t.Fatalf("default sidebar_derived_nav: code=%d on=%t body=%s", w.Code, state.SidebarDerivedNav, w.Body.String())
	}

	// Access control & missing target guards.
	put("another", "full", `{"sidebar_derived_nav":true}`, http.StatusForbidden)
	put("", "full", `{"sidebar_derived_nav":true}`, http.StatusBadRequest)
	put("assistant", "read", `{"sidebar_derived_nav":true}`, http.StatusForbidden)

	// Stale expected_sidebar_derived_nav triggers 409 configuration_conflict.
	conflictBody := put("assistant", "full", `{"sidebar_derived_nav":true,"expected_sidebar_derived_nav":true}`, http.StatusConflict)
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(conflictBody), &conflict); err != nil || conflict.Code != "configuration_conflict" {
		t.Fatalf("unexpected conflict response: %s", conflictBody)
	}

	// Enable via PUT /api/v1/assistant persists and broadcasts assistant_settings.
	put("assistant", "full", `{"sidebar_derived_nav":true,"expected_sidebar_derived_nav":false}`, http.StatusOK)
	w, state = req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK || !state.SidebarDerivedNav {
		t.Fatalf("GET after enable: code=%d on=%t", w.Code, state.SidebarDerivedNav)
	}
	if !slices.Contains(hub.recordedEvents(), string(assistantwire.SettingsChangedEventType)) {
		t.Fatalf("expected %s broadcast after PUT enable, events=%+v", assistantwire.SettingsChangedEventType, hub.recordedEvents())
	}

	// Reload on a fresh Service verifies persistence.
	reloaded := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	w, state = func() (*httptest.ResponseRecorder, profileState) {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/assistant?manager=assistant", nil).WithContext(t.Context())
		r.Header.Set(assistant.RoleHeader, "full")
		rec := httptest.NewRecorder()
		reloaded.ServeHTTP(rec, r)
		var ps profileState
		_ = json.Unmarshal(rec.Body.Bytes(), &ps)
		return rec, ps
	}()
	if w.Code != http.StatusOK || !state.SidebarDerivedNav {
		t.Fatalf("lost sidebar_derived_nav=true on reload: code=%d on=%t", w.Code, state.SidebarDerivedNav)
	}

	// Turn off cleanly via persona_settings tool in cardless internal_fleet_autonomy mode and verify broadcast.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	eventsBefore := len(hub.recordedEvents())
	res := s.Tool(ctx, assistant.ToolCall{
		Name:      "persona_settings",
		Arguments: json.RawMessage(`{"action":"set","key":"assistant.sidebar_derived_nav","value":false}`),
		MachineID: "server",
		SessionID: "conv1",
	})
	if res.IsError {
		t.Fatalf("persona_settings set false failed: %+v", res.Content)
	}
	w, state = req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK || state.SidebarDerivedNav {
		t.Fatalf("after tool disable: code=%d on=%t", w.Code, state.SidebarDerivedNav)
	}
	if !slices.Contains(hub.recordedEvents()[eventsBefore:], string(assistantwire.SettingsChangedEventType)) {
		t.Fatalf("expected %s broadcast after tool set, events=%+v", assistantwire.SettingsChangedEventType, hub.recordedEvents()[eventsBefore:])
	}
}
