package models

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// A Claude Code tier alias stored as an API purpose's model is sent as the model its launcher's tier field names, and
// refused when the connection names none (#9165): a gateway has no model called "sonnet".
func TestAPIConfigResolvesTierAlias(t *testing.T) {
	s, _, _ := modelService(t)
	key, err := s.SealKey("synthetic-key")
	if err != nil {
		t.Fatal(err)
	}
	tiers := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "tiers", Kind: "launcher", API: "messages",
		BaseURL: "https://gateway.example.com", Model: "gw/claude-default",
		OpusModel: "gw/claude-opus-5-5", SonnetModel: "gw/claude-sonnet-5-5", HaikuModel: "gw/claude-haiku-5-5",
		FableModel: "gw/claude-fable-5"}, KeySealed: key}
	bare := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "bare", Kind: "api", API: "messages",
		BaseURL: "https://other.example.com", Model: "sonnet"}, KeySealed: key}
	loop := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "loop", Kind: "launcher", API: "messages",
		BaseURL: "https://loop.example.com", Model: "m", SonnetModel: "opus"}, KeySealed: key}
	small := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "small", Kind: "launcher", API: "messages",
		BaseURL: "https://small.example.com", Model: "m", SmallModel: "gw/fast"}, KeySealed: key}
	aliasDefault := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "aliasdefault", Kind: "launcher", API: "messages",
		BaseURL: "https://alias.example.com", Model: "sonnet", SonnetModel: "gw/claude-sonnet-5-5"}, KeySealed: key}
	putLaunchers(t, s, tiers, bare, loop, small, aliasDefault)

	for _, tc := range []struct {
		name    string
		b       assistantwire.ModelBinding
		want    string
		refused bool
	}{
		{name: "sonnet", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "sonnet"}, want: "gw/claude-sonnet-5-5"},
		{name: "case and 1m suffix", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "Opus[1m]"}, want: "gw/claude-opus-5-5"},
		{name: "haiku", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "haiku"}, want: "gw/claude-haiku-5-5"},
		{name: "fable", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "fable"}, want: "gw/claude-fable-5"},
		{name: "best runs opus", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "best"}, want: "gw/claude-opus-5-5"},
		{name: "opusplan runs opus", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "opusplan"}, want: "gw/claude-opus-5-5"},
		{name: "haiku falls back to the small model", b: assistantwire.ModelBinding{Provider: "launcher.small", Model: "haiku"}, want: "gw/fast"},
		{name: "launcher default is a resolvable alias", b: assistantwire.ModelBinding{Provider: "launcher.aliasdefault"}, want: "gw/claude-sonnet-5-5"},
		{name: "a real ID is left alone", b: assistantwire.ModelBinding{Provider: "launcher.tiers", Model: "claude-sonnet-5-5"}, want: "claude-sonnet-5-5"},
		{name: "the launcher's own model", b: assistantwire.ModelBinding{Provider: "launcher.tiers"}, want: "gw/claude-default"},
		{name: "launcher default is an alias with no tier field", b: assistantwire.ModelBinding{Provider: "launcher.bare"}, refused: true},
		{name: "no tier field", b: assistantwire.ModelBinding{Provider: "launcher.bare", Model: "haiku"}, refused: true},
		{name: "tier field is itself an alias", b: assistantwire.ModelBinding{Provider: "launcher.loop", Model: "sonnet"}, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := s.ApiConfig(context.Background(), tc.b)
			if tc.refused {
				var m *i18n.Message
				if !errors.As(err, &m) || m.Key != "assistant-models.err_tier_alias_unresolved" {
					t.Fatalf("model %q: err = %v, want the tier alias refusal", c.Model, err)
				}
				if s.ModelUsable(context.Background(), tc.b) {
					t.Fatal("an unresolvable tier alias counts as usable")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Model != tc.want {
				t.Fatalf("model = %q, want %q", c.Model, tc.want)
			}
			if !s.ModelUsable(context.Background(), tc.b) {
				t.Fatal("a resolved binding is not usable")
			}
		})
	}
}

