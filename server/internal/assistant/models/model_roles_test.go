package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

type profileRouteTestStore struct {
	platformtest.MemStore
	writes atomic.Int64
}

func (s *profileRouteTestStore) PutSetting(ctx context.Context, key string, value any) error {
	s.writes.Add(1)
	return s.MemStore.PutSetting(ctx, key, value)
}

func (s *profileRouteTestStore) PutSettings(ctx context.Context, values map[string]any) error {
	s.writes.Add(1)
	return s.MemStore.PutSettings(ctx, values)
}

type profileRouteTestHost struct {
	*reviewCodeHost
	store *profileRouteTestStore
}

func (h *profileRouteTestHost) Store() platform.Store                           { return h.store }
func (h *profileRouteTestHost) ProfileChanged(context.Context)                  {}
func (h *profileRouteTestHost) AssistantDefaultLauncher(context.Context) string { return "claude" }
func (h *profileRouteTestHost) Event(ctx context.Context, event map[string]any) {
	h.base.Event(ctx, event)
}

func newProfileRouteTestComponent(t *testing.T) (*Component, *profileRouteTestHost) {
	t.Helper()
	base := platformtest.NewBase(t)
	base.SetHello(assistantwire.Hello{Locale: string(i18n.En)})
	base.SetDevices(assistantwire.Device{ID: "server", Name: "Server", Online: true})
	h := &profileRouteTestHost{
		reviewCodeHost: &reviewCodeHost{
			base:     base,
			mux:      http.NewServeMux(),
			settings: NewSettingsView("server", "conv-main", "server", "claude", "", nil, true),
		},
		store: &profileRouteTestStore{},
	}
	c := New(h)
	c.SetModelsSecret(secretkey.New(filepath.Join(t.TempDir(), "key")))
	c.discoveredAllowAll = true
	c.models.Zshrc = map[string][]proto.Launcher{"server": {{Name: "claude", Agent: "claude", Source: "zshrc"}}}
	c.ModelConfigRoutes()
	c.ModelProfileRoutes()
	return c, h
}

func readTestModelProfiles(t *testing.T, h *profileRouteTestHost) ModelProfilesView {
	t.Helper()
	response := h.do(http.MethodGet, "/api/v1/model-profiles", "")
	var view ModelProfilesView
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil {
		t.Fatalf("read profiles: %d %s", response.Code, response.Body.String())
	}
	return view
}

func readTestModelRoles(t *testing.T, h *profileRouteTestHost) modelRolesView {
	t.Helper()
	response := h.do(http.MethodGet, "/api/v1/model-roles", "")
	var view modelRolesView
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil {
		t.Fatalf("read roles: %d %s", response.Code, response.Body.String())
	}
	return view
}

func TestEffectiveDefaultRole(t *testing.T) {
	for _, test := range []struct {
		roles      []string
		configured string
		want       string
	}{
		{[]string{"supervise", "dev", "daily", "review"}, "review", "review"},
		{[]string{"supervise", "dev", "daily", "review"}, "missing", "dev"},
		{[]string{"supervise", "daily", "audit"}, "supervise", "daily"},
		{[]string{"supervise", "writing", "audit"}, "", "audit"},
		{[]string{"supervise"}, "supervise", ""},
		{nil, "", ""},
	} {
		roles := make(map[string]ModelTier, len(test.roles))
		for _, id := range test.roles {
			roles[id] = ModelTier{}
		}
		if got := EffectiveDefaultRole(roles, test.configured); got != test.want {
			t.Errorf("roles %v, configured %q: got %q, want %q", test.roles, test.configured, got, test.want)
		}
	}
}

