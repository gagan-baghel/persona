package setuproutes

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/onboarding"
	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func serveRoute(t *testing.T, handler http.HandlerFunc, method, pattern, body string, role string) *httptest.ResponseRecorder {
	t.Helper()
	_, path, found := strings.Cut(pattern, " ")
	if !found {
		path = pattern
	}
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	if role == "full" {
		req.Header.Set(assistantwire.DeviceIDHeader, "device-test")
	}
	if role == "extension" {
		req.Header.Set(assistantwire.ExtensionHeader, "test")
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestRoutesAreBoundAndSwitchesAreReversible(t *testing.T) {
	base := platformtest.NewBase(t)
	var appCalls atomic.Int32
	base.HandleAppCalls(func(_ context.Context, app, method string, _ any) (any, error) {
		appCalls.Add(1)
		if app == assistantwire.AppNotify && method == assistantwire.NotifyPushReady {
			return assistantwire.NotifyPushReadyResult{Enabled: false}, nil
		}
		return testChannelList{}, nil
	})
	Routes(base, assistantwire.AssistantID, nil)
	wantPatterns := []string{
		assistantwire.RouteOnboardPresets,
		assistantwire.RouteOnboardPresetPreview,
		assistantwire.RouteOnboardPresetApply,
		assistantwire.RouteSettingsPrefScopeResolve,
		assistantwire.RouteSettingsPrefScopeDrift,
		assistantwire.RouteCapabilityMatrix,
		"GET " + assistantwire.RouteAssistantOnboarding,
		"POST " + assistantwire.RouteAssistantOnboardingStart,
		"POST " + assistantwire.RouteAssistantOnboardingComplete,
		"POST " + assistantwire.RouteAssistantOnboardingSkip,
	}
	if got := base.Patterns(); !slices.Equal(got, wantPatterns) {
		t.Fatalf("patterns = %v, want %v", got, wantPatterns)
	}
	store := base.MemStore()
	if got := serveRoute(t, base.Route(assistantwire.RouteOnboardPresets), http.MethodGet, assistantwire.RouteOnboardPresets, "", "full"); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled presets = %d %s", got.Code, got.Body)
	}
	prefBody := `{"preferences":[{"key":"device.theme","device_value":"dark"}]}`
	if got := serveRoute(t, base.Route(assistantwire.RouteSettingsPrefScopeResolve), http.MethodPost, assistantwire.RouteSettingsPrefScopeResolve, prefBody, "full"); got.Code != http.StatusNotFound {
		t.Fatalf("disabled preference scope = %d %s", got.Code, got.Body)
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteCapabilityMatrix), http.MethodGet, assistantwire.RouteCapabilityMatrix, "", "full"); got.Code != http.StatusNotFound || appCalls.Load() != 0 {
		t.Fatalf("disabled matrix = %d, app calls = %d", got.Code, appCalls.Load())
	}
	if got := serveRoute(t, base.Route("GET "+assistantwire.RouteAssistantOnboarding), http.MethodGet, assistantwire.RouteAssistantOnboarding, "", "full"); got.Code != http.StatusOK {
		t.Fatalf("disabled onboarding = %d %s", got.Code, got.Body)
	} else {
		var reply assistantwire.OnboardingReply
		if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil || reply.State.Enabled || reply.State.OwnerID != assistantwire.AssistantID {
			t.Fatalf("disabled onboarding reply = %+v, err = %v", reply, err)
		}
	}
	if puts := store.Puts(); puts != 0 {
		t.Fatalf("disabled routes made %d writes", puts)
	}

	for _, key := range []string{assistantwire.OnboardPresetsFeatureKey, prefscope.Key, assistantwire.CapabilityMatrixSettingKey, onboarding.FeatureSetting} {
		if err := store.PutSetting(t.Context(), key, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteOnboardPresets), http.MethodGet, assistantwire.RouteOnboardPresets, "", "full"); got.Code != http.StatusOK {
		t.Fatalf("enabled presets = %d %s", got.Code, got.Body)
	} else {
		var catalog assistantwire.OnboardPresetCatalog
		if err := json.Unmarshal(got.Body.Bytes(), &catalog); err != nil || len(catalog.Presets) != 4 {
			t.Fatalf("preset catalog = %+v, err = %v", catalog, err)
		}
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteSettingsPrefScopeResolve), http.MethodPost, assistantwire.RouteSettingsPrefScopeResolve, prefBody, "full"); got.Code != http.StatusOK {
		t.Fatalf("enabled preference scope = %d %s", got.Code, got.Body)
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteCapabilityMatrix), http.MethodGet, assistantwire.RouteCapabilityMatrix, "", "full"); got.Code != http.StatusOK || appCalls.Load() != 2 {
		t.Fatalf("enabled matrix = %d %s, app calls = %d", got.Code, got.Body, appCalls.Load())
	}
	startBody := `{"device_id":"device-test","receipt_id":"receipt-start"}`
	if got := serveRoute(t, base.Route("POST "+assistantwire.RouteAssistantOnboardingStart), http.MethodPost, assistantwire.RouteAssistantOnboardingStart, startBody, "full"); got.Code != http.StatusOK {
		t.Fatalf("enabled onboarding start = %d %s", got.Code, got.Body)
	}

	for _, key := range []string{assistantwire.OnboardPresetsFeatureKey, prefscope.Key, assistantwire.CapabilityMatrixSettingKey} {
		if err := store.PutSetting(t.Context(), key, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteOnboardPresets), http.MethodGet, assistantwire.RouteOnboardPresets, "", "full"); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("re-disabled presets = %d", got.Code)
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteSettingsPrefScopeResolve), http.MethodPost, assistantwire.RouteSettingsPrefScopeResolve, prefBody, "full"); got.Code != http.StatusNotFound {
		t.Fatalf("re-disabled preference scope = %d", got.Code)
	}
	if got := serveRoute(t, base.Route(assistantwire.RouteCapabilityMatrix), http.MethodGet, assistantwire.RouteCapabilityMatrix, "", "full"); got.Code != http.StatusNotFound || appCalls.Load() != 2 {
		t.Fatalf("re-disabled matrix = %d, app calls = %d", got.Code, appCalls.Load())
	}
	if err := store.PutSetting(t.Context(), onboarding.FeatureSetting, false); err != nil {
		t.Fatal(err)
	}
	if got := serveRoute(t, base.Route("GET "+assistantwire.RouteAssistantOnboarding), http.MethodGet, assistantwire.RouteAssistantOnboarding, "", "full"); got.Code != http.StatusOK {
		t.Fatalf("re-disabled onboarding = %d", got.Code)
	} else {
		var reply assistantwire.OnboardingReply
		if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil || reply.State.Enabled || reply.State.Status != assistantwire.OnboardingNotStarted {
			t.Fatalf("re-disabled onboarding reply = %+v, err = %v", reply, err)
		}
	}
}