func TestChatSaveMigratesTierAliasesWithProvider(t *testing.T) {
	s, mux := launcherTestService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "chat", Kind: "api", API: "chat", BaseURL: "https://chat.example.com",
		Model: "Sonnet[1m]", SonnetModel: "gw/sonnet", SmallModel: "gw/fast",
	}})
	for id, model := range map[string]string{
		"kb": "Sonnet[1m]", kb.PurposeMeetingMinutes: "sonnet", "inbox.triage": "haiku", "agent.delegate": "custom-model",
	} {
		setModel(t, s, id, assistantwire.ModelBinding{Provider: "launcher.chat", Model: model})
	}

	clear := `{"kind":"api","api":"chat","base_url":"https://chat.example.com","model":"Sonnet[1m]","small_model":"","sonnet_model":""}`
	if code, body := launcherCall(t, mux, "PUT", "/api/v1/launchers/chat", clear); code != 200 {
		t.Fatalf("clear legacy tier fields: %d %s", code, body)
	}
	stored := s.StoredLaunchers(context.Background())
	if len(stored) != 1 || stored[0].Model != "gw/sonnet" || stored[0].SonnetModel != "" || stored[0].SmallModel != "" {
		t.Fatalf("stored provider = %+v", stored)
	}
	for id, want := range map[string]string{"kb": "gw/sonnet", kb.PurposeMeetingMinutes: "gw/sonnet", "inbox.triage": "gw/fast"} {
		p := purposeOf(t, s, id)
		if p.Override.Model != want || p.Revision != 2 {
			t.Fatalf("%s override = %+v, revision %d", id, p.Override, p.Revision)
		}
		config, err := s.ApiConfig(context.Background(), p.Effective)
		if err != nil || config.Model != want {
			t.Fatalf("%s resolved model = %q, err = %v", id, config.Model, err)
		}
	}
	if p := purposeOf(t, s, "agent.delegate"); p.Override.Model != "custom-model" || p.Revision != 1 {
		t.Fatalf("non-alias purpose changed: %+v, revision %d", p.Override, p.Revision)
	}
}

