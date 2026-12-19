//go:build !assistant_shard || assistant_models

package assistant

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExternalUnreadablePickBookCannotFallBackAnExternalConversation(t *testing.T) {
	s, f, l := externalPickFixture(t)
	pickExternal(t, s, l, "vendor/model-one")
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Launcher: l.Name})
	st := &downStore{memStore: s.store().(*memStore)}
	again := newServiceOn(t, f, st)
	_ = again.settings(t.Context())
	_ = again.isGuest(t.Context(), "server", "main")
	st.failing(true)
	for _, params := range []map[string]any{{}, {"model": "vendor/model-one"}} {
		if err := again.sendModel(t.Context(), "server", "main", params, i18n.En); err == nil || params["launcher"] != nil || params["external"] != nil {
			t.Fatalf("an unreadable external selection fell back: %v %v", params, err)
		}
	}
	st.failing(false)
	params, err := send(t, again, "main", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	externalExecutionOf(t, params, l)
}

func TestExternalCannotBeConfiguredForAnyPurpose(t *testing.T) {
	s, _, l := externalPickFixture(t)
	binding := ModelBinding{Provider: models.LauncherProvider(l.Name), Model: "vendor/model-one"}
	st := s.store().(*memStore)
	_ = s.models().ModelProviders(t.Context())
	_ = s.schedule().TaskViews(t.Context())
	// Provider discovery also initializes the enabled node's external directory asynchronously.
	// Finish that observable cache write before checking that every rejected edit writes nothing.
	waitFor(t, "the fixture's external directory initialization", func() bool {
		s.models().ModelsConfigState().ZshrcMu.Lock()
		defer s.models().ModelsConfigState().ZshrcMu.Unlock()
		return s.models().ModelsConfigState().ExternalRefresh["server"] == nil && slices.ContainsFunc(s.models().ModelsConfigState().Zshrc["server"], func(x proto.Launcher) bool { return x.Name == l.Name })
	})
	s.waitWorkEvents()
	before, puts := profileStoreSnapshot(st)
	for _, p := range models.ModelPurposes {
		if err := s.models().SaveModelRecord(t.Context(), p.ID, 0, binding); err == nil {
			t.Fatalf("external default saved for %s", p.ID)
		}
		if err := s.models().ValidateModel(t.Context(), p, binding, nil); err == nil {
			t.Fatalf("external default validated for %s", p.ID)
		}
	}
	if _, err := s.models().ApiConfig(t.Context(), binding); err == nil {
		t.Fatal("external connection became a direct API/CLI call")
	}
	for _, id := range []string{"assistant", "agent.new", "inbox.triage", "kb", "supervise.background"} {
		r := modelRequest(s, "PUT", id, fmt.Sprintf(`{"revision":0,"provider":%q,"model":"vendor/model-one"}`, binding.Provider))
		if r.Code == 200 {
			t.Fatalf("external default saved over HTTP for %s: %s", id, r.Body.String())
		}
	}
	r := request(s, "PUT", "/api/v1/assistant", fmt.Sprintf(`{"launcher":%q}`, l.Name))
	if r.Code != 400 {
		t.Fatalf("assistant launcher: %d %s", r.Code, r.Body.String())
	}
	if _, err := s.updateSettings(t.Context(), func(v *Settings) error { v.Launcher = l.Name; return nil }); err == nil {
		t.Fatal("external connection entered assistant settings directly")
	}
	value, _ := json.Marshal(l.Name)
	if _, err := s.setLauncher(t.Context(), value); err == nil {
		t.Fatal("settings tool offered external as the global default")
	}
	requireProfileStoreUnchanged(t, st, before, puts)
}

