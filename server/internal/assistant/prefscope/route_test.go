package prefscope_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestRoutesDisabledBindNothing(t *testing.T) {
	calls := 0
	prefscope.Routes(func(string, http.HandlerFunc) { calls++ }, false)
	if calls != 0 {
		t.Fatalf("disabled Routes made %d bindings, want zero", calls)
	}
}

func TestRoutesResolveAndDriftAreReadOnly(t *testing.T) {
	handlers := make(map[string]http.HandlerFunc)
	prefscope.Routes(func(pattern string, handler http.HandlerFunc) { handlers[pattern] = handler }, true)
	if len(handlers) != 2 {
		t.Fatalf("enabled Routes bound %d handlers, want 2", len(handlers))
	}
	request := assistantwire.PrefScopeRequest{Preferences: []assistantwire.PrefScopePreference{{
		Key: devicewire.DevicePrefKeyDeviceTheme, Policy: assistantwire.PrefScopePolicyFollowAccount,
		AccountValue: devicewire.DevicePrefValueDark, DeviceValue: devicewire.DevicePrefValueLight,
		DefaultValue: devicewire.DevicePrefValueSystem,
	}}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	resolveRecorder := servePreferenceScope(handlers[assistantwire.RouteSettingsPrefScopeResolve], raw)
	if resolveRecorder.Code != http.StatusOK {
		t.Fatalf("resolve status %d: %s", resolveRecorder.Code, resolveRecorder.Body.String())
	}
	var resolved assistantwire.PrefScopeResolveResponse
	if err := json.Unmarshal(resolveRecorder.Body.Bytes(), &resolved); err != nil {
		t.Fatal(err)
	}
	if len(resolved.Items) != 1 || resolved.Items[0].EffectiveValue != devicewire.DevicePrefValueDark ||
		resolved.Items[0].Reason != assistantwire.PrefScopeReasonAccountDeviceConflict {
		t.Fatalf("resolve response = %#v, want account-wins conflict", resolved)
	}

	driftRecorder := servePreferenceScope(handlers[assistantwire.RouteSettingsPrefScopeDrift], raw)
	if driftRecorder.Code != http.StatusOK {
		t.Fatalf("drift status %d: %s", driftRecorder.Code, driftRecorder.Body.String())
	}
	var drift assistantwire.PrefScopeDriftResponse
	if err := json.Unmarshal(driftRecorder.Body.Bytes(), &drift); err != nil {
		t.Fatal(err)
	}
	if len(drift.Items) != 1 || drift.Items[0].AccountValue != devicewire.DevicePrefValueDark ||
		drift.Items[0].DeviceValue != devicewire.DevicePrefValueLight {
		t.Fatalf("drift response = %#v, want original differing values", drift)
	}
}

func TestRouteRejectsUnknownFieldsTrailingJSONAndDuplicateKeys(t *testing.T) {
	var handler http.HandlerFunc
	prefscope.Routes(func(pattern string, bound http.HandlerFunc) {
		if pattern == assistantwire.RouteSettingsPrefScopeResolve {
			handler = bound
		}
	}, true)
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "unknown field", body: `{"preferences":[],"unexpected":true}`},
		{name: "trailing JSON", body: `{"preferences":[]} {}`},
		{name: "duplicate key", body: `{"preferences":[{"key":"device.theme"},{"key":"device.theme"}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := servePreferenceScope(handler, []byte(test.body))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want %d: %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
		})
	}
}

func TestRouteReturnsNonNilEmptyItems(t *testing.T) {
	var handler http.HandlerFunc
	prefscope.Routes(func(pattern string, bound http.HandlerFunc) {
		if pattern == assistantwire.RouteSettingsPrefScopeDrift {
			handler = bound
		}
	}, true)
	recorder := servePreferenceScope(handler, []byte(`{"preferences":[]}`))
	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte(`"items":[]`)) {
		t.Fatalf("empty drift response status %d body %s, want items:[]", recorder.Code, recorder.Body.String())
	}
}

func servePreferenceScope(handler http.HandlerFunc, body []byte) *httptest.ResponseRecorder {
	if handler == nil {
		panic("missing preference scope handler")
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/settings/pref-scope", bytes.NewReader(body))
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}