func aliasRecord(t *testing.T, st *settingsFaultStoreM8, key string) ModelRecord {
	t.Helper()
	var record ModelRecord
	if _, err := st.Setting(context.Background(), key, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestChatSaveMigratesEveryPersistedRecordWithoutExtensionCatalog(t *testing.T) {
	s, f, st := chatAliasAppCallsFixtureM8(t)
	putAliasRecordM8(t, st, ModelRecordKey("kb"), 1, assistantwire.ModelBinding{Provider: "launcher.chat", Model: "gw/default"})
	putAliasRecordM8(t, st, ModelRecordKey("agent.new"), 1, assistantwire.ModelBinding{Provider: "launcher.chat", Model: "gw/default"})
	for key, binding := range map[string]assistantwire.ModelBinding{
		ModelKey("extension.disabled"):         {Provider: "launcher.chat", Model: "sonnet"},
		ModelKey("extension.ungranted"):        {Model: "haiku"},
		ModelKey("unknown.retained"):           {Provider: "launcher.chat", Model: "Sonnet[1m]"},
		ModelKey("inbox.agent"):                {Model: "sonnet"},
		ModelOverrideKeyPrefix + "inbox.agent": {Model: "haiku"},
		ModelKey("extension.unrelated"):        {Provider: "launcher.other", Model: "sonnet"},
	} {
		putAliasRecordM8(t, st, key, 4, binding)
	}
	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	for key, want := range map[string]string{
		ModelKey("extension.disabled"):         "gw/sonnet",
		ModelKey("extension.ungranted"):        "gw/fast",
		ModelKey("unknown.retained"):           "gw/sonnet",
		ModelKey("inbox.agent"):                "gw/sonnet",
		ModelOverrideKeyPrefix + "inbox.agent": "gw/fast",
	} {
		if got := aliasRecord(t, st, key); got.Binding.Model != want || got.Revision != 5 {
			t.Fatalf("%s = %+v, want model %s at revision 5", key, got, want)
		}
	}
	if got := aliasRecord(t, st, ModelKey("extension.unrelated")); got.Binding.Model != "sonnet" || got.Revision != 4 {
		t.Fatalf("another provider's record changed: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.appCalls {
		if call.Method == assistantwire.PluginsModels {
			t.Fatal("migration consulted the enabled extension catalog")
		}
	}
}

func TestChatSaveTierAliasUsesProfileLauncherOverlay(t *testing.T) {
	for _, tc := range []struct{ name, sonnet, haiku string }{
		{name: "provider and overlay mappings", sonnet: "gw/sonnet", haiku: "gw/haiku"},
		{name: "only overlay mapping", haiku: "haiku"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, st := chatAliasFixtureM8(t)
			ctx := context.Background()
			launchers := s.StoredLaunchers(ctx)
			launchers[0].SonnetModel = tc.sonnet
			launchers[0].HaikuModel = tc.haiku
			putLaunchers(t, s, launchers...)
			overlay := LauncherModels{Model: ProfileValue("haiku"), HaikuModel: ProfileValue("")}
			profiles := ModelProfiles{Revision: 3, Profiles: []ModelProfile{{
				ID: "overlay", Name: "Overlay",
				Purposes:  map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.chat", Model: "haiku"}},
				Launchers: map[string]LauncherModels{"chat": overlay},
			}}}
			state := ModelProfileState{Previous: &ModelProfileImage{
				Profile:   "before",
				Purposes:  map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.chat", Model: "haiku"}},
				Launchers: map[string]LauncherModels{"chat": overlay},
			}}
			if err := st.PutSettings(ctx, map[string]any{ModelProfilesKey: profiles, ModelProfileStateKey: state}); err != nil {
				t.Fatal(err)
			}
			if code, body := clearChatAliasTiersM8(t, s); code != 200 {
				t.Fatalf("save: %d %s", code, body)
			}
			var gotProfiles ModelProfiles
			if _, err := st.Setting(ctx, ModelProfilesKey, &gotProfiles); err != nil {
				t.Fatal(err)
			}
			profile := gotProfiles.Profiles[0]
			if got := *profile.Launchers["chat"].Model; got != "gw/fast" {
				t.Fatalf("profile provider default = %q, want the overlaid small model", got)
			}
			if got := profile.Purposes["kb"].Model; got != "gw/fast" {
				t.Fatalf("profile purpose = %q, want the overlaid small model", got)
			}
			gotState, err := s.ReadModelProfileState(ctx)
			if err != nil {
				t.Fatal(err)
			}
			previous := gotState.Previous
			if got := *previous.Launchers["chat"].Model; got != "gw/fast" {
				t.Fatalf("rollback provider default = %q, want the overlaid small model", got)
			}
			if got := previous.Purposes["kb"].Model; got != "gw/fast" {
				t.Fatalf("rollback purpose = %q, want the overlaid small model", got)
			}
			if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
				t.Fatalf("rollback: %v", err)
			}
			if got := modelRecordOf(t, s, "kb").Binding.Model; got != "gw/fast" {
				t.Fatalf("rolled back purpose = %q", got)
			}
			if config, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.chat"}); err != nil || config.Model != "gw/fast" {
				t.Fatalf("rolled back provider default = %q, %v", config.Model, err)
			}
			if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
				t.Fatalf("redo: %v", err)
			}
			if config, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.chat"}); err != nil || config.Model != "gw/default" {
				t.Fatalf("redone provider default = %q, %v", config.Model, err)
			}
			if _, err := s.ApplyModelProfile(ctx, "overlay", ProfileActor{Kind: "hub"}); err != nil {
				t.Fatalf("apply: %v", err)
			}
			if config, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.chat"}); err != nil || config.Model != "gw/fast" {
				t.Fatalf("applied provider default = %q, %v", config.Model, err)
			}
		})
	}
}