func TestModelRoleDefaultRoundTrip(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(fmt.Sprintf("profile_active_%t", active), func(t *testing.T) {
			c, h := newProfileRouteTestComponent(t)
			if active {
				body := `{"revision":0,"name":"Custom","tiers":{"dev":{"launcher":"claude"}}}`
				if w := h.do(http.MethodPut, "/api/v1/model-profiles/custom", body); w.Code != http.StatusOK {
					t.Fatalf("save profile: %d %s", w.Code, w.Body)
				}
				if w := h.do(http.MethodPost, "/api/v1/model-profiles/custom/apply", ""); w.Code != http.StatusOK {
					t.Fatalf("apply profile: %d %s", w.Code, w.Body)
				}
			}
			assertDefault := func(configured, effective string) {
				t.Helper()
				w := h.do(http.MethodGet, "/api/v1/model-roles", "")
				var view modelRolesView
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &view) != nil {
					t.Fatalf("read roles: %d %s", w.Code, w.Body)
				}
				if string(view.DefaultRole) != configured || view.EffectiveDefaultRole == nil || string(*view.EffectiveDefaultRole) != effective {
					t.Fatalf("defaults should be %q and %q: %s", configured, effective, w.Body)
				}
				if configured == "" && strings.Contains(w.Body.String(), `"default_role":`) {
					t.Fatalf("unset configured default should be omitted: %s", w.Body)
				}
				profile, err := c.ActiveTiers(t.Context())
				if err != nil || string(profile.DefaultRole) != configured || EffectiveDefaultRole(profile.Tiers, string(profile.DefaultRole)) != effective {
					t.Fatalf("settings and execution catalog differ: %+v, %v", profile, err)
				}
				if active && string(readTestModelProfiles(t, h).Profiles[0].DefaultRole) != configured {
					t.Fatal("configured default did not persist to the active profile")
				}
			}
			put := func(id, fields string, status int) {
				t.Helper()
				body := fmt.Sprintf(`{"revision":%d,"launcher":"claude"%s}`, readTestModelRoles(t, h).Revision, fields)
				if w := h.do(http.MethodPut, "/api/v1/model-roles/"+id, body); w.Code != status {
					t.Fatalf("save role %s: %d %s", id, w.Code, w.Body)
				}
			}
			assertDefault("", "dev")
			put(SuperviseRole, `,"default":true`, http.StatusBadRequest)
			put("review", `,"default":true`, http.StatusOK)
			put("dev", `,"default":false`, http.StatusOK)
			assertDefault("review", "review")
			put("checker", `,"previous_id":"review"`, http.StatusOK)
			assertDefault("checker", "checker")
			put("checker", `,"default":false`, http.StatusOK)
			assertDefault("", "dev")
			put("checker", `,"default":true`, http.StatusOK)
			if w := h.do(http.MethodDelete, fmt.Sprintf("/api/v1/model-roles/checker?revision=%d", readTestModelRoles(t, h).Revision), ""); w.Code != http.StatusOK {
				t.Fatalf("delete configured default: %d %s", w.Code, w.Body)
			}
			assertDefault("", "dev")
		})
	}
}

