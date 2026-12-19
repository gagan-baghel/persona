//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func chatAliasFixture(t *testing.T) (*Service, *fakeHub, *settingsFaultStore) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	st := newSettingsFaultStore()
	s := newServiceOn(t, f, st)
	key, err := s.models().SealKey("chat-alias-test-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "chat", Kind: "api", API: "chat", BaseURL: "https://chat.example.com",
		Model: "gw/default", SonnetModel: "gw/sonnet", SmallModel: "gw/fast",
	}, KeySealed: key})
	return s, f, st
}

func clearChatAliasTiers(t *testing.T, s *Service) (int, string) {
	t.Helper()
	body := `{"kind":"api","api":"chat","base_url":"https://chat.example.com","model":"gw/default","small_model":"","sonnet_model":"","haiku_model":""}`
	return launcherCall(t, s, "PUT", "/api/v1/launchers/chat", body)
}

func putAliasRecord(t *testing.T, st *settingsFaultStore, key string, revision int64, binding ModelBinding) {
	t.Helper()
	if err := st.PutSetting(context.Background(), key, models.ModelRecord{Revision: revision, Binding: binding}); err != nil {
		t.Fatal(err)
	}
}

func TestChatSaveMigratesProfilesAndRollbackWithTheirOwnInheritance(t *testing.T) {
	s, f, st := chatAliasFixture(t)
	ctx := context.Background()
	setSettings(t, s, func(settings *Settings) { settings.Launcher = "chat" })
	putAliasRecord(t, st, models.ModelRecordKey("kb"), 2, ModelBinding{Provider: "launcher.other", Model: "current-other"})
	putAliasRecord(t, st, models.ModelRecordKey("assistant"), 2, ModelBinding{Provider: "launcher.other", Model: "current-other"})
	profiles := models.ModelProfiles{Revision: 7, Profiles: []models.ModelProfile{
		{ID: "one", Name: "One", Purposes: map[string]ModelBinding{
			"kb": {Provider: "launcher.chat", Model: "sonnet"}, purposeMeetingMinutes: {Model: "haiku"},
			"task.t1": {Model: "sonnet"},
		}, Launchers: map[string]models.LauncherModels{"chat": {Model: models.ProfileValue("sonnet"), Effort: models.ProfileValue("high")}}},
		{ID: "two", Name: "Two", Purposes: map[string]ModelBinding{
			"kb": {}, "extension.disabled": {Model: "sonnet"}, "task.t1": {Model: "sonnet"},
		}, Launchers: map[string]models.LauncherModels{"chat": {Model: models.ProfileValue("haiku")}}},
		{ID: "applicable", Name: "Applicable", Purposes: map[string]ModelBinding{
			"kb": {Provider: "launcher.chat", Model: "sonnet"},
		}, Launchers: map[string]models.LauncherModels{"chat": {Model: models.ProfileValue("sonnet")}}},
	}}
	state := models.ModelProfileState{Active: "one", Previous: &models.ModelProfileImage{Profile: "before", Purposes: map[string]ModelBinding{
		"kb": {Provider: "launcher.chat", Model: "sonnet"}, purposeMeetingMinutes: {Model: "haiku"},
	}, Launchers: map[string]models.LauncherModels{"chat": {Model: models.ProfileValue("haiku")}}}}
	if err := st.PutSettings(ctx, map[string]any{models.ModelProfilesKey: profiles, models.ModelProfileStateKey: state}); err != nil {
		t.Fatal(err)
	}
	if code, body := clearChatAliasTiers(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	var gotProfiles models.ModelProfiles
	if _, err := st.Setting(ctx, models.ModelProfilesKey, &gotProfiles); err != nil {
		t.Fatal(err)
	}
	if gotProfiles.Revision != 8 {
		t.Fatalf("profile revision = %d, want one increment", gotProfiles.Revision)
	}
	one, two := gotProfiles.Profiles[0], gotProfiles.Profiles[1]
	if one.Purposes["kb"].Model != "gw/sonnet" || one.Purposes[purposeMeetingMinutes].Model != "gw/fast" ||
		one.Purposes["task.t1"].Model != "sonnet" || *one.Launchers["chat"].Model != "gw/sonnet" || *one.Launchers["chat"].Effort != "high" {
		t.Fatalf("first profile = %+v", one)
	}
	if two.Purposes["extension.disabled"].Model != "gw/sonnet" || two.Purposes["extension.disabled"].Provider != "" ||
		two.Purposes["task.t1"].Model != "sonnet" || *two.Launchers["chat"].Model != "gw/fast" {
		t.Fatalf("profile overlay = %+v", two)
	}
	applicable := gotProfiles.Profiles[2]
	if applicable.Purposes["kb"].Model != "gw/sonnet" || *applicable.Launchers["chat"].Model != "gw/sonnet" {
		t.Fatalf("applicable profile = %+v", applicable)
	}
	gotState, err := s.models().ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gotState.Previous.Purposes["kb"].Model != "gw/sonnet" || gotState.Previous.Purposes[purposeMeetingMinutes].Model != "gw/fast" ||
		*gotState.Previous.Launchers["chat"].Model != "gw/fast" {
		t.Fatalf("rollback image = %+v", gotState.Previous)
	}
	if f.eventTypes() != "model_profile" {
		t.Fatalf("profile event = %q", f.eventTypes())
	}

	// The migrated rollback and profile can both be applied; neither sends an alias to the Chat gateway.
	if _, err := s.models().RollbackModelProfile(ctx, models.ProfileActor{Kind: "hub"}); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if got := modelRecordOf(t, s, "kb").Binding.Model; got != "gw/sonnet" {
		t.Fatalf("rollback model = %q", got)
	}
	if config, err := s.models().ApiConfig(ctx, ModelBinding{Provider: "launcher.chat"}); err != nil || config.Model != "gw/fast" {
		t.Fatalf("rollback provider default = %q, %v", config.Model, err)
	}
	if _, err := s.models().ApplyModelProfile(ctx, "applicable", models.ProfileActor{Kind: "hub"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if config, err := s.models().ApiConfig(ctx, ModelBinding{Provider: "launcher.chat"}); err != nil || config.Model != "gw/sonnet" {
		t.Fatalf("applied provider default = %q, %v", config.Model, err)
	}
}

func TestChatSaveTierAliasProfileEventOutsideModelLock(t *testing.T) {
	s, f, st := chatAliasFixture(t)
	profiles := models.ModelProfiles{Profiles: []models.ModelProfile{{
		ID: "one", Launchers: map[string]models.LauncherModels{"chat": {Model: models.ProfileValue("sonnet")}},
	}}}
	if err := st.PutSetting(context.Background(), models.ModelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	f.onBroadcast = func() {
		if !s.models().ModelsConfigState().Mu.TryLock() {
			t.Error("model_profile broadcast holds models.mu")
			return
		}
		s.models().UnlockModels()
	}
	if code, body := clearChatAliasTiers(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if got := f.eventTypes(); got != "model_profile" {
		t.Fatalf("profile events = %q, want model_profile", got)
	}
}

func TestChatSaveTierAliasFailuresWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   string
		bind  ModelBinding
		setup func(*Service, *settingsFaultStore)
	}{
		{name: "prefix", key: models.ModelRecordKey("kb"), bind: ModelBinding{Provider: "launcher.chat", Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.setFailPrefix(errors.New("prefix unavailable"))
		}},
		{name: "hidden launchers", key: models.ModelRecordKey("kb"), bind: ModelBinding{Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.FailKey(models.LaunchersHiddenKey, errors.New("hidden unavailable"))
		}},
		{name: "assistant settings", key: models.ModelRecordKey("task.t1"), bind: ModelBinding{Model: "sonnet"}, setup: func(s *Service, st *settingsFaultStore) {
			st.FailKey(settingsKey, errors.New("settings unavailable"))
			s.prefs.profile.Replace(nil, time.Time{})
		}},
		{name: "profiles", key: models.ModelRecordKey("kb"), bind: ModelBinding{Provider: "launcher.chat", Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.FailKey(models.ModelProfilesKey, errors.New("profiles unavailable"))
		}},
		{name: "rollback", key: models.ModelRecordKey("kb"), bind: ModelBinding{Provider: "launcher.chat", Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.FailKey(models.ModelProfileStateKey, errors.New("state unavailable"))
		}},
		{name: "raw JSON", key: models.ModelRecordKey("kb"), bind: ModelBinding{Provider: "launcher.chat", Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.memStore.SetRaw(models.ModelKey("broken"), []byte("{"))
		}},
		{name: "unknown inherited purpose", key: models.ModelKey("unknown.inherited"), bind: ModelBinding{Model: "sonnet"}},
		{name: "batch", key: models.ModelRecordKey("kb"), bind: ModelBinding{Provider: "launcher.chat", Model: "sonnet"}, setup: func(_ *Service, st *settingsFaultStore) {
			st.setFailSecondPut(true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st := chatAliasFixture(t)
			putAliasRecord(t, st, tc.key, 3, tc.bind)
			if tc.setup != nil {
				tc.setup(s, st)
			}
			before, puts := profileStoreSnapshot(st.memStore)
			if code, body := clearChatAliasTiers(t, s); code == 200 {
				t.Fatalf("save succeeded: %s", body)
			}
			requireProfileStoreUnchanged(t, st.memStore, before, puts)
			if f.eventTypes() != "" {
				t.Fatalf("failed save emitted %q", f.eventTypes())
			}
		})
	}
}
