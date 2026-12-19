//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestModelProfileSwitchRollbackPreservesSecretsAndNewConversationProfile(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	sealed, err := s.models().SealKey("test-key")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := s.models().SealKey("X-Test: test-header-secret")
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.models().SealKey("TEST_SECRET=test-env-secret")
	if err != nil {
		t.Fatal(err)
	}
	l := models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://example.invalid", Model: "test-original",
		SmallModel: "test-small", Effort: "low", Auth: "bearer", Args: []string{"test-argument"}, Proxy: "http://proxy.invalid",
		TimeoutMS: 123, MaxContext: 456, CompactWindow: 789, SubagentForce: true, Source: "test-source",
		CustomModel: "test-custom", CustomModelName: "Custom", CustomModelDescription: "Description",
		Models: []proto.ProviderModel{{ID: "test-original"}}}, KeySealed: sealed, HeadersSealed: headers, EnvSealed: env,
		Preset: "test-preset", DisplayName: "Current gateway", Created: time.Now().UTC()}
	putLaunchers(t, s, l)
	original := models.ModelRecord{Revision: 7, Binding: ModelBinding{Provider: "launcher.gw", Model: "test-chat", ConfigDir: models.AssistantConfigDirLegacy}}
	if err := st.PutSetting(ctx, models.ModelRecordKey("assistant"), original); err != nil {
		t.Fatal(err)
	}
	storeProfiles(t, st, models.ModelProfile{ID: "economy", Name: "Economy", Purposes: map[string]ModelBinding{"assistant": {Model: "test-selected"}},
		Launchers: map[string]models.LauncherModels{"gw": {Model: models.ProfileValue("test-economy"), SmallModel: models.ProfileValue(""), Effort: models.ProfileValue("high")}}})
	// Make the assistant's inherited provider match the existing explicit binding.
	setSettings(t, s, func(p *Settings) { p.Launcher = "gw" })
	by := models.ProfileActor{Kind: "device", Name: "Test device"}
	sw, err := s.models().ApplyModelProfile(ctx, "economy", by)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sw.Changed, []string{"assistant", "gw.model", "gw.small_model", "gw.effort"}) {
		t.Fatalf("changes: %+v", sw)
	}
	r, err := s.models().ModelRecord(ctx, "assistant")
	if err != nil || r.Revision != 8 || r.Binding != (ModelBinding{Provider: "launcher.gw", Model: "test-selected", ConfigDir: models.AssistantConfigDirLegacy}) {
		t.Fatalf("switch did not migrate legacy model-only binding or lost the new conversations' profile: %+v %v", r, err)
	}
	got := s.models().StoredLaunchers(ctx)[0]
	want := l
	want.Model, want.SmallModel, want.Effort, want.Updated = "test-economy", "", "high", got.Updated
	if !reflect.DeepEqual(got, want) {
		t.Fatal("switch changed credentials or non-model launcher fields")
	}
	state, err := s.models().ReadModelProfileState(ctx)
	if err != nil || state.Previous.Purposes["assistant"] != original.Binding || len(state.Events) != 1 || state.By != by {
		t.Fatalf("switch did not save history and rollback: %+v %v", state, err)
	}
	if f.eventTypes() != "model_profile" || len(f.managed["server"]) != 1 {
		t.Fatalf("switch was not published: %s", f.eventTypes())
	}

	// Repeating the same switch must preserve the rollback, cached context and preferences.
	before, puts := profileStoreSnapshot(st.memStore)
	cached := &prompts.Snapshot{Now: time.Now(), Zone: "UTC"}
	s.live.snap, s.live.at = cached, time.Now()
	profile, _, _ := s.prefs.profile.Snapshot()
	cacheAt, prefsAt := s.live.at, time.Now()
	s.prefs.profile.Replace(profile, prefsAt)
	f.mu.Lock()
	calls := len(f.calls)
	f.mu.Unlock()
	if sw, err := s.models().ApplyModelProfile(ctx, "economy", by); err != nil || len(sw.Changed) != 0 {
		t.Fatalf("repeat switch: %+v %v", sw, err)
	}
	requireProfileStoreUnchanged(t, st.memStore, before, puts)
	if _, at, _ := s.prefs.profile.Snapshot(); s.live.snap != cached || s.live.at != cacheAt || at != prefsAt || f.eventTypes() != "model_profile" {
		t.Fatal("no-op switch invalidated caches or broadcast an event")
	}
	f.mu.Lock()
	for _, call := range f.calls[calls:] {
		if call.Method == assistantwire.DeviceLaunchersManaged || call.Method == assistantwire.DeviceLaunchersModelCheck {
			f.mu.Unlock()
			t.Fatal("no-op switch pushed or checked launcher models")
		}
	}
	f.mu.Unlock()

	// The new conversations' profile and credentials edited after the switch must survive rollback and redo.
	r.Binding.ConfigDir = ""
	if err := st.PutSetting(ctx, models.ModelRecordKey("assistant"), r); err != nil {
		t.Fatal(err)
	}
	rotated, err := s.models().SealKey("rotated-test-key")
	if err != nil {
		t.Fatal(err)
	}
	got.KeySealed, got.Proxy, got.DisplayName = rotated, "http://later-proxy.invalid", "Later display name"
	putLaunchers(t, s, got)
	for _, redo := range []bool{false, true} {
		if _, err := s.models().RollbackModelProfile(ctx, by); err != nil {
			t.Fatal(err)
		}
		r, err = s.models().ModelRecord(ctx, "assistant")
		if err != nil || r.Binding.ConfigDir != "" {
			t.Fatalf("rollback restored an obsolete profile for new conversations: %+v %v", r, err)
		}
		wantBinding, wantModel := original.Binding, l.Model
		wantBinding.ConfigDir = ""
		if redo {
			wantBinding, wantModel = ModelBinding{Provider: "launcher.gw", Model: "test-selected"}, "test-economy"
		}
		if r.Binding != wantBinding {
			t.Fatalf("rollback/redo binding: %+v", r.Binding)
		}
		rolled := s.models().StoredLaunchers(ctx)[0]
		if rolled.Model != wantModel || rolled.KeySealed != rotated || rolled.HeadersSealed != headers || rolled.EnvSealed != env ||
			rolled.Proxy != "http://later-proxy.invalid" || rolled.DisplayName != "Later display name" {
			t.Fatal("rollback lost current credentials or non-model fields")
		}
	}
	view := profilesOf(t, s)
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{sealed, rotated, headers, env, "rotated-test-key", "test-header-secret", "test-env-secret", "key_sealed", "headers_sealed", "env_sealed", "base_url", "test-argument", "test-preset"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("profile response contains credentials or non-model data: %q", secret)
		}
	}
	if view.Active != "economy" || len(view.Events) != 3 || view.Events[0].Action != "rollback" {
		t.Fatalf("rollback/redo history: %+v", view)
	}
}