func TestStandaloneModelRolesAndProfiles(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	ctx := t.Context()
	catalog := readTestModelRoles(t, h)
	for _, id := range []string{"fast", "daily", "dev", "review", "writing", "supervise"} {
		role, ok := catalog.Roles[id]
		if !ok || role.Launcher == "" || role.DisplayName == "" || role.Description == "" {
			t.Errorf("missing default role %q in %+v", id, catalog.Roles)
		}
	}
	if len(catalog.Roles) != 6 || !catalog.Roles["supervise"].BuiltIn || !catalog.Roles["supervise"].Inherited {
		t.Fatalf("initial roles: %+v", catalog)
	}

	desc := strings.Repeat("界", 500) // i18n-ignore: a multibyte limit fixture
	const prompt = "Check the test results first."
	body := fmt.Sprintf(`{"revision":%d,"display_name":"Verifier","description":%q,"launcher":"claude","model":"new-model","speed":"fast","prompt":%q}`, catalog.Revision, desc, prompt)
	path := "/api/v1/model-roles/0-verify"
	if response := h.do(http.MethodPut, path, body); response.Code != 200 {
		t.Fatalf("save role: %d %s", response.Code, response.Body.String())
	}
	if response := h.do(http.MethodPut, path, body); response.Code != 409 {
		t.Fatalf("stale role write: %d %s", response.Code, response.Body.String())
	}
	pick, err := c.PickTierCandidate(ctx, "0-verify", TierFacts{})
	if err != nil || pick.Tier.Model != "new-model" || pick.Tier.Speed != "fast" || pick.Tier.Prompt != prompt || pick.Tier.Description != desc {
		t.Fatalf("standalone dispatch pick: %+v, %v", pick, err)
	}

	response := h.do(http.MethodPut, "/api/v1/model-profiles/custom", `{"revision":0,"name":"Custom","capture":true}`)
	if response.Code != 200 {
		t.Fatalf("capture roles: %d %s", response.Code, response.Body.String())
	}
	captured := readTestModelProfiles(t, h).Profiles[0].Tiers
	if captured["0-verify"].Prompt != prompt || captured["supervise"].Launcher != "" {
		t.Fatalf("captured tiers: %+v", captured)
	}
	response = h.do(http.MethodPut, "/api/v1/model-profiles/custom", `{"revision":1,"name":"Custom","tiers":{"0-verify":{"launcher":"claude","model":"profile-model"}}}`)
	if response.Code != 200 {
		t.Fatalf("legacy profile edit: %d %s", response.Code, response.Body.String())
	}
	catalog = readTestModelRoles(t, h)
	if response := h.do(http.MethodPost, "/api/v1/model-profiles/custom/apply", ""); response.Code != 200 {
		t.Fatalf("apply role profile: %d %s", response.Code, response.Body.String())
	}
	active := readTestModelRoles(t, h)
	if active.Revision <= catalog.Revision || active.Roles["0-verify"].Model != "profile-model" ||
		active.Roles["0-verify"].Prompt != prompt || active.Roles["0-verify"].DisplayName != "Verifier" || len(active.Roles) != 2 {
		t.Fatalf("profile roles: %+v", active)
	}
	if response := h.do(http.MethodPost, "/api/v1/model-profiles/rollback", ""); response.Code != 200 {
		t.Fatalf("rollback: %d %s", response.Code, response.Body.String())
	}
	catalog = readTestModelRoles(t, h)
	if catalog.Roles["0-verify"].Model != "new-model" {
		t.Fatalf("rollback role catalog: %+v", catalog)
	}
	if response := h.do(http.MethodDelete, fmt.Sprintf("/api/v1/model-roles/fast?revision=%d", catalog.Revision), ""); response.Code != 200 {
		t.Fatalf("remove default role: %d %s", response.Code, response.Body.String())
	}
	if _, ok := readTestModelRoles(t, h).Roles["fast"]; ok {
		t.Fatal("deleted default role reappeared")
	}
}

func TestModelRoleRouteAllowsTwelveCustomRolesPlusSupervise(t *testing.T) {
	for _, source := range []string{"standalone", "active profile", "legacy profile"} {
		t.Run(source, func(t *testing.T) {
			_, h := newProfileRouteTestComponent(t)
			if source != "standalone" {
				body := `{"revision":0,"name":"Custom","capture":true}`
				if source == "legacy profile" {
					body = `{"revision":0,"name":"Custom","tiers":{"supervise":{"launcher":"claude","model":"legacy-supervision-model"}}}`
				}
				if w := h.do(http.MethodPut, "/api/v1/model-profiles/custom", body); w.Code != http.StatusOK {
					t.Fatalf("capture profile: %d %s", w.Code, w.Body.String())
				}
				if w := h.do(http.MethodPost, "/api/v1/model-profiles/custom/apply", ""); w.Code != http.StatusOK {
					t.Fatalf("apply profile: %d %s", w.Code, w.Body.String())
				}
			}
			catalog := readTestModelRoles(t, h)
			for count := len(catalog.Roles) - 1; count < MaxModelTiers; count++ {
				path := fmt.Sprintf("/api/v1/model-roles/extra-%d", count+1)
				body := fmt.Sprintf(`{"revision":%d,"launcher":"claude"}`, catalog.Revision)
				if w := h.do(http.MethodPut, path, body); w.Code != http.StatusOK {
					t.Fatalf("add custom role %d: %d %s", count+1, w.Code, w.Body.String())
				}
				catalog = readTestModelRoles(t, h)
			}
			if len(catalog.Roles) != MaxModelTiers+1 || !catalog.Roles[SuperviseRole].BuiltIn || catalog.Roles[SuperviseRole].RoleKind != "system" {
				t.Fatalf("full role catalog: %+v", catalog.Roles)
			}
			for handle, role := range catalog.Roles {
				if handle != SuperviseRole && role.RoleKind != "worker" {
					t.Fatalf("worker %q has kind %q", handle, role.RoleKind)
				}
			}
			body := fmt.Sprintf(`{"revision":%d,"launcher":"claude"}`, catalog.Revision)
			if w := h.do(http.MethodPut, "/api/v1/model-roles/overflow", body); w.Code != http.StatusBadRequest {
				t.Fatalf("extra custom role: %d %s", w.Code, w.Body.String())
			}
			lastRole := fmt.Sprintf("/api/v1/model-roles/extra-%d", MaxModelTiers)
			body = fmt.Sprintf(`{"revision":%d,"launcher":"claude","aliases":["supervise"]}`, catalog.Revision)
			if w := h.do(http.MethodPut, lastRole, body); w.Code != http.StatusBadRequest {
				t.Fatalf("reserved alias: %d %s", w.Code, w.Body.String())
			}
			if source == "legacy profile" {
				h.settings = NewSettingsView("server", "conv-main", "server", "claude", "", nil, false)
				if w := h.do(http.MethodPost, "/api/v1/model-profiles/custom/apply", ""); w.Code != http.StatusOK {
					t.Fatalf("reapply legacy profile after disabling collaboration roles: %d %s", w.Code, w.Body.String())
				}
				profiles := readTestModelProfiles(t, h)
				body = fmt.Sprintf(`{"revision":%d,"name":"Updated","capture":true}`, profiles.Revision)
				if w := h.do(http.MethodPut, "/api/v1/model-profiles/custom", body); w.Code != http.StatusOK {
					t.Fatalf("recapture legacy profile after disabling collaboration roles: %d %s", w.Code, w.Body.String())
				}
				tiers := readTestModelProfiles(t, h).Profiles[0].Tiers
				if len(tiers) != MaxModelTiers+1 || tiers[SuperviseRole].Model != "legacy-supervision-model" {
					t.Fatalf("saved tiers after recapture: %+v", tiers)
				}
			}
		})
	}
}

