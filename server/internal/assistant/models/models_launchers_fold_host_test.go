package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// gatewayCatalog is Claude Code's /model list on a Persona-managed gateway provider whose tiers all name one model, as
// captured live (2026-11-18, Claude Code 2.1.291; IDs, names and resolutions only): every tier alias reads "Opus 5.5",
// and the gateway's own entry for another route of it reads the same.
func gatewayCatalog() []proto.AgentModel {
	return []proto.AgentModel{
		{ID: "default", Name: "Default (recommended)", Resolved: "claude-opus-5-5", Default: true},
		{ID: "opus", Name: "Opus 5.5", Description: "Custom Opus model (claude-opus-5-5)", Resolved: "claude-opus-5-5", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "high"},
		{ID: "fable", Name: "Opus 5.5", Description: "Custom Fable model (claude-opus-5-5)", Resolved: "claude-opus-5-5"},
		{ID: "sonnet", Name: "Opus 5.5", Description: "Custom Sonnet model (claude-opus-5-5)", Resolved: "claude-opus-5-5"},
		{ID: "haiku", Name: "Opus 5.5", Description: "Custom Haiku model (claude-opus-5-5)", Resolved: "claude-opus-5-5"},
		{ID: "kiro/claude-opus-5-5", Name: "Opus 5.5", Description: "From gateway"},
	}
}

// rowsText is a list as one line a row: id, name, what it resolves to and its aliases.
func rowsText(models []proto.AgentModel) []string {
	var out []string
	for _, m := range models {
		s := m.ID + " " + m.Name
		if m.Resolved != "" {
			s += " → " + m.Resolved
		}
		if len(m.Aliases) > 0 {
			s += fmt.Sprintf(" %v", m.Aliases)
		}
		out = append(out, s)
	}
	return out
}

// The models route a picker reads (purpose assistant and New Agent alike) folds a gateway provider's list, and every
// spelling folded away still counts as the launcher's: a pick saved as "opus" keeps working (#10365).
func TestGatewayProviderListOneRowPerModel(t *testing.T) {
	ctx := context.Background()
	s, f, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gateway-api", BaseURL: "https://gateway.example.com/v1",
		Model: "claude-opus-5-5", Models: []proto.ProviderModel{{ID: "claude-opus-5-5"}}}, DisplayName: "Gateway API"})
	f.agentModels = map[string][]proto.AgentModel{"gateway-api": gatewayCatalog()}
	for i, m := range f.agentModels["gateway-api"] {
		if m.Resolved == "claude-opus-5-5" {
			f.agentModels["gateway-api"][i].ResolvedOffered = true
		}
	}
	want := []string{
		"default Default (recommended) → claude-opus-5-5",
		"claude-opus-5-5 Opus 5.5 [opus fable sonnet haiku]",
		"kiro/claude-opus-5-5 Opus 5.5 (kiro)",
	}
	for _, path := range []string{"/api/v1/machines/server/launchers/gateway-api/models?purpose=assistant", "/api/v1/machines/server/launchers/gateway-api/models",
		"/api/v1/machines/server/launchers/gateway-api/models?purpose=agent.new"} {
		r := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.host.(*serviceHost).ServeHTTP(r, req.WithContext(i18n.With(req.Context(), i18n.En))) // the hub's middleware sets the request's language
		var res proto.LauncherModels
		if err := json.Unmarshal(r.Body.Bytes(), &res); err != nil || r.Code != 200 {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body.String())
		}
		if got := rowsText(res.Models); !slices.Equal(got, want) {
			t.Fatalf("%s:\n%s", path, strings.Join(got, "\n"))
		}
		if strings.Contains(r.Body.String(), "resolved_offered") {
			t.Fatalf("%s returned internal node catalog metadata", path)
		}
	}
	res, err := s.AskLauncherModels(ctx, "server", "gateway-api", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"opus", "fable", "sonnet", "haiku", "claude-opus-5-5", "kiro/claude-opus-5-5"} {
		if !ListsModel(res, model) { // Lark's /modelchange, an agent that takes no typed model
			t.Errorf("%s is not listed", model)
		}
		if !s.LauncherHasModel(ctx, "server", "gateway-api", model) {
			t.Errorf("%s is not the launcher's", model)
		}
		if err := s.PickedModelRefusal(ctx, "server", "gateway-api", model); err != nil {
			t.Errorf("%s refused: %v", model, err)
		}
	}
	if aliases, def := s.LauncherModelResolution(ctx, "server", "gateway-api"); aliases["opus"] != "claude-opus-5-5" || aliases["haiku"] != "claude-opus-5-5" || def != "claude-opus-5-5" {
		t.Fatalf("resolution: %v %q", aliases, def)
	}
	// A saved alias is the launcher's own, not a typed ID to offer again.
	s.RememberCustomModel(ctx, "server", "gateway-api", "sonnet")
	if got := s.CustomModels(ctx, "server", "gateway-api"); len(got) != 0 {
		t.Fatalf("remembered a folded alias: %v", got)
	}
	// An ID remembered as typed before that is one of the folded spellings now is not listed twice.
	if err := s.PutSetting(ctx, LaunchersCustomModelsKey, []CustomModel{{Machine: "server", Launcher: "gateway-api", Model: "fable"},
		{Machine: "server", Launcher: "gateway-api", Model: "gw/typed"}}); err != nil {
		t.Fatal(err)
	}
	if got := customIDs(machineModels(t, s, "server", "gateway-api")); fmt.Sprint(got) != "[gw/typed]" {
		t.Fatalf("custom: %v", got)
	}
}