func TestChatSaveMigratesTranslationAliasOnScreeningProvider(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	ctx := context.Background()
	chat := s.StoredLaunchers(ctx)[0]
	other := chat
	other.Name, other.SonnetModel = "default-api", "other/sonnet"
	putLaunchers(t, s, other, chat)

	alias := assistantwire.ModelBinding{Model: "sonnet"}
	putAliasRecordM8(t, st, ModelRecordKey("kb"), 2, alias)
	putAliasRecordM8(t, st, ModelRecordKey("inbox.triage"), 3, assistantwire.ModelBinding{Provider: "launcher.chat"})
	putAliasRecordM8(t, st, ModelRecordKey("translate"), 4, alias)
	storeProfiles(t, st.MemStore, ModelProfile{ID: "one", Name: "One", Purposes: map[string]assistantwire.ModelBinding{"translate": alias}})
	state := ModelProfileState{Active: "one"}
	state.SetRollbacks([]ModelProfileImage{{Purposes: map[string]assistantwire.ModelBinding{"translate": alias}}})
	if err := st.PutSetting(ctx, ModelProfileStateKey, state); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"translate": "gw/sonnet", "kb": "other/sonnet"} {
		b, err := s.ResolveModel(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		config, err := s.ApiConfig(ctx, b)
		if err != nil || config.Model != want {
			t.Fatalf("live %s calls %q, %v; want %s", id, config.Model, err, want)
		}
	}

	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	want := assistantwire.ModelBinding{Model: "gw/sonnet"}
	if got := aliasRecord(t, st, ModelRecordKey("translate")); got.Binding != want || got.Revision != 5 {
		t.Errorf("live translation = %+v, want %+v at revision 5", got, want)
	}
	ps, _, err := s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := ps.Profiles[0].Purposes["translate"]; got != want {
		t.Errorf("saved translation = %+v, want %+v", got, want)
	}
	state, err = s.ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := state.RollbackStack()[0].Purposes["translate"]; got != want {
		t.Errorf("rollback translation = %+v, want %+v", got, want)
	}
	if got := aliasRecord(t, st, ModelRecordKey("kb")); got.Binding != alias || got.Revision != 2 {
		t.Errorf("record on the default API changed: %+v", got)
	}
}

func TestChatSaveMigratesBlankProviderRootsWithoutFixingTheirProvider(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	setSettings(t, s, func(settings *rootSettings) { settings.Launcher = "chat" })
	putAliasRecordM8(t, st, ModelRecordKey("kb"), 1, assistantwire.ModelBinding{Model: "sonnet"})
	putAliasRecordM8(t, st, ModelRecordKey("task.t1"), 1, assistantwire.ModelBinding{Model: "haiku"})
	putAliasRecordM8(t, st, ModelRecordKey("extension.disabled"), 1, assistantwire.ModelBinding{Model: "sonnet"})
	putAliasRecordM8(t, st, ModelRecordKey("plugin.voice"), 1, assistantwire.ModelBinding{Model: "sonnet"})
	putAliasRecordM8(t, st, ModelRecordKey("agent.new"), 1, assistantwire.ModelBinding{Model: "sonnet"})
	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	for key, want := range map[string]string{
		ModelRecordKey("kb"): "gw/sonnet", ModelRecordKey("task.t1"): "gw/fast", ModelRecordKey("extension.disabled"): "gw/sonnet",
	} {
		if got := aliasRecord(t, st, key); got.Binding.Provider != "" || got.Binding.Model != want || got.Revision != 2 {
			t.Fatalf("%s = %+v, want inherited model %s at revision 2", key, got, want)
		}
	}
	if got := aliasRecord(t, st, ModelRecordKey("agent.new")); got.Binding.Model != "sonnet" || got.Revision != 1 {
		t.Fatalf("Claude's independent default migrated to Chat: %+v", got)
	}
	if got := aliasRecord(t, st, ModelRecordKey("plugin.voice")); got.Binding != (assistantwire.ModelBinding{Model: "sonnet"}) || got.Revision != 1 {
		t.Fatalf("plugin binding changed: %+v", got)
	}
}