func TestSupervisionRoleUsesOnePurposeBinding(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	h.base.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
		fields, _ := params.(map[string]any)
		if device == "server" && method == assistantwire.DeviceLaunchersModelCheck && fields["name"] == "claude" {
			return map[string]string{"agent": "claude"}, nil
		}
		return nil, assistantwire.ErrNoDevice
	})
	ctx := t.Context()
	catalog := readTestModelRoles(t, h)
	path := "/api/v1/model-roles/supervise"
	body := fmt.Sprintf(`{"revision":%d,"launcher":"claude","model":"supervision-model","prompt":"Look for missing evidence."}`, catalog.Revision)
	response := h.do(http.MethodPut, path, body)
	if response.Code != 200 {
		t.Fatalf("edit built-in role: %d %s", response.Code, response.Body.String())
	}
	stored, err := c.ModelRecord(ctx, PurposeSupervise)
	if err != nil || stored.Binding.Model != "supervision-model" {
		t.Fatalf("role did not save its purpose: %+v, %v", stored, err)
	}
	response = h.do(http.MethodPatch, "/api/v1/model-config/purposes/assistant.supervise",
		fmt.Sprintf(`{"revision":%d,"model":"from-purpose"}`, stored.Revision))
	if response.Code != 200 {
		t.Fatalf("edit purpose: %d %s", response.Code, response.Body.String())
	}
	catalog = readTestModelRoles(t, h)
	if got := catalog.Roles["supervise"]; got.Model != "from-purpose" || got.Prompt != "Look for missing evidence." || got.Inherited {
		t.Fatalf("edited purpose role: %+v", got)
	}
	if response := h.do(http.MethodDelete, fmt.Sprintf("%s?revision=%d", path, catalog.Revision), ""); response.Code != 400 {
		t.Fatalf("deleted built-in role: %d %s", response.Code, response.Body.String())
	}
	if response := h.do(http.MethodPut, path, fmt.Sprintf(`{"revision":%d,"inherit":true,"prompt":"Look for missing evidence."}`, catalog.Revision)); response.Code != 200 {
		t.Fatalf("restore inheritance: %d %s", response.Code, response.Body.String())
	}
	if got := readTestModelRoles(t, h).Roles["supervise"]; !got.Inherited || got.Model == "from-purpose" || got.Prompt != "Look for missing evidence." {
		t.Fatalf("restored built-in role: %+v", got)
	}
}