// profileFailures fail one read or the entire atomic batch of their store, without bypassing memStore's atomic behavior.
type profileFailures struct {
	readKey    string
	writeError error
	readError  error
	batches    int
}

func (st *profileFailures) store(m *memStore) *memOver {
	return &memOver{memStore: m, setting: func(ctx context.Context, key string, out any) (bool, error) {
		if key == st.readKey {
			return false, st.readError
		}
		return m.Setting(ctx, key, out)
	}, putSettings: func(ctx context.Context, values map[string]any) error {
		st.batches++
		if st.writeError != nil {
			return st.writeError
		}
		return m.PutSettings(ctx, values)
	}}
}

func TestModelProfilesFailuresAreAtomicAndPropagated(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		operation string
		failures  []string
	}{
		{"view", []string{models.ModelProfilesKey, models.ModelProfileStateKey, models.LaunchersManagedKey, models.ModelRecordKey("assistant")}},
		{"capture", []string{models.LaunchersManagedKey, models.ModelRecordKey("assistant")}},
		{"switch", []string{models.ModelProfilesKey, models.ModelProfileStateKey, models.LaunchersManagedKey, models.ModelRecordKey("assistant"), "write", "non-atomic"}},
		{"rollback", []string{models.ModelProfileStateKey, models.LaunchersManagedKey, models.ModelRecordKey("assistant"), "write", "non-atomic"}},
		{"save", []string{models.ModelProfilesKey, models.ModelProfileStateKey, models.LaunchersManagedKey, "write", "non-atomic"}},
		{"delete", []string{models.ModelProfilesKey, models.ModelProfileStateKey, "write", "non-atomic"}},
		{"deactivate", []string{models.ModelProfileStateKey, "write", "non-atomic"}},
		{"clear", []string{models.ModelProfilesKey, models.ModelProfileStateKey, "write", "non-atomic"}},
	} {
		for _, failure := range tc.failures {
			t.Run(tc.operation+"/"+failure, func(t *testing.T) {
				s, f, st := modelService(t)
				f.hello.Models.AI = ai.Config{API: "responses", BaseURL: "https://example.invalid", APIKey: "test-key", Model: "test-original"}
				putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "test-original"}})
				storeProfiles(t, st, models.ModelProfile{ID: "selected", Name: "Selected", Purposes: map[string]ModelBinding{"assistant": {Model: "test-selected"}},
					Launchers: map[string]models.LauncherModels{"gw": {Model: models.ProfileValue("test-selected")}}})
				if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "selected", Previous: &models.ModelProfileImage{Profile: "before",
					Purposes: map[string]ModelBinding{"assistant": {Model: "test-before"}}, Launchers: map[string]models.LauncherModels{"gw": {Model: models.ProfileValue("test-before")}}}}); err != nil {
					t.Fatal(err)
				}
				failed := errors.New("test database failure")
				faults := &profileFailures{readError: failed}
				failing := faults.store(st.memStore)
				s.setStore(func() Store { return failing })
				switch failure {
				case "write":
					faults.writeError = failed
				case "non-atomic":
					// Only Store's methods: no PutSettings, like a store without transaction support.
					s.setStore(func() Store { return &storeOver{Store: failing} })
				default:
					faults.readKey = failure
				}
				before, puts := profileStoreSnapshot(st.memStore)
				cached := &prompts.Snapshot{Now: time.Now(), Zone: "UTC"}
				s.live.snap = cached
				var err error
				switch tc.operation {
				case "view":
					_, err = s.models().ModelProfilesView(ctx)
				case "capture":
					_, _, _, err = s.models().CaptureModels(ctx)
				case "switch":
					_, err = s.models().ApplyModelProfile(ctx, "selected", models.ProfileActor{})
				case "rollback":
					_, err = s.models().RollbackModelProfile(ctx, models.ProfileActor{})
				case "save":
					_, err = s.models().SaveModelProfile(ctx, nil, "selected", models.ProfileActor{}, func(p *models.ModelProfile, _ bool) error { p.Name = "Edited"; return nil })
				case "delete":
					err = s.models().DeleteModelProfile(ctx, nil, "selected", models.ProfileActor{})
				case "deactivate":
					err = s.models().DeactivateModelProfile(ctx, models.ProfileActor{})
				case "clear":
					err = s.models().ClearModelProfiles(ctx, nil, models.ProfileActor{})
				}
				want := failed
				if failure == "non-atomic" {
					want = models.ErrModelProfileAtomicStore
				}
				if !errors.Is(err, want) {
					t.Fatalf("failure not propagated: %v, want %v", err, want)
				}
				requireProfileStoreUnchanged(t, st.memStore, before, puts)
				if s.live.snap != cached || f.eventTypes() != "" || len(f.managed) != 0 {
					t.Fatal("failed operation invalidated the cache or pushed configuration")
				}
			})
		}
	}
}