func TestChatSaveMigratesAliasesInheritedFromCandidateFallback(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	ctx := context.Background()
	launchers := s.StoredLaunchers(ctx)
	launchers[0].KeySealed = ""
	putLaunchers(t, s, launchers...)
	if got := FallbackAPIProviderFrom(launchers, nil); got != "" {
		t.Fatalf("pre-save fallback = %q, want none", got)
	}
	putAliasRecordM8(t, st, ModelRecordKey("kb"), 4, assistantwire.ModelBinding{Model: "sonnet"})
	profiles := ModelProfiles{Revision: 7, Profiles: []ModelProfile{{ID: "one", Name: "One", Purposes: map[string]assistantwire.ModelBinding{
		"kb": {Model: "sonnet"}, kb.PurposeMeetingMinutes: {Model: "haiku"},
	}}}}
	state := ModelProfileState{Active: "one", Previous: &ModelProfileImage{Profile: "before", Purposes: map[string]assistantwire.ModelBinding{
		"kb": {Model: "haiku"},
	}}}
	if err := st.PutSettings(ctx, map[string]any{ModelProfilesKey: profiles, ModelProfileStateKey: state}); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.reads[LaunchersManagedKey] = 0
	st.onRead = func(st *settingsFaultStore, key string, n int) {
		if key == LaunchersManagedKey && n > 2 {
			st.setFailRead(key)
		}
	}
	st.mu.Unlock()
	body := `{"kind":"api","api":"chat","base_url":"https://chat.example.com","model":"gw/default","small_model":"","sonnet_model":"","api_key":"new-chat-key"}`
	if code, response := launcherCall(t, s.host.(*serviceHost), "PUT", "/api/v1/launchers/chat", body); code != 200 {
		t.Fatalf("save: %d %s", code, response)
	}
	if got := st.readCount(LaunchersManagedKey); got != 2 {
		t.Fatalf("managed provider reads = %d, want the route and save reads only", got)
	}
	st.mu.Lock()
	prefixReads := st.prefixReads
	st.onRead = nil
	st.failRead = ""
	st.mu.Unlock()
	if prefixReads != 1 {
		t.Fatalf("prefix reads = %d, want 1", prefixReads)
	}
	if got := s.FallbackAPIProvider(ctx); got != "chat" {
		t.Fatalf("post-save fallback = %q, want chat", got)
	}
	if got := aliasRecord(t, st, ModelRecordKey("kb")); got.Binding != (assistantwire.ModelBinding{Model: "gw/sonnet"}) || got.Revision != 5 {
		t.Fatalf("current inherited binding = %+v", got)
	}
	var gotProfiles ModelProfiles
	if _, err := st.Setting(ctx, ModelProfilesKey, &gotProfiles); err != nil {
		t.Fatal(err)
	}
	if gotProfiles.Revision != 8 {
		t.Fatalf("profile revision = %d, want one increment", gotProfiles.Revision)
	}
	profile := gotProfiles.Profiles[0]
	if profile.Purposes["kb"] != (assistantwire.ModelBinding{Model: "gw/sonnet"}) ||
		profile.Purposes[kb.PurposeMeetingMinutes] != (assistantwire.ModelBinding{Model: "gw/fast"}) {
		t.Fatalf("saved profile = %+v", profile.Purposes)
	}
	gotState, err := s.ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gotState.Previous.Purposes["kb"] != (assistantwire.ModelBinding{Model: "gw/fast"}) {
		t.Fatalf("rollback binding = %+v", gotState.Previous.Purposes["kb"])
	}
}

func TestChatSaveTierAliasUsesOneManagedSnapshot(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	putAliasRecordM8(t, st, ModelRecordKey("kb"), 1, assistantwire.ModelBinding{Model: "sonnet"})
	st.setOnRead(func(st *settingsFaultStore, key string, n int) {
		if key == LaunchersManagedKey && n > 2 {
			st.setFailRead(key)
		}
	})
	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if got := st.readCount(LaunchersManagedKey); got != 2 {
		t.Fatalf("managed provider reads = %d, want the route and save reads only", got)
	}
	if got := aliasRecord(t, st, ModelRecordKey("kb")); got.Binding != (assistantwire.ModelBinding{Model: "gw/sonnet"}) || got.Revision != 2 {
		t.Fatalf("inherited binding = %+v", got)
	}
	st.mu.Lock()
	prefixReads := st.prefixReads
	st.mu.Unlock()
	if prefixReads != 1 {
		t.Fatalf("prefix reads = %d, want 1", prefixReads)
	}
}

type batchWithoutPrefix struct{ platform.Store }

func (st batchWithoutPrefix) PutSettings(ctx context.Context, values map[string]any) error {
	return st.Store.(interface {
		PutSettings(context.Context, map[string]any) error
	}).PutSettings(ctx, values)
}

