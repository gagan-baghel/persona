package onboardpreset_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	catalogPath = "/api/v1/assistant/onboard-presets"
	previewPath = "/api/v1/assistant/onboard-presets/preview"
	applyPath   = "/api/v1/assistant/onboard-presets/apply"
)

func routeMux(store onboardpreset.Store) *http.ServeMux {
	mux := http.NewServeMux()
	onboardpreset.Routes(func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, handler)
	}, store)
	return mux
}

func requestBody(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func serve(mux http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	return response
}

func TestRouteHelperBindsExactTypedRoutes(t *testing.T) {
	var got []string
	onboardpreset.Routes(func(pattern string, _ http.HandlerFunc) {
		got = append(got, pattern)
	}, newMemoryStore(true))
	want := []string{
		assistantwire.RouteOnboardPresets,
		assistantwire.RouteOnboardPresetPreview,
		assistantwire.RouteOnboardPresetApply,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bound routes %q, want %q", got, want)
	}
}

func TestRoutesAreUnavailableByDefault(t *testing.T) {
	store := newMemoryStore(false)
	delete(store.values, assistantwire.OnboardPresetsFeatureKey)
	mux := routeMux(store)
	body := requestBody(t, assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDDaily})
	for _, call := range []struct {
		method string
		path   string
		body   []byte
	}{
		{method: http.MethodGet, path: catalogPath},
		{method: http.MethodPost, path: previewPath, body: body},
		{method: http.MethodPost, path: applyPath, body: body},
		{method: http.MethodPost, path: applyPath, body: []byte("not json")},
	} {
		response := serve(mux, call.method, call.path, call.body, nil)
		if response.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s returned %d, want %d", call.method, call.path, response.Code, http.StatusServiceUnavailable)
		}
	}
	if store.writeCount() != 0 {
		t.Fatal("disabled routes wrote settings")
	}
}

func TestRoutesCatalogPreviewAndApply(t *testing.T) {
	store := newMemoryStore(true)
	mux := routeMux(store)
	response := serve(mux, http.MethodGet, catalogPath, nil, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("catalog returned %d: %s", response.Code, response.Body.String())
	}
	var catalog assistantwire.OnboardPresetCatalog
	if err := json.Unmarshal(response.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Presets) != 4 {
		t.Fatalf("catalog returned %d presets", len(catalog.Presets))
	}
	body := requestBody(t, assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDDaily})
	response = serve(mux, http.MethodPost, previewPath, body, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("preview returned %d: %s", response.Code, response.Body.String())
	}
	var preview assistantwire.OnboardPresetPreview
	if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Changes) == 0 || store.writeCount() != 0 {
		t.Fatalf("preview changes=%d writes=%d", len(preview.Changes), store.writeCount())
	}
	response = serve(mux, http.MethodPost, applyPath, body, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("apply returned %d: %s", response.Code, response.Body.String())
	}
	var applied assistantwire.OnboardPresetApplyResponse
	if err := json.Unmarshal(response.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || !reflect.DeepEqual(applied.Preview, preview) || store.writeCount() != 1 {
		t.Fatalf("apply response=%+v writes=%d", applied, store.writeCount())
	}
}

func TestRoutesRejectInvalidBodiesAndRoles(t *testing.T) {
	body := requestBody(t, assistantwire.OnboardPresetRequest{
		Preset: assistantwire.OnboardPresetIDDaily,
		Changes: []assistantwire.OnboardPresetSetting{
			{Key: "modules", Value: assistantwire.OnboardPresetBoolean(true)},
		},
	})
	for _, path := range []string{previewPath, applyPath} {
		store := newMemoryStore(true)
		response := serve(routeMux(store), http.MethodPost, path, body, nil)
		if response.Code != http.StatusBadRequest || store.writeCount() != 0 {
			t.Errorf("%s invalid key returned %d writes=%d", path, response.Code, store.writeCount())
		}
	}
	for _, call := range []struct {
		name    string
		method  string
		path    string
		body    []byte
		headers map[string]string
	}{
		{name: "malformed", method: http.MethodPost, path: previewPath, body: []byte("{")},
		{name: "answer only catalog", method: http.MethodGet, path: catalogPath, headers: map[string]string{assistantwire.RoleHeader: "answer"}},
		{name: "answer only preview", method: http.MethodPost, path: previewPath, body: []byte("{}"), headers: map[string]string{assistantwire.RoleHeader: "answer"}},
		{name: "extension apply", method: http.MethodPost, path: applyPath, body: []byte("{}"), headers: map[string]string{assistantwire.ExtensionHeader: "extension"}},
	} {
		t.Run(call.name, func(t *testing.T) {
			store := newMemoryStore(true)
			response := serve(routeMux(store), call.method, call.path, call.body, call.headers)
			want := http.StatusForbidden
			if call.name == "malformed" {
				want = http.StatusBadRequest
			}
			if response.Code != want || store.writeCount() != 0 {
				t.Fatalf("status=%d writes=%d, want status=%d and no writes", response.Code, store.writeCount(), want)
			}
		})
	}
}