func TestExternalStoredConfigurationIsRejectedAtResolution(t *testing.T) {
	for _, id := range []string{"assistant", "agent.new", "inbox.triage", "kb", models.PurposeSupervise, models.PurposeLarkAgent} {
		t.Run(id, func(t *testing.T) {
			s, _, l := externalPickFixture(t)
			if err := s.store().PutSetting(t.Context(), models.ModelRecordKey(id), models.ModelRecord{Revision: 3,
				Binding: ModelBinding{Provider: models.LauncherProvider(l.Name), Model: "vendor/model-one"}}); err != nil {
				t.Fatal(err)
			}
			_, err := s.models().ResolveModel(t.Context(), id)
			requireExternalError(t, err, "purpose_unsupported")
			if err := s.models().ApplyModel(t.Context(), id, map[string]any{}); err == nil {
				t.Fatal("stored external purpose reached execution")
			}
		})
	}
	// Legacy hub/settings defaults cannot become an external fallback either.
	s, f, l := externalPickFixture(t)
	if err := s.store().PutSetting(t.Context(), models.ModelRecordKey("assistant"), models.ModelRecord{}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.hello.Assistant.Launcher = l.Name
	f.mu.Unlock()
	s.prefs.profile.Replace(new(storedSettings{}.With(Settings{Main: "main", MachineID: "server", Launcher: l.Name})), time.Time{})
	_, err := s.models().ResolveModel(t.Context(), "assistant")
	requireExternalError(t, err, "purpose_unsupported")
}

func TestExternalCannotEnterProfilesTiersOrManagedProviders(t *testing.T) {
	s, f, l := externalPickFixture(t)
	binding := ModelBinding{Provider: models.LauncherProvider(l.Name), Model: "vendor/model-one"}
	for _, p := range []models.ModelProfile{
		{ID: "sample", Name: "Sample", Purposes: map[string]ModelBinding{"assistant": binding}},
		{ID: "sample", Name: "Sample", Launchers: map[string]models.LauncherModels{l.Name: {Model: models.ProfileValue("vendor/model-one")}}},
		{ID: "sample", Name: "Sample", Tiers: map[string]models.ModelTier{"standard": {Launcher: l.Name, Model: "vendor/model-one"}}},
	} {
		p := p
		requireExternalError(t, models.CheckModelProfile(&p, nil), "purpose_unsupported")
		if _, err := s.models().SaveModelProfile(t.Context(), nil, "sample", models.ProfileActor{Kind: "user"}, func(out *models.ModelProfile, _ bool) error {
			*out = p
			return nil
		}); err == nil {
			t.Fatalf("external connection entered a saved profile: %+v", p)
		}
	}
	requireExternalError(t, models.CheckModelTiers(map[string]models.ModelTier{"standard": {Launcher: l.Name}}), "purpose_unsupported")
	requireExternalError(t, settings.CheckTierLauncher(t.Context(), settingsHost{s, s}, l.Name), "purpose_unsupported")
	requireExternalError(t, models.LauncherInput{Name: l.Name}.Check(), "purpose_unsupported")
	if _, err := s.models().SaveLauncher(t.Context(), models.LauncherInput{Name: l.Name}, nil); err == nil {
		t.Fatal("external namespace became a hub-managed provider")
	}
	for _, kind := range []string{"api", "launcher"} {
		r := request(s, "POST", "/api/v1/launchers", fmt.Sprintf(`{"name":%q,"kind":%q,"base_url":"https://example.invalid","model":"vendor/model-one"}`, l.Name, kind))
		if r.Code != 400 {
			t.Fatalf("external namespace provider %s: %d %s", kind, r.Code, r.Body.String())
		}
	}
	// Old persisted profiles and rollback images must fail at use, not merely at save.
	st := s.store().(*memStore)
	if err := st.PutSettings(t.Context(), map[string]any{
		models.ModelProfilesKey: models.ModelProfiles{Revision: 1, Profiles: []models.ModelProfile{{ID: "old", Name: "Old",
			Tiers: map[string]models.ModelTier{"standard": {Launcher: l.Name}}}}},
		models.ModelProfileStateKey: models.ModelProfileState{Active: "old", Previous: &models.ModelProfileImage{Purposes: map[string]ModelBinding{"assistant": binding}}},
	}); err != nil {
		t.Fatal(err)
	}
	_, err := s.models().PickTierCandidate(t.Context(), "standard", models.TierFacts{})
	requireExternalError(t, err, "purpose_unsupported")
	if _, err := s.models().ApplyModelProfile(t.Context(), "old", models.ProfileActor{Kind: "user"}); err == nil {
		t.Fatal("an old external profile became active")
	}
	if _, err := s.models().RollbackModelProfile(t.Context(), models.ProfileActor{Kind: "user"}); err == nil {
		t.Fatal("an external rollback image became a default")
	}
	if len(f.sends) != 0 || len(f.starts) != 0 {
		t.Fatal("invalid external configuration reached execution")
	}
}

func TestExternalCodingAndResumeRequestsAreRefused(t *testing.T) {
	s, f, l := externalPickFixture(t)
	for _, resume := range []string{"", "thread-id"} {
		_, err := s.AgentStartParams(t.Context(), AgentStartParams{MachineID: "server", Params: map[string]any{
			"launcher": l.Name, "resume_session_id": resume, "external": &proto.ExternalExecution{Scope: proto.ExternalMainChatScope}}})
		if err == nil {
			t.Fatalf("coding start accepted external (resume=%q)", resume)
		}
	}
	if _, err := s.AgentResumeParams(t.Context(), AgentResumeParams{MachineID: "server", SessionID: "agent", Params: map[string]any{
		"launcher": l.Name, "external": &proto.ExternalExecution{Scope: proto.ExternalMainChatScope}}}); err == nil {
		t.Fatal("coding resume accepted external")
	}
	p, err := s.AgentStartParams(t.Context(), AgentStartParams{MachineID: "server", Params: map[string]any{
		"launcher": "claude", "external": map[string]any{"scope": proto.ExternalMainChatScope}}})
	if err != nil || p["external"] != nil || p["launcher"] != "claude" {
		t.Fatalf("ordinary coding semantics changed: %v %v", p, err)
	}
	if len(f.starts) != 0 || len(f.sends) != 0 {
		t.Fatal("refused coding request ran")
	}
}
