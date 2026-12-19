//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestFocusedDirectionsUILab(t *testing.T) {
	st := &memStore{}
	hub := newFakeHub().withMachine()
	s := newServiceOn(t, hub, st)
	s.id = "example-manager"
	const path = "/api/v1/assistant"
	const enable = `{"focused_directions":true,"expected_ui_labs":{"focused_directions":null}}`
	w, view := permissionSettingsRequest(t, s, http.MethodGet, path, s.id, "full", "")
	if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabUnset || !strings.Contains(w.Body.String(), `"focused_directions":null`) {
		t.Fatalf("unset lab not advertised: %s", w.Body)
	}
	for _, tc := range []struct{ manager, role string }{{"other", "full"}, {s.id, "read"}} {
		w, _ := permissionSettingsRequest(t, s, http.MethodPut, path, tc.manager, tc.role, enable)
		if w.Code != http.StatusForbidden {
			t.Fatalf("unexpected write permission: %d", w.Code)
		}
	}
	w, view = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", enable)
	if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabOn {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	hub.mu.Lock()
	broadcast := slices.Contains(hub.events, string(assistantwire.SettingsChangedEventType))
	hub.mu.Unlock()
	if !broadcast {
		t.Fatal("no settings change event")
	}
	s = newServiceOn(t, hub, st)
	s.id = "example-manager"
	w, view = permissionSettingsRequest(t, s, http.MethodGet, path, s.id, "full", "")
	if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabOn {
		t.Fatal("shared preference lost on reload")
	}
	w, view = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", `{"focused_directions":false,"expected_ui_labs":{"focused_directions":true}}`)
	if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabOff {
		t.Fatalf("disable: %d %s", w.Code, w.Body)
	}
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", enable)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale write over explicit false: %d", w.Code)
	}

	const reset = `{"focused_directions":null,"expected_ui_labs":{"focused_directions":false}}`
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, path, "other", "full", reset)
	if w.Code != http.StatusForbidden {
		t.Fatalf("reset targeted another manager: %d", w.Code)
	}
	for _, body := range []string{`{"focused_directions":null}`, `{"expected_ui_labs":{"focused_directions":false}}`} {
		w, view = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", body)
		if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabOff {
			t.Fatalf("incomplete reset changed the preference: %d", w.Code)
		}
	}
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", reset)
	if w.Code != http.StatusOK {
		t.Fatalf("reset: %d", w.Code)
	}
	w, view = permissionSettingsRequest(t, s, http.MethodGet, path, s.id, "full", "")
	if w.Code != http.StatusOK || view.FocusedDirections != assistantwire.LabUnset || !strings.Contains(w.Body.String(), `"focused_directions":null`) {
		t.Fatal("reset did not restore the default")
	}
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, path, s.id, "full", reset)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale reset: %d", w.Code)
	}
}