func TestModelProfileMissingLauncherRejectedBeforeTransaction(t *testing.T) {
	for _, scope := range []string{"launcher fields", "purpose provider"} {
		for _, rollback := range []bool{false, true} {
			t.Run(scope+"/"+map[bool]string{false: "switch", true: "rollback"}[rollback], func(t *testing.T) {
				s, f, st := modelService(t)
				ctx := context.Background()
				purposes := map[string]ModelBinding{"assistant": {Model: "test-before"}}
				launchers := map[string]models.LauncherModels{"missing": {Model: models.ProfileValue("test-model")}}
				if scope == "purpose provider" {
					purposes["assistant"] = ModelBinding{Provider: "launcher.missing", Model: "test-before"}
					launchers = nil
				}
				storeProfiles(t, st, models.ModelProfile{ID: "selected", Name: "Selected", Purposes: purposes, Launchers: launchers})
				if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "selected", Previous: &models.ModelProfileImage{
					Profile: "before", Purposes: purposes, Launchers: launchers}}); err != nil {
					t.Fatal(err)
				}
				faults := &profileFailures{}
				fs := faults.store(st.memStore)
				s.setStore(func() Store { return fs })
				before, puts := profileStoreSnapshot(st.memStore)
				var err error
				if rollback {
					_, err = s.models().RollbackModelProfile(ctx, models.ProfileActor{})
				} else {
					_, err = s.models().ApplyModelProfile(ctx, "selected", models.ProfileActor{})
				}
				if err == nil || faults.batches != 0 {
					t.Fatalf("missing launcher was not rejected before writing: %v, batches %d", err, faults.batches)
				}
				requireProfileStoreUnchanged(t, st.memStore, before, puts)
				if f.eventTypes() != "" {
					t.Fatal("failed operation broadcast")
				}
			})
		}
	}
}