func TestRoutesRejectLimitedCallers(t *testing.T) {
	base := platformtest.NewBase(t)
	Routes(base, assistantwire.AssistantID, nil)
	for _, key := range []string{assistantwire.OnboardPresetsFeatureKey, prefscope.Key, assistantwire.CapabilityMatrixSettingKey, onboarding.FeatureSetting} {
		if err := base.MemStore().PutSetting(t.Context(), key, true); err != nil {
			t.Fatal(err)
		}
	}
	calls := []struct {
		pattern string
		method  string
		body    string
		role    string
	}{
		{assistantwire.RouteOnboardPresets, http.MethodGet, "", "answer"},
		{assistantwire.RouteOnboardPresetPreview, http.MethodPost, `{"preset":"daily"}`, "extension"},
		{assistantwire.RouteOnboardPresetApply, http.MethodPost, `{"preset":"daily"}`, "full-without-device"},
		{assistantwire.RouteSettingsPrefScopeResolve, http.MethodPost, `{"preferences":[]}`, "answer"},
		{assistantwire.RouteSettingsPrefScopeDrift, http.MethodPost, `{"preferences":[]}`, "extension"},
		{assistantwire.RouteCapabilityMatrix, http.MethodGet, "", "answer"},
		{"GET " + assistantwire.RouteAssistantOnboarding, http.MethodGet, "", "extension"},
		{"POST " + assistantwire.RouteAssistantOnboardingStart, http.MethodPost, `{"device_id":"device-test","receipt_id":"r1"}`, "answer"},
	}
	for _, call := range calls {
		role := call.role
		if role == "full-without-device" {
			role = "full"
		}
		_, path, _ := strings.Cut(call.pattern, " ")
		req := httptest.NewRequest(call.method, path, bytes.NewBufferString(call.body))
		req.Header.Set(assistantwire.RoleHeader, role)
		if role == "extension" {
			req.Header.Set(assistantwire.ExtensionHeader, "test")
		}
		res := httptest.NewRecorder()
		base.Route(call.pattern).ServeHTTP(res, req)
		if res.Code != http.StatusForbidden {
			t.Errorf("%s as %s = %d %s, want 403", call.pattern, call.role, res.Code, res.Body)
		}
	}
}

func TestPresetApplyPreservesUnrelatedProfileValues(t *testing.T) {
	base := platformtest.NewBase(t)
	store := base.MemStore()
	if err := store.PutSetting(t.Context(), settings.ProfileKey, map[string]any{
		"notes": "keep me", "readonly_mode": "prompt", "modules": []string{"unchanged"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(t.Context(), assistantwire.OnboardPresetsFeatureKey, true); err != nil {
		t.Fatal(err)
	}
	var changes int
	adapter := &settingStore{host: base, changed: func(context.Context) { changes++ }}
	request := assistantwire.OnboardPresetRequest{Preset: assistantwire.OnboardPresetIDReadOnly}
	if _, err := onboardpreset.Preview(t.Context(), adapter, request); err != nil {
		t.Fatal(err)
	}
	if changes != 0 {
		t.Fatal("preview triggered a settings change")
	}
	if _, err := onboardpreset.Apply(t.Context(), adapter, request); err != nil {
		t.Fatal(err)
	}
	var profile map[string]json.RawMessage
	if found, err := store.Setting(t.Context(), settings.ProfileKey, &profile); err != nil || !found {
		t.Fatalf("read profile: found=%v err=%v", found, err)
	}
	for field, want := range map[string]string{
		"notes": `"keep me"`, "modules": `["unchanged"]`, "readonly_mode": `"sandbox"`,
		"task_workspace_preference": `"prefer-existing"`, "auto_supervision_mode": `"off"`, "autopull_idle_directions": `false`,
	} {
		if got := string(profile[field]); got != want {
			t.Errorf("profile %s = %s, want %s", field, got, want)
		}
	}
	if changes != 1 {
		t.Fatalf("change callbacks = %d, want 1", changes)
	}
}