// Which row stands for the folded ones follows the provider's effective gateway: its env's ANTHROPIC_BASE_URL over its
// Base URL. Anthropic's own API keeps the alias as the row (the CLI resolves it there); a shell launcher too.
func TestFoldRepresentativeFollowsTheEffectiveGateway(t *testing.T) {
	ctx := context.Background()
	s, f, _ := modelService(t)
	env, err := s.SealKey("# the provider's own endpoint\nexport ANTHROPIC_BASE_URL=\"https://api.anthropic.com\" \n")
	if err != nil {
		t.Fatal(err)
	}
	toGateway, err := s.SealKey("ANTHROPIC_BASE_URL=https://gateway.example.com # its relay")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "official", BaseURL: "https://gateway.example.com", Model: "claude-opus-5-5"}, EnvSealed: env},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "account", Model: "claude-opus-5-5"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "relayed", Model: "claude-opus-5-5"}, EnvSealed: toGateway},
		// A Messages API provider is started as Claude Code too, with the same tier alias rows.
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "messages-gw", Kind: "api", API: "messages", BaseURL: "https://gateway.example.com", Model: "claude-opus-5-5"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "messages-official", Kind: "api", Model: "claude-opus-5-5"}},
	)
	f.agentModels = map[string][]proto.AgentModel{"official": gatewayCatalog(), "account": gatewayCatalog(), "relayed": gatewayCatalog(), "zsh-gw": gatewayCatalog(),
		"messages-gw": gatewayCatalog(), "messages-official": gatewayCatalog()}
	for name, want := range map[string]string{"official": "opus", "account": "opus", "relayed": "claude-opus-5-5", "zsh-gw": "opus",
		"messages-gw": "claude-opus-5-5", "messages-official": "opus"} {
		res, err := s.AskLauncherModels(ctx, "server", name, false)
		if err != nil || len(res.Models) != 3 || res.Models[1].ID != want {
			t.Errorf("%s: %v %v", name, rowsText(res.Models), err)
		}
	}
	for _, c := range []struct{ env, want string }{
		{"ANTHROPIC_BASE_URL=https://a.example.com", "https://a.example.com"},
		{"export ANTHROPIC_BASE_URL='https://b.example.com' # note", "https://b.example.com"},
		{"ANTHROPIC_BASE_URL= # none", ""},
		{"ANTHROPIC_BASE_URL=https://c.example.com\nANTHROPIC_BASE_URL=https://d.example.com", "https://d.example.com"},
	} {
		if got, ok := EnvValue(c.env, "ANTHROPIC_BASE_URL"); !ok || got != c.want {
			t.Errorf("%q: %q %v", c.env, got, ok)
		}
	}
	if _, ok := EnvValue("OTHER=1", "ANTHROPIC_BASE_URL"); ok {
		t.Error("found a variable the env does not set")
	}
}