func TestModelProfilesRoutesRolesRevisionsAndLocales(t *testing.T) {
	s, _, st := modelService(t)
	for _, path := range []string{"GET /api/v1/model-profiles", "PUT /api/v1/model-profiles/{id}", "DELETE /api/v1/model-profiles/{id}",
		"DELETE /api/v1/model-profiles", "POST /api/v1/model-profiles/{id}/apply",
		"POST /api/v1/model-profiles/rollback", "POST /api/v1/model-profiles/deactivate"} {
		if !slices.Contains(s.Routes(), path) {
			t.Fatalf("unregistered route: %s", path)
		}
	}
	for _, tt := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", "/api/v1/model-profiles/custom", `{"name":"Custom"}`, 400},
		{"PUT", "/api/v1/model-profiles/custom", `{"revision":1,"name":"Custom"}`, 409},
		{"PUT", "/api/v1/model-profiles/custom", `{"revision":0,"name":"Custom","api_key":"secret"}`, 400},
		{"PUT", "/api/v1/model-profiles/rollback", `{"revision":0,"name":"Invalid"}`, 400},
		{"POST", "/api/v1/model-profiles/missing/apply", "", 404},
		{"POST", "/api/v1/model-profiles/rollback", "", 409},
		{"DELETE", "/api/v1/model-profiles?revision=invalid", "", 400},
		{"DELETE", "/api/v1/model-profiles?revision=-1", "", 400},
	} {
		before, puts := profileStoreSnapshot(st.memStore)
		r := request(s, tt.method, tt.path, tt.body)
		if r.Code != tt.status {
			t.Fatalf("%s %s: %d %s", tt.method, tt.path, r.Code, r.Body.String())
		}
		requireProfileStoreUnchanged(t, st.memStore, before, puts)
	}
	for _, lang := range i18n.Langs {
		for _, route := range []struct{ method, path string }{
			{"PUT", "/api/v1/model-profiles/performance"},
			{"DELETE", "/api/v1/model-profiles/performance"},
			{"DELETE", "/api/v1/model-profiles"},
			{"POST", "/api/v1/model-profiles/performance/apply"},
			{"POST", "/api/v1/model-profiles/deactivate"},
		} {
			res, err := serveHTTP(context.Background(), s, assistantwire.HTTPRequest{Method: route.method, Path: route.path,
				Header: map[string][]string{RoleHeader: {"answer"}, "Accept-Language": {string(lang)}},
				Body:   json.RawMessage(`{"revision":1,"name":"Edited"}`)}, s.lang)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != http.StatusForbidden || !strings.Contains(string(res.Body), i18n.T(lang, "assistant-model_profiles.err_role")) {
				t.Fatalf("role or locale %s: %d %s", lang, res.Status, res.Body)
			}
		}
	}
	if r := request(s, "PUT", "/api/v1/model-profiles/custom", `{"revision":0,"name":"Custom","purposes":{"agent.new":{"model":"test-inherited"}}}`); r.Code != 200 {
		t.Fatalf("saving inherited model-only override: %d %s", r.Code, r.Body.String())
	}
	if r := request(s, "DELETE", "/api/v1/model-profiles/custom?revision=0", ""); r.Code != 409 {
		t.Fatalf("stale delete: %d %s", r.Code, r.Body.String())
	}
	if r := request(s, "DELETE", "/api/v1/model-profiles/custom?revision=1", ""); r.Code != 200 {
		t.Fatalf("delete: %d %s", r.Code, r.Body.String())
	}
}