func TestDisabledRoleCatalogKeepsSavedRoles(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	ctx := t.Context()
	const path = "/api/v1/model-roles/custom"
	body := fmt.Sprintf(`{"revision":%d,"launcher":"claude","model":"example-model","prompt":"Check the result."}`, readTestModelRoles(t, h).Revision)
	if got := h.do(http.MethodPut, path, body); got.Code != http.StatusOK {
		t.Fatalf("save role: %d %s", got.Code, got.Body)
	}
	before := readTestModelRoles(t, h)
	writes := h.store.writes.Load()
	h.settings.collaborationRoles = false
	if got := h.do(http.MethodGet, "/api/v1/model-roles", ""); got.Code != http.StatusConflict {
		t.Fatalf("read while off: %d %s", got.Code, got.Body)
	}
	if got := h.do(http.MethodDelete, fmt.Sprintf("%s?revision=%d", path, before.Revision), ""); got.Code != http.StatusConflict {
		t.Fatalf("delete while off: %d %s", got.Code, got.Body)
	}
	if profile, err := c.ActiveTiers(ctx); err != nil || profile != nil {
		t.Fatalf("standalone roles while off: %+v, %v", profile, err)
	}
	if _, err := c.PickTierCandidate(ctx, "custom", TierFacts{}); err == nil {
		t.Fatal("resolved a standalone role while off")
	}
	h.settings.collaborationRoles = true
	after := readTestModelRoles(t, h)
	if before.Revision != after.Revision || !before.Roles["custom"].ModelTier.Equal(after.Roles["custom"].ModelTier) || h.store.writes.Load() != writes {
		t.Fatalf("disabling roles changed the saved catalog: before %+v, after %+v", before, after)
	}
}

func TestModelRolesWithDeletedActiveProfile(t *testing.T) {
	_, h := newProfileRouteTestComponent(t)
	if err := h.store.PutSetting(t.Context(), ModelProfileStateKey, ModelProfileState{Active: "deleted"}); err != nil {
		t.Fatal(err)
	}
	got := readTestModelRoles(t, h)
	if len(got.Roles) != 1 || !got.Roles[SuperviseRole].BuiltIn {
		t.Fatalf("supervision role was lost with the profile: %+v", got)
	}
}

func TestModelRoleReadonlyAndDelegationRoundTrip(t *testing.T) {
	_, h := newProfileRouteTestComponent(t)
	const path = "/api/v1/model-roles/guarded"
	put := func(body string, status int) {
		t.Helper()
		if w := h.do(http.MethodPut, path, body); w.Code != status {
			t.Fatalf("save role: %d %s", w.Code, w.Body.String())
		}
	}
	read := func() modelRolesView {
		t.Helper()
		return readTestModelRoles(t, h)
	}

	catalog := read()
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","permission_mode":"plan","readonly":true,"delegation_mode":"always"}`, catalog.Revision), http.StatusOK)
	role := read().Roles["guarded"]
	if !role.Readonly || role.Delegation() != assistantwire.DelegationModeAlways || role.PermissionMode != "plan" {
		t.Fatalf("saved role contract = %+v", role)
	}

	// An older client that does not know the fields keeps them.
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","model":"m2"}`, read().Revision), http.StatusOK)
	role = read().Roles["guarded"]
	if !role.Readonly || role.Delegation() != assistantwire.DelegationModeAlways || role.Model != "m2" {
		t.Fatalf("omitted role contract fields were not preserved: %+v", role)
	}

	revision := read().Revision
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","delegation_mode":"sometimes"}`, revision), http.StatusBadRequest)
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","readonly":true,"permission_mode":"bypassPermissions"}`, revision), http.StatusBadRequest)
	if w := h.do(http.MethodPut, "/api/v1/model-roles/supervise",
		fmt.Sprintf(`{"revision":%d,"launcher":"claude","readonly":true}`, revision)); w.Code != http.StatusBadRequest {
		t.Fatalf("read-only supervisor: %d %s", w.Code, w.Body.String())
	}

	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","readonly":false,"delegation_mode":"prefer"}`, read().Revision), http.StatusOK)
	role = read().Roles["guarded"]
	if role.Readonly || role.DelegationMode != "" {
		t.Fatalf("role contract was not cleared: %+v", role)
	}
}