// A pick saved under the dated snapshot (or the undated ID) of a folded pair is still the launcher's: listed, accepted
// and not remembered as a typed ID.
func TestDatedSnapshotPickStillSelected(t *testing.T) {
	ctx := context.Background()
	s, f, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gateway-api", BaseURL: "https://gateway.example.com/v1",
		Model: "claude-opus-5-5", Models: []proto.ProviderModel{{ID: "claude-opus-5-5"}}}, DisplayName: "Gateway API"})
	f.agentModels = map[string][]proto.AgentModel{"gateway-api": {
		{ID: "default", Name: "Default (recommended)", Resolved: "claude-opus-5-5", Default: true},
		{ID: "claude-haiku-4-5", Name: "Haiku 4.5"},
		{ID: "claude-haiku-4-5-20251001", Name: "Haiku 4.5"},
	}}
	res, err := s.AskLauncherModels(ctx, "server", "gateway-api", false)
	if err != nil {
		t.Fatal(err)
	}
	var haiku []string
	for _, m := range res.Models {
		if strings.HasPrefix(m.ID, "claude-haiku") || slices.Contains(m.Aliases, "claude-haiku-4-5-20251001") {
			haiku = append(haiku, rowsText([]proto.AgentModel{m})...)
		}
	}
	if !slices.Equal(haiku, []string{"claude-haiku-4-5 Haiku 4.5 [claude-haiku-4-5-20251001]"}) {
		t.Fatalf("haiku rows:\n%s", strings.Join(haiku, "\n"))
	}
	for _, model := range []string{"claude-haiku-4-5", "claude-haiku-4-5-20251001"} {
		if !ListsModel(res, model) {
			t.Errorf("%s is not listed", model)
		}
		if !s.LauncherHasModel(ctx, "server", "gateway-api", model) {
			t.Errorf("%s is not the launcher's", model)
		}
		if err := s.PickedModelRefusal(ctx, "server", "gateway-api", model); err != nil {
			t.Errorf("%s refused: %v", model, err)
		}
	}
	s.RememberCustomModel(ctx, "server", "gateway-api", "claude-haiku-4-5-20251001")
	if got := s.CustomModels(ctx, "server", "gateway-api"); len(got) != 0 {
		t.Fatalf("remembered a folded snapshot as typed: %v", got)
	}
}

// Claude Code names its tier aliases by tier only ("Opus", "Opus (1M context)"), so the newest model of a tier did not
// say which it was beside its older versions. The list says which model each runs: the row is named by it. An alias
// pointed at another kind of model, the Default row, opusplan and a row that already names a version keep their names;
// another agent's list is left as it is.
func TestTierAliasRowsNameTheirModel(t *testing.T) {
	ctx := context.Background()
	s, f, _ := modelService(t)
	f.agentModels = map[string][]proto.AgentModel{
		"work": {
			{ID: "default", Name: "Default (recommended)", Resolved: "claude-opus-5-5", Default: true},
			{ID: "opus", Name: "Opus", Resolved: "claude-opus-5-5"},
			{ID: "opus[1m]", Name: "Opus (1M context)", Resolved: "claude-opus-5-5[1m]"},
			{ID: "sonnet", Name: "Sonnet", Resolved: "gemini-3.5-pro"},
			{ID: "haiku", Name: "Haiku", Resolved: "claude-haiku-4-5-20251001"},
			{ID: "claude-fable-5-2[1m]", Name: "Fable"},
			{ID: "opusplan", Name: "Opus Plan Mode", Resolved: "claude-opus-5-5"},
			{ID: "claude-opus-4-1", Name: "Opus 4.1"},
		},
		"codex-work": {{ID: "opus", Name: "Opus", Resolved: "claude-opus-5-5"}, {ID: "gpt-5.5", Name: "GPT-5.5"}},
	}
	for _, c := range []struct {
		lang i18n.Lang
		want []string
	}{
		{i18n.En, []string{
			"default Default (recommended) → claude-opus-5-5",
			"opus Opus 5.5 → claude-opus-5-5",
			"opus[1m] Opus 5.5 (1M context) → claude-opus-5-5[1m]",
			"sonnet Sonnet → gemini-3.5-pro",
			"haiku Haiku 4.5 → claude-haiku-4-5-20251001",
			"claude-fable-5-2[1m] Fable 5.2 (1M context)",
			"opusplan Opus Plan Mode → claude-opus-5-5",
			"claude-opus-4-1 Opus 4.1",
		}},
		{i18n.ZhHans, []string{
			"default Default (recommended) → claude-opus-5-5",
			"opus Opus 5.5 → claude-opus-5-5",
			"opus[1m] Opus 5.5（1M 上下文） → claude-opus-5-5[1m]", // i18n-ignore: the zh-Hans catalog's text
			"sonnet Sonnet → gemini-3.5-pro",
			"haiku Haiku 4.5 → claude-haiku-4-5-20251001",
			"claude-fable-5-2[1m] Fable 5.2（1M 上下文）", // i18n-ignore: the zh-Hans catalog's text
			"opusplan Opus Plan Mode → claude-opus-5-5",
			"claude-opus-4-1 Opus 4.1",
		}},
	} {
		res, err := s.AskLauncherModels(i18n.With(ctx, c.lang), "server", "work", false)
		if err != nil {
			t.Fatal(err)
		}
		if got := rowsText(res.Models); !slices.Equal(got, c.want) {
			t.Fatalf("%s: got\n%s\nwant\n%s", c.lang, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
	res, err := s.AskLauncherModels(i18n.With(ctx, i18n.En), "server", "codex-work", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsText(res.Models); !slices.Equal(got, []string{"opus Opus → claude-opus-5-5", "gpt-5.5 GPT-5.5"}) {
		t.Fatalf("codex: %v", got)
	}
}