func TestModelProfileAtomicMemoryStoreAndDownStore(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	if err := st.PutSetting(ctx, "original", "before"); err != nil {
		t.Fatal(err)
	}
	before, puts := profileStoreSnapshot(st)
	if err := st.PutSettings(ctx, map[string]any{"original": "after", "invalid": make(chan int)}); err == nil {
		t.Fatal("invalid JSON value was accepted")
	}
	requireProfileStoreUnchanged(t, st, before, puts)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := st.PutSettings(cancelled, map[string]any{"original": "after"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	requireProfileStoreUnchanged(t, st, before, puts)
	down := &downStore{memStore: st}
	down.failing(true)
	if err := down.PutSettings(ctx, map[string]any{"original": "after"}); err == nil {
		t.Fatal("downStore bypassed atomic failure")
	}
	requireProfileStoreUnchanged(t, st, before, puts)
	down.failing(false)
	if err := down.PutSettings(ctx, map[string]any{"original": "after", "second": true}); err != nil {
		t.Fatal(err)
	}
	if values, n := profileStoreSnapshot(st); len(values) != 2 || n != puts+2 {
		t.Fatal("atomic batch was not committed")
	}
}

func TestModelProfileRollbackNoOpPreservesPreviousAndCaches(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	binding := ModelBinding{Model: "test-current", ConfigDir: models.AssistantConfigDirLegacy}
	if err := st.PutSetting(ctx, models.ModelRecordKey("assistant"), models.ModelRecord{Revision: 4, Binding: binding}); err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "test-current"}})
	if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "selected", Previous: &models.ModelProfileImage{
		Profile: "selected", Purposes: map[string]ModelBinding{"assistant": {Model: "test-current"}},
		Launchers: map[string]models.LauncherModels{"gw": {Model: models.ProfileValue("test-current")}}}}); err != nil {
		t.Fatal(err)
	}
	cached := &prompts.Snapshot{Now: time.Now(), Zone: "UTC"}
	s.live.snap, s.live.at = cached, time.Now()
	profile, _, _ := s.prefs.profile.Snapshot()
	cacheAt, prefsAt := s.live.at, time.Now()
	s.prefs.profile.Replace(profile, prefsAt)
	before, puts := profileStoreSnapshot(st.memStore)
	if sw, err := s.models().RollbackModelProfile(ctx, models.ProfileActor{}); err != nil || len(sw.Changed) != 0 {
		t.Fatalf("no-op rollback: %+v %v", sw, err)
	}
	requireProfileStoreUnchanged(t, st.memStore, before, puts)
	if _, at, _ := s.prefs.profile.Snapshot(); s.live.snap != cached || s.live.at != cacheAt || at != prefsAt || f.eventTypes() != "" || len(f.managed) != 0 {
		t.Fatal("no-op rollback invalidated caches or pushed an event")
	}
}

func TestPresetHostSettingsApproval(t *testing.T) {
	f := newFakeHub().withMachine()
	f.launcherList = companionLaunchers()
	s := newTestService(t, f)
	putTierProfiles(t, s, "economy", map[string]models.ModelTier{"agy-work": {Launcher: "agy"}}, nil)
	call := ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "c1",
		Arguments: json.RawMessage(`{"action":"set","key":"model_profiles.tiers","value":{"tier":"agy-work","host":"herdr","profiles":["economy"]}}`)}
	out := runSpeedTool11141(t, s, f, call, true)
	if out.result.IsError || out.card == nil || !strings.Contains(out.card.Summary, "agy · herdr") {
		t.Fatalf("host edit approval: %+v, card %+v", out.result, out.card)
	}
	ps, _ := storedTiers(t, s)
	tier, ok := tierOf(ps, "economy", "agy-work")
	if !ok || tier.StartHost() != "herdr" {
		t.Fatalf("saved tier = %+v, want host herdr", tier)
	}
}

// The snapshot's model profile line lists the Agent presets with what each runs on and is for.
func TestGoldenAssistantSnapshotTiers(t *testing.T) {
	golden(t, "assistant_snapshot.tiers", prompts.RenderSnapshot(prompts.Snapshot{Now: time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC), Zone: "UTC",
		ModelProfile: &prompts.SnapshotProfile{ID: "performance", Name: "Performance", Tiers: []prompts.SnapshotTier{
			{Name: "review", Launcher: "gw", Model: "gw/model-x", Effort: "high", Speed: "fast", Description: "Code review and design"},
			{Name: "dev", Launcher: "claude", More: 2, Aliases: []string{"standard", "bulk"}},
		}}}))
}