func TestChatSaveTierAliasRequiresCompleteRecordEnumeration(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	mem := newSettingsFaultStoreM8()
	s := newServiceOn(t, f, batchWithoutPrefix{Store: mem})
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "chat", Kind: "api", API: "chat",
		BaseURL: "https://chat.example.com", Model: "gw/default", SonnetModel: "gw/sonnet"}})
	putAliasRecordM8(t, mem, ModelRecordKey("kb"), 1, assistantwire.ModelBinding{Provider: "launcher.chat", Model: "sonnet"})
	before, puts := profileStoreSnapshot(mem.MemStore)
	if code, body := clearChatAliasTiersM8(t, s); code == 200 {
		t.Fatalf("save succeeded: %s", body)
	}
	requireProfileStoreUnchanged(t, mem.MemStore, before, puts)
}

func TestAPIConfigLeavesTierAliasForCLIRun(t *testing.T) {
	s, _, _ := modelService(t)
	c, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.claude", Model: "sonnet"})
	if err != nil {
		t.Fatal(err)
	}
	if c.RunLauncher != "claude" || c.Model != "sonnet" {
		t.Fatalf("run=%q model=%q, want the alias passed to the CLI as is", c.RunLauncher, c.Model)
	}
}

func TestChatSaveMigratesTierAliasesAcrossMultiPointRollbacks(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	ctx := context.Background()
	profiles := ModelProfiles{Revision: 4, Profiles: []ModelProfile{{ID: "one", Name: "One"}}}
	older := ModelProfileImage{
		ID:        "1",
		Profile:   "perf",
		Purposes:  map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.chat", Model: "sonnet"}},
		Launchers: map[string]LauncherModels{"chat": {Model: ProfileValue("haiku")}},
	}
	newer := ModelProfileImage{
		ID:        "2",
		Profile:   "econ",
		Purposes:  map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.chat", Model: "haiku"}},
		Launchers: map[string]LauncherModels{"chat": {Model: ProfileValue("sonnet")}},
	}
	state := ModelProfileState{Active: "one", NextRollbackID: 2}
	state.SetRollbacks([]ModelProfileImage{older, newer})
	if err := st.PutSettings(ctx, map[string]any{ModelProfilesKey: profiles, ModelProfileStateKey: state}); err != nil {
		t.Fatal(err)
	}
	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	gotState, err := s.ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotState.Rollbacks) != 2 {
		t.Fatalf("rollbacks = %d, want 2", len(gotState.Rollbacks))
	}
	if gotState.Rollbacks[0].Purposes["kb"].Model != "gw/sonnet" || *gotState.Rollbacks[0].Launchers["chat"].Model != "gw/fast" {
		t.Fatalf("older rollback not migrated: %+v", gotState.Rollbacks[0])
	}
	if gotState.Rollbacks[1].Purposes["kb"].Model != "gw/fast" || *gotState.Rollbacks[1].Launchers["chat"].Model != "gw/sonnet" {
		t.Fatalf("newer rollback not migrated: %+v", gotState.Rollbacks[1])
	}
	if gotState.Previous == nil || gotState.Previous.Purposes["kb"].Model != "gw/fast" || *gotState.Previous.Launchers["chat"].Model != "gw/sonnet" {
		t.Fatalf("Previous not synced with migrated top rollback: %+v", gotState.Previous)
	}
}

func TestChatSaveMigratesTranslationAliasWithComposedRollbackParent(t *testing.T) {
	s, _, st := chatAliasFixtureM8(t)
	ctx := context.Background()
	state := ModelProfileState{Active: "live"}
	state.SetRollbacks([]ModelProfileImage{
		{ID: "1", Purposes: map[string]assistantwire.ModelBinding{PurposeTranslate: {Model: "sonnet"}}},
		{ID: "2", Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": {Provider: "launcher.chat"}}},
	})
	putAliasRecordM8(t, st, ModelRecordKey("inbox.triage"), 1, assistantwire.ModelBinding{Provider: "legacy.triage"})
	if err := st.PutSetting(ctx, ModelProfileStateKey, state); err != nil {
		t.Fatal(err)
	}
	if code, body := clearChatAliasTiersM8(t, s); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if _, err := s.rollbackModelProfileTo(ctx, "1", ProfileActor{}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ResolveModel(ctx, PurposeTranslate); err != nil || got.Provider != "launcher.chat" || got.Model != "gw/sonnet" {
		t.Fatalf("restored translation = %+v, %v, want Chat's concrete Sonnet model", got, err)
	}
}