func TestModelRolePipelineDefaultsRoundTripAndNormalize(t *testing.T) {
	_, h := newProfileRouteTestComponent(t)
	const path = "/api/v1/model-roles/reviewer"
	put := func(body string, status int) {
		t.Helper()
		if w := h.do(http.MethodPut, path, body); w.Code != status {
			t.Fatalf("save role: %d %s", w.Code, w.Body.String())
		}
	}
	read := func() modelRolesView {
		t.Helper()
		return readTestModelRoles(t, h)
	}

	catalog := read()
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","readonly":true,"pipeline_kind":"review","pipeline_worktree":true,"pipeline_contract":{"commit":true,"verdict":true}}`, catalog.Revision), http.StatusOK)
	role := read().Roles["reviewer"]
	if role.PipelineKind != assistantwire.RolePipelineStageKindReview || role.PipelineWorktree == nil || bool(*role.PipelineWorktree) ||
		role.PipelineContract == nil || !role.PipelineContract.Commit || !role.PipelineContract.Verdict {
		t.Fatalf("saved pipeline defaults = %+v", role.ModelTier)
	}

	// An older client that does not know the fields keeps them.
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","model":"m2"}`, read().Revision), http.StatusOK)
	role = read().Roles["reviewer"]
	if role.PipelineKind != assistantwire.RolePipelineStageKindReview || role.PipelineWorktree == nil || bool(*role.PipelineWorktree) || role.PipelineContract == nil {
		t.Fatalf("omitted pipeline defaults were not preserved: %+v", role.ModelTier)
	}

	// An empty contract clears the override; an unknown kind is refused before anything is written.
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","pipeline_contract":{}}`, read().Revision), http.StatusOK)
	if role = read().Roles["reviewer"]; role.PipelineContract != nil {
		t.Fatalf("empty pipeline contract was stored: %+v", role.PipelineContract)
	}
	put(fmt.Sprintf(`{"revision":%d,"launcher":"claude","pipeline_kind":"bogus"}`, read().Revision), http.StatusBadRequest)
}