// A model saved before tiers were held to the model id rule blocks nothing: capturing leaves it out, a switch and
// an edit of something else pass over it, and a tier edit checks only the tier it edits.
func TestLegacyTierModelBlocksNothing(t *testing.T) {
	s, _, st := modelService(t)
	setCollaborationRoles(t, s, true)
	ctx := context.Background()
	for _, id := range []string{"assistant", "agent.new"} {
		if err := st.PutSetting(ctx, models.ModelRecordKey(id), models.ModelRecord{Revision: 1, Binding: ModelBinding{Provider: "launcher.claude", Model: "old+model"}}); err != nil {
			t.Fatal(err)
		}
	}
	_, _, tiers, err := s.models().CaptureModels(ctx)
	if err != nil || len(tiers) != 5 || tiers["daily"].Model != "" || tiers["dev"].Model != "" {
		t.Fatalf("unexpected captured tiers: %+v, %v", tiers, err)
	}
	old := map[string]models.ModelTier{"strong": {Launcher: "claude", Model: "old+model"}, "standard": {Launcher: "claude", Model: "old+model"}}
	storeProfiles(t, st, models.ModelProfile{ID: "economy", Name: "Economy", Tiers: old}, models.ModelProfile{ID: "performance", Name: "Performance"})
	if _, err := s.models().ApplyModelProfile(ctx, "economy", models.ProfileActor{Kind: "hub"}); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if _, err := s.models().SaveModelProfile(ctx, nil, "economy", models.ProfileActor{Kind: "hub"}, func(p *models.ModelProfile, _ bool) error {
		p.Description = "edited"
		return nil
	}); err != nil {
		t.Fatalf("an edit of something else: %v", err)
	}
	if _, err := s.models().SaveModelProfile(ctx, nil, "economy", models.ProfileActor{Kind: "hub"}, func(p *models.ModelProfile, _ bool) error {
		p.Tiers["bulk"] = models.ModelTier{Launcher: "claude", Model: "new+model"}
		return nil
	}); err == nil {
		t.Fatal("a new tier with a model that is no model id was saved")
	}
	if _, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"strong","model":"good-model","profiles":["economy"]}`)); err != nil {
		t.Fatalf("fixing one tier stopped on the other: %v", err)
	}
	if _, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"standard","model":"bad+model","profiles":["economy"]}`)); err == nil {
		t.Fatal("an edit to a model that is no model id was accepted")
	}
}

func TestProfileSettingsRequireSavedProfilesForProfileEdits(t *testing.T) {
	s, f, store := modelService(t)
	setCollaborationRoles(t, s, true)
	ctx := t.Context()
	before, puts := profileStoreSnapshot(store.memStore)
	if _, err := s.getModelProfileBindings(ctx); !errors.Is(err, models.ErrModelProfileEmpty) {
		t.Fatalf("reading profile bindings: %v", err)
	}
	roles, err := s.getModelTiers(ctx)
	if err != nil || !strings.Contains(roles, "@dev") || !strings.Contains(roles, "@supervise") {
		t.Fatalf("reading standalone roles: %q, %v", roles, err)
	}
	proposal, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"daily","description":"Use for planning and reminders."}`))
	if err != nil || proposal == nil || proposal.apply == nil {
		t.Fatalf("preparing a standalone tier edit: %+v, %v", proposal, err)
	}
	for _, set := range []struct {
		apply func(context.Context, json.RawMessage) (*ownChange, error)
		value string
	}{
		{s.setModelTiers, `{"tier":"dev","launcher":"claude","profiles":["performance"]}`},
		{s.setModelProfileBindings, `{"profile":"performance","purposes":{"agent.new":{}}}`},
	} {
		if _, err := set.apply(ctx, json.RawMessage(set.value)); !errors.Is(err, models.ErrModelProfileEmpty) {
			t.Fatalf("writing profile settings: %v", err)
		}
	}
	requireProfileStoreUnchanged(t, store.memStore, before, puts)
	if f.eventTypes() != "" {
		t.Fatal("empty profile settings published a change")
	}
}

// A rollback can put a profile deleted since back in use: the snapshot and a start on a tier say so.

func TestSettingsEditsStandaloneRole(t *testing.T) {
	s, _, _ := modelService(t)
	setCollaborationRoles(t, s, true)
	ctx := t.Context()
	proposal, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"writing","model":"draft-model","prompt":"Start with an outline."}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := proposal.apply(ctx); err != nil {
		t.Fatal(err)
	}
	roles, err := s.models().ActiveTiers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := roles.Tiers["writing"]; got.Model != "draft-model" || got.Prompt != "Start with an outline." {
		t.Fatalf("standalone setting did not update the role: %+v", got)
	}
}