func TestModelProfilePutCrossVersionTolerantDecoding(t *testing.T) {
	c, h := newProfileRouteTestComponent(t)
	ctx := t.Context()
	key, err := c.SealKey("test-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{{
		ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "base-model", BaseURL: "https://example.invalid"},
		KeySealed:       key,
	}}); err != nil {
		t.Fatal(err)
	}
	v := readTestModelProfiles(t, h)

	// Unknown optional fields from newer clients at top level, purposes, launchers, and tiers are ignored cleanly.
	tolerantBody := fmt.Sprintf(`{
		"revision": %d,
		"name": "Cross Version",
		"description": "Saved from newer client",
		"schema_version": 2,
		"ui_color": "amber",
		"purposes": {
			"assistant": {"provider": "launcher.gw", "model": "claude-opus-5-5", "effort": "high", "permission_mode": "auto", "thinking_budget": 4096, "future_flags": {"streaming": true}},
			"kb": {"provider": "launcher.gw", "model": "claude-haiku-5-5", "future_opt": "ignored"}
		},
		"launchers": {
			"gw": {"model": "base-model", "future_alias": "experimental"}
		},
		"tiers": {
			"strong": {"launcher": "gw", "model": "claude-opus-5-5", "speed": "fast", "description": "Primary tier", "future_tier_opt": 123}
		}
	}`, v.Revision)
	r := h.do(http.MethodPut, "/api/v1/model-profiles/cross", tolerantBody)
	if r.Code != http.StatusOK {
		t.Fatalf("tolerant PUT failed: %d %s", r.Code, r.Body.String())
	}
	var rawStored json.RawMessage
	if found, err := h.store.Setting(ctx, ModelProfilesKey, &rawStored); err != nil || !found {
		t.Fatalf("reading saved profile: found %t, %v", found, err)
	}
	for _, unknown := range []string{"schema_version", "ui_color", "thinking_budget", "future_flags", "future_opt", "future_alias", "future_tier_opt"} {
		if strings.Contains(string(rawStored), unknown) {
			t.Fatalf("unknown field %q was persisted: %s", unknown, rawStored)
		}
	}
	v = readTestModelProfiles(t, h)
	idx := slices.IndexFunc(v.Profiles, func(p ModelProfileView) bool { return p.ID == "cross" })
	if idx < 0 || v.Profiles[idx].Purposes["assistant"].Model != "claude-opus-5-5" ||
		v.Profiles[idx].Purposes["assistant"].PermissionMode != "auto" ||
		v.Profiles[idx].Tiers["core"].Speed != "fast" || !slices.Contains(v.Profiles[idx].Tiers["core"].Aliases, "strong") {
		// a tier named strong is read back as core, with strong kept as its alias (#14700)
		t.Fatalf("known fields lost on tolerant save: %+v", v.Profiles)
	}

	// Capture with unknown optional fields also succeeds.
	captureBody := fmt.Sprintf(`{"revision":%d,"name":"Captured Future","capture":true,"future_capture_mode":"full"}`, v.Revision)
	if r := h.do(http.MethodPut, "/api/v1/model-profiles/cross", captureBody); r.Code != http.StatusOK {
		t.Fatalf("tolerant capture PUT failed: %d %s", r.Code, r.Body.String())
	}
	rev := readTestModelProfiles(t, h).Revision

	// Invalid JSON, trailing junk, non-object shapes, invalid known fields, and forbidden credential/endpoint fields are rejected.
	rejectCases := []struct {
		name   string
		method string
		path   string
		body   string
		status int
	}{
		{"empty body", http.MethodPut, "/api/v1/model-profiles/cross", "", http.StatusBadRequest},
		{"null body", http.MethodPut, "/api/v1/model-profiles/cross", "null", http.StatusBadRequest},
		{"array body", http.MethodPut, "/api/v1/model-profiles/cross", "[]", http.StatusBadRequest},
		{"malformed json", http.MethodPut, "/api/v1/model-profiles/cross", `{"revision":1,"name":"X"`, http.StatusBadRequest},
		{"trailing junk", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X"} trailing`, rev), http.StatusBadRequest},
		{"second json object", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X"}{"extra":1}`, rev), http.StatusBadRequest},
		{"wrong revision type", http.MethodPut, "/api/v1/model-profiles/cross", `{"revision":"1","name":"X"}`, http.StatusBadRequest},
		{"negative revision", http.MethodPut, "/api/v1/model-profiles/cross", `{"revision":-1,"name":"X"}`, http.StatusBadRequest},
		{"wrong name type", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":123}`, rev), http.StatusBadRequest},
		{"invalid effort with unknown field", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","future_opt":true,"purposes":{"assistant":{"provider":"launcher.gw","effort":"bogus"}}}`, rev), http.StatusBadRequest},
		{"invalid speed with unknown field", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","future_opt":true,"tiers":{"strong":{"launcher":"gw","speed":"warp"}}}`, rev), http.StatusBadRequest},
		{"invalid category with unknown field", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","future_opt":true,"purposes":{"unknown.cat":{"model":"m"}}}`, rev), http.StatusBadRequest},
		{"config_dir still rejected", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","purposes":{"assistant":{"config_dir":"legacy"}}}`, rev), http.StatusBadRequest},
		{"forbidden top-level api_key", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","api_key":"secret"}`, rev), http.StatusBadRequest},
		{"forbidden uppercase API_KEY", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","API_KEY":"secret"}`, rev), http.StatusBadRequest},
		{"forbidden nested launcher base_url", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","launchers":{"gw":{"model":"m","base_url":"https://evil.invalid"}}}`, rev), http.StatusBadRequest},
		{"forbidden nested purpose token", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","purposes":{"assistant":{"model":"m","token":"secret"}}}`, rev), http.StatusBadRequest},
		{"forbidden nested tier headers", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","tiers":{"strong":{"launcher":"gw","headers":"X-Key: 1"}}}`, rev), http.StatusBadRequest},
		{"oversized body", http.MethodPut, "/api/v1/model-profiles/cross", fmt.Sprintf(`{"revision":%d,"name":"X","pad":%q}`, rev, strings.Repeat("a", 70<<10)), http.StatusRequestEntityTooLarge},
		{"rollback malformed json", http.MethodPost, "/api/v1/model-profiles/rollback", `{bad`, http.StatusBadRequest},
		{"rollback null body", http.MethodPost, "/api/v1/model-profiles/rollback", `null`, http.StatusBadRequest},
		{"rollback trailing junk", http.MethodPost, "/api/v1/model-profiles/rollback", `{} extra`, http.StatusBadRequest},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			before := h.store.writes.Load()
			res := h.do(tc.method, tc.path, tc.body)
			if res.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.status, res.Body.String())
			}
			if after := h.store.writes.Load(); before != after {
				t.Fatalf("rejected request wrote settings (%d to %d writes)", before, after)
			}
		})
	}
}
