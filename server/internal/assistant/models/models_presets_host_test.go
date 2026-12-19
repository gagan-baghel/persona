package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

// The built-in providers (presets_builtin.json, docs/assistant/onboarding.md 4.3 / 5.4): what each declares, how they merge with
// the plugins', the names a provider added from one gets, and assign.

func presetsIn(t *testing.T, s *Component, lang string) []LauncherPreset {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/v1/launchers/presets", nil)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, withRequestLang(r)) // as the bus hands it over
	if w.Code != 200 {
		t.Fatalf("presets: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Presets []LauncherPreset `json:"presets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Presets
}

func presetIDs(list []LauncherPreset) []string {
	ids := make([]string, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	return ids
}

// postLauncher is POST /api/v1/launchers in lang, decoded.
func postLauncher(t *testing.T, s *Component, lang, body string) (int, map[string]json.RawMessage) {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/v1/launchers", strings.NewReader(body))
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, withRequestLang(r)) // as the bus hands it over
	out := map[string]json.RawMessage{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestOpenAIPresetSavesAndProbesResponses(t *testing.T) {
	s, _, _ := modelService(t)
	code, out := postLauncher(t, s, "en", `{"preset":"builtin/openai","api_key":"sk-test"}`)
	if code != http.StatusOK {
		t.Fatalf("save: %d %s", code, out)
	}
	var saved LauncherView
	if err := json.Unmarshal(out["launcher"], &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Name != "openai" || saved.DisplayName != "OpenAI (official)" || saved.Kind != "api" || saved.API != "responses" ||
		saved.BaseURL != "https://api.openai.com/v1" || saved.Model != "gpt-5.4" || !saved.HasKey || saved.SmallModel != "" {
		t.Fatalf("official direct API preset: %+v", saved)
	}
	var path, auth string
	var payload map[string]any
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
	}))
	defer gw.Close()
	// Override only the endpoint to keep this test local; protocol, key and model still come from the preset.
	result := s.ProviderTest(context.Background(), ProbeInput{Preset: "builtin/openai", APIKey: fakeKey, BaseURL: gw.URL + "/v1"})
	if result["ok"] != true || path != "/v1/responses" || auth != "Bearer "+fakeKey || payload["model"] != "gpt-5.4" || payload["stream"] != true || payload["store"] != false {
		t.Fatalf("Responses probe: result=%v path=%s body=%v", result, path, payload)
	}
}

func TestOpenAIFixedEffortsArePublishedWithModelProviders(t *testing.T) {
	s, _, _ := modelService(t)
	if status, out := postLauncher(t, s, "en", `{"preset":"builtin/openai","api_key":"sk-test"}`); status != http.StatusOK {
		t.Fatalf("save: %d %s", status, out)
	}
	ctx := t.Context()
	providers := s.ModelProviders(ctx)
	index := slices.IndexFunc(providers, func(p ModelProvider) bool { return p.ID == "launcher.openai" })
	if index < 0 || !slices.Equal(providers[index].ModelEfforts["chat-latest"], []string{"medium"}) {
		t.Fatalf("official provider has no exact chat-latest capability")
	}
	cfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.openai", Model: "chat-latest", Effort: "off"})
	if err != nil || cfg.ReasoningEffort != "" {
		t.Errorf("effective effort = %q, err = %v, want provider default", cfg.ReasoningEffort, err)
	}
}

func TestResponsesProbeRetriesRejectedOff(t *testing.T) {
	s, _, _ := modelService(t)
	calls := make(chan string, 3)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Reasoning *struct{ Effort string } `json:"reasoning"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload.Reasoning != nil {
			calls <- payload.Reasoning.Effort
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_value","param":"reasoning.effort","message":"Unsupported value: 'none'. Supported values are: 'medium'."}}`))
			return
		}
		calls <- ""
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
	}))
	t.Cleanup(gw.Close)
	off := "off"
	result := s.ProviderTest(t.Context(), ProbeInput{API: "responses", BaseURL: gw.URL, APIKey: fakeKey, Model: "unknown-model", Effort: &off})
	var efforts []string
	for len(calls) > 0 {
		efforts = append(efforts, <-calls)
	}
	if result["ok"] != true || result["effort"] != "" || !slices.Equal(efforts, []string{"none", ""}) {
		t.Errorf("Responses probe = %v, efforts = %v, want successful probe with empty effort echo", result, efforts)
	}
}

func TestPresetsMergeBuiltinAndPluginsInTheRequestLanguage(t *testing.T) {
	s, f, _ := modelService(t)
	f.presets = []LauncherPreset{
		{ID: "builtin/deepseek", Extension: "team", Name: "Team DeepSeek", Kind: "launcher", BaseURL: "https://gw.example.com"},
		{ID: "team/relay", Extension: "team", Name: "Relay", Kind: "launcher", BaseURL: "https://relay.example.com"},
	}
	zh := presetsIn(t, s, "zh-CN")
	en := presetsIn(t, s, "en-US")
	if len(zh) != len(BuiltinPresets())+1 || len(en) != len(zh) {
		t.Fatalf("built-in plus the plugin's new one: %v / %v", presetIDs(zh), presetIDs(en))
	}
	if en[0].ID != "builtin/anthropic" {
		t.Fatalf("English lists Anthropic first: %v", presetIDs(en))
	}
	ia := slices.Index(presetIDs(zh), "builtin/anthropic")
	for _, id := range []string{"builtin/deepseek", "builtin/kimi", "builtin/glm", "builtin/bailian", "builtin/minimax"} {
		if i := slices.Index(presetIDs(zh), id); i < 0 || i > ia {
			t.Fatalf("Chinese lists %s before Anthropic: %v", id, presetIDs(zh))
		}
	}
	if presetIDs(zh)[len(zh)-1] != "team/relay" || presetIDs(en)[len(en)-1] != "team/relay" {
		t.Fatal("the plugins' come after the built-in ones")
	}
	for _, list := range [][]LauncherPreset{zh, en} {
		i := slices.Index(presetIDs(list), "builtin/deepseek")
		if list[i].Extension != "team" || list[i].BaseURL != "https://gw.example.com" || list[i].SignupURL != "" {
			t.Fatalf("a plugin's preset with a built-in's id takes its place: %+v", list[i])
		}
	}
	glm := zh[slices.Index(presetIDs(zh), "builtin/glm")]
	if glm.Extension != "builtin" || glm.DisplayName != "智谱 GLM" || glm.Name != "Zhipu GLM" || glm.Description == "" || glm.SignupURL == "" {
		t.Fatalf("the built-in in Chinese: %+v", glm)
	}
	if g := en[slices.Index(presetIDs(en), "builtin/glm")]; g.DisplayName != "Zhipu GLM" {
		t.Fatalf("the built-in in English: %+v", g)
	}
}

func TestAddFromABuiltinPresetWithOnlyTheKey(t *testing.T) {
	s, _, _ := modelService(t)
	code, out := postLauncher(t, s, "zh-Hans", `{"preset":"builtin/glm","name":"","display_name":"","api_key":"sk-test"}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	var v LauncherView
	if err := json.Unmarshal(out["launcher"], &v); err != nil {
		t.Fatal(err)
	}
	if v.Name != "glm" || v.DisplayName != "智谱 GLM" || !v.HasKey || v.BaseURL != "https://open.bigmodel.cn/api/anthropic" ||
		v.Auth != "bearer" || v.Model != "glm-5.3" || v.SmallModel != "glm-5.3-flash" {
		t.Fatalf("filled in from the preset: %+v", v)
	}
	if _, ok := out["assigned"]; ok {
		t.Fatal("no assign asked, none answered")
	}
	code, out = postLauncher(t, s, "en", `{"preset":"builtin/glm","display_name":"智谱（工作）","api_key":"sk-test"}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	_ = json.Unmarshal(out["launcher"], &v)
	if v.Name != "glm-2" || v.DisplayName != "智谱（工作）" {
		t.Fatalf("a second one: %+v", v)
	}
	// Without a preset the display name can be Chinese too (an empty name there: TestAddWithoutAPresetGetsAName).
	if code, out := postLauncher(t, s, "zh-Hans", `{"name":"mine","display_name":"我的模型","base_url":"https://gw.example.com","model":"m"}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := postLauncher(t, s, "zh-Hans", `{"preset":"builtin/glm","display_name":"a\nb"}`); code != 400 {
		t.Fatalf("a display name with a line break: %d", code)
	}
	providers := s.ModelProviders(context.Background())
	if i := slices.IndexFunc(providers, func(p ModelProvider) bool { return p.ID == "launcher.glm" }); i < 0 || providers[i].Name != "智谱 GLM" {
		t.Fatalf("模型配置 shows the display name: %+v", providers)
	}
}

// A built-in direct API (a vendor without a Messages endpoint, such as Grok) is added with only the key as a provider
// the manager calls itself, without a small model, and its key test speaks the preset's protocol.
func TestAddFromABuiltinDirectAPIPreset(t *testing.T) {
	var path string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
	}))
	defer gw.Close()
	tested := 0
	for _, b := range BuiltinPresets() {
		p := b.LauncherPreset
		if p.Kind != "api" {
			continue
		}
		tested++
		s, _, _ := modelService(t)
		code, out := postLauncher(t, s, "en", `{"preset":"`+p.ID+`","name":"","display_name":"","api_key":"key-test"}`)
		if code != 200 {
			t.Fatalf("%s: %d %s", p.ID, code, out)
		}
		var v LauncherView
		if err := json.Unmarshal(out["launcher"], &v); err != nil {
			t.Fatal(err)
		}
		if v.Name != PresetSlug(p.ID) || !v.HasKey || v.Kind != "api" || v.API != p.API || v.BaseURL != p.BaseURL ||
			v.Model != PresetModel(p) || v.SmallModel != "" {
			t.Fatalf("%s: filled in from the preset: %+v", p.ID, v)
		}
		path = ""
		res := probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/test", `{"preset":"`+p.ID+`","base_url":"`+gw.URL+`","api_key":"`+fakeKey+`"}`)
		if res["ok"] != true || res["model"] != PresetModel(p) || path != "/v1/"+p.API {
			t.Fatalf("%s: the key test on its protocol: %v (%s)", p.ID, res, path)
		}
	}
	if tested == 0 {
		t.Fatal("no built-in direct API to test (Grok was one)")
	}
}

// Two providers the hub names from one preset tell apart in Model configuration; one the user named keeps that name.
func TestProvidersFromOnePresetKeepDistinctNames(t *testing.T) {
	s, f, _ := modelService(t)
	f.presets = []LauncherPreset{{ID: "team/gw", Extension: "team", Name: "Team Gateway", Kind: "launcher",
		BaseURL: "https://gw.example.com", Models: []extension.ProviderModel{{ID: "gw-large"}}}}
	for _, body := range []string{
		`{"preset":"builtin/glm","api_key":"sk-test"}`,
		`{"preset":"builtin/glm","api_key":"sk-test"}`,
		`{"preset":"builtin/glm","name":"work-glm","api_key":"sk-test"}`,
		`{"preset":"team/gw","name":"work-gw","api_key":"sk-test"}`,
	} {
		if code, out := postLauncher(t, s, "zh-Hans", body); code != 200 {
			t.Fatalf("%s: %d %s", body, code, out)
		}
	}
	names := map[string]string{}
	for _, p := range s.ModelProviders(context.Background()) {
		names[p.ID] = p.Name
	}
	for id, want := range map[string]string{
		"launcher.glm":      "智谱 GLM",
		"launcher.glm-2":    "智谱 GLM 2",
		"launcher.work-glm": "work-glm",
		"launcher.work-gw":  "work-gw",
	} {
		if names[id] != want {
			t.Errorf("%s shows %q, want %q (%v)", id, names[id], want, names)
		}
	}
}

func TestManagedCodexPresetModels(t *testing.T) {
	s, f, _ := modelService(t)
	const name, gateway = "codex-relay", "https://gw.example.com"
	f.presets = []LauncherPreset{{
		ID: "team/gw", Extension: "team", Kind: "launcher", BaseURL: gateway,
		Models: []extension.ProviderModel{{ID: "claude-preset-model"}},
	}}
	putLaunchers(t, s, StoredLauncher{
		Preset: "team/gw", DisplayName: "Relay",
		ManagedLauncher: proto.ManagedLauncher{
			Name: name, Agent: "codex", BaseURL: gateway,
			Models: []proto.ProviderModel{
				{ID: "cli-model"},
				{ID: "hub-model", Name: "Hub model", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
			},
		},
	})
	f.agentModels = map[string][]proto.AgentModel{name: {{ID: "cli-model", Name: "CLI model"}}}

	res, err := s.AskLauncherModels(t.Context(), "server", name, false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range res.Models {
		ids = append(ids, m.ID)
	}
	if res.Agent != "codex" || !slices.Equal(ids, []string{"cli-model", "hub-model"}) {
		t.Fatalf("%s models = %v, want the CLI and Hub models in order", res.Agent, ids)
	}
	if m := res.Models[0]; m.Name != "CLI model" {
		t.Fatalf("CLI model metadata = %+v", m)
	}
	if m := res.Models[1]; m.Name != "Hub model" || m.Description != "Relay" || m.DefaultEffort != "high" || !slices.Equal(m.Efforts, []string{"low", "high"}) {
		t.Fatalf("Hub model metadata = %+v", m)
	}
}

func TestConversationPickerListsSavedMessagesModels(t *testing.T) {
	for _, tc := range []struct {
		name, api, launcher string
		wantSaved           bool
	}{
		{name: "Messages", api: "messages", launcher: "relay", wantSaved: true},
		{name: "legacy Messages", launcher: "relay", wantSaved: true},
		{name: "Responses", api: "responses", launcher: "relay"},
		{name: "Chat Completions", api: "chat", launcher: "relay"},
		{name: "another runtime", api: "messages", launcher: "codex-relay"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := modelService(t)
			const gateway = "https://gateway.example.com"
			f.presets = []LauncherPreset{{ID: "team/gateway", Extension: "team", Kind: "launcher", BaseURL: gateway,
				Models: []extension.ProviderModel{{ID: "preset-only"}}}}
			putLaunchers(t, s, StoredLauncher{DisplayName: "Relay", ManagedLauncher: proto.ManagedLauncher{
				Name: tc.launcher, Kind: "api", API: tc.api, BaseURL: gateway, Model: "relay-default",
				Models: []proto.ProviderModel{
					{ID: "relay-default", Name: "Relay Default", Efforts: []string{"low", "medium"}, DefaultEffort: "medium"},
					{ID: "relay-large", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
					{ID: "relay-small", Name: "Relay Small", Efforts: []string{"low"}, DefaultEffort: "low"},
				},
			}})
			f.agentModels = map[string][]proto.AgentModel{tc.launcher: {
				{ID: "default", Name: "Default", Default: true, Resolved: "relay-default"},
				{ID: "opus", Name: "Opus", Resolved: "relay-large"},
			}}
			r := request(s, http.MethodGet, "/api/v1/machines/server/launchers/"+tc.launcher+"/models?purpose=assistant", "")
			var got proto.LauncherModels
			if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || r.Code != http.StatusOK {
				t.Fatalf("model list: %d %s", r.Code, r.Body.String())
			}
			wantIDs := []string{"default", "opus"}
			if tc.wantSaved {
				wantIDs = append(wantIDs, "relay-default", "relay-small")
			}
			var ids []string
			for _, row := range got.Models {
				ids = append(ids, row.ID)
			}
			if !slices.Equal(ids, wantIDs) {
				t.Fatalf("model IDs = %v, want %v", ids, wantIDs)
			}
			if row := got.Models[0]; !row.Default || row.Resolved != "relay-default" || len(row.Efforts) != 0 || row.DefaultEffort != "" {
				t.Errorf("Default row changed: %+v", row)
			}
			alias := got.Models[1]
			if !tc.wantSaved {
				if len(alias.Efforts) != 0 || alias.DefaultEffort != "" {
					t.Errorf("model metadata was merged for %s: %+v", tc.name, alias)
				}
				return
			}
			if alias.Name != "Opus" || alias.Resolved != "relay-large" || !slices.Equal(alias.Efforts, []string{"low", "high"}) || alias.DefaultEffort != "high" {
				t.Errorf("alias metadata: %+v", alias)
			}
			if row := got.Models[2]; row.Default || row.DefaultEffort != "medium" || !slices.Equal(row.Efforts, []string{"low", "medium"}) {
				t.Errorf("explicit model behind Default: %+v", row)
			}
			if row := got.Models[3]; row.Name != "Relay Small" || row.Description != "Relay" || row.DefaultEffort != "low" || !slices.Equal(row.Efforts, []string{"low"}) {
				t.Errorf("appended saved model: %+v", row)
			}
			if id, ok := s.ResolveLauncherModel(t.Context(), "server", tc.launcher, "relay-small"); !ok || id != "relay-small" {
				t.Errorf("resolveLauncherModel for the saved pick = %q, %v", id, ok)
			}
		})
	}
}

// A Claude Code row no one gave levels (a Claude Code that does not know the model yet, a gateway's /v1/models row) on
// a provider set up only through its env takes the catalog's for its model, whatever its spelling; levels Claude Code
// gave stay, and a model the catalog knows none for, another family's and another agent's rows get none. The
// catalog's verdicts read the rows the list cached, so the provider's Opus 5.5 is offered at every level there too.
func TestClaudeCodeRowsWithoutLevelsTakeTheCatalogs(t *testing.T) {
	s, f, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{DisplayName: "Gateway", ManagedLauncher: proto.ManagedLauncher{Name: "gw"}})
	f.agentModels = map[string][]proto.AgentModel{
		"gw": {
			{ID: "default", Name: "Default", Default: true, Resolved: "claude-opus-5-5[1m]"},
			{ID: "vendor/claude-opus-5-5", Name: "Opus 5.5 (vendor)", Description: "From gateway"},
			{ID: "claude-opus-5-5-20261101", Description: "From gateway"},
			{ID: "claude-sonnet-5", Efforts: []string{"low", "high"}},
			{ID: "claude-haiku-4-5"},
			{ID: "glm-5.2", Description: "From gateway"},
		},
		"codex-gw": {{ID: "claude-opus-5-5"}},
	}
	levels := func(launcher string) map[string][]string {
		t.Helper()
		r := request(s, http.MethodGet, "/api/v1/machines/server/launchers/"+launcher+"/models?purpose=assistant", "")
		var got proto.LauncherModels
		if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || r.Code != http.StatusOK {
			t.Fatalf("%s model list: %d %s", launcher, r.Code, r.Body.String())
		}
		out := map[string][]string{}
		for _, m := range got.Models {
			out[m.ID] = m.Efforts
		}
		return out
	}
	all := []string{"low", "medium", "high", "xhigh", "max"}
	rows := levels("gw")
	for id, want := range map[string][]string{
		"default":                  all,
		"vendor/claude-opus-5-5":   all,
		"claude-opus-5-5-20261101": all,
		"claude-sonnet-5":          {"low", "high"},
		"claude-haiku-4-5":         nil,
		"glm-5.2":                  nil,
	} {
		if !slices.Equal(rows[id], want) {
			t.Errorf("gw %s: levels %v, want %v", id, rows[id], want)
		}
	}
	if got := levels("codex-gw")["claude-opus-5-5"]; len(got) != 0 {
		t.Errorf("a Codex row took the catalog's Claude levels: %v", got)
	}

	code, body := launcherCall(t, s.host.(*serviceHost), "GET", "/api/v1/execution/catalog?machine=server&purpose=assistant", "")
	var cat proto.ExecutionCatalog
	if err := json.Unmarshal([]byte(body), &cat); err != nil || code != http.StatusOK {
		t.Fatalf("catalog: %d %s", code, body)
	}
	var efforts []string
	for _, v := range cat.Verdicts {
		if v.Spec.Channel == "gw" && v.Spec.Model == "claude-opus-5-5[1m]" {
			efforts = append(efforts, v.Spec.Effort)
		}
	}
	if !slices.Equal(efforts, all) {
		t.Errorf("catalog verdicts for the provider's default model: efforts %q, want %q", efforts, all)
	}
}

// A Claude provider model explicitly declared without thinking levels (ProviderModel.NoEffort or a channel model's
// EffortWire{Via: EffortNone}) keeps empty Efforts in the launcher model list and a single empty-effort verdict in the
// execution catalog, instead of being overwritten by the built-in catalog's levels.
func TestClaudeCodeRowsHonorSavedNoEffort(t *testing.T) {
	s, f, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{
		DisplayName: "NoEffort Gateway",
		ManagedLauncher: proto.ManagedLauncher{
			Name:    "gw",
			BaseURL: "https://gw.example.com",
			Model:   "claude-opus-5-5",
			Models: []proto.ProviderModel{
				{ID: "claude-opus-5-5", NoEffort: true},
				{ID: "claude-sonnet-5[1m]", NoEffort: true},
				{ID: "claude-sonnet-5", Efforts: []string{"low", "high"}},
				{ID: "claude-opus-5"},
				{ID: "vendor/claude-opus-5-5", NoEffort: true},
			},
		},
	})
	chanBody := `{"base_url":"https://ch.example.com","api_key":"` + fakeKey + `",
		"endpoints":["anthropic_messages"],
		"models":[{"canonical":"claude-opus-5-5","effort_wire":{"via":"none"}}],
		"bindings":[{"runtime":"claude","alias":"ch-claude"}]}`
	if code, raw := launcherCall(t, s.host.(*serviceHost), http.MethodPut, "/api/v1/execution/channels/ch", chanBody); code != http.StatusOK {
		t.Fatalf("PUT channel: %d %s", code, raw)
	}
	f.agentModels = map[string][]proto.AgentModel{
		"gw": {
			{ID: "default", Name: "Default", Default: true, Resolved: "claude-opus-5-5[1m]"},
			{ID: "claude-opus-5-5", Description: "From gateway"},
			{ID: "claude-opus-5-5[1m]", Description: "From gateway"},
			{ID: "claude-sonnet-5[1m]", Description: "From gateway"},
			{ID: "claude-sonnet-5", Description: "From gateway"},
			{ID: "claude-opus-5", Description: "From gateway"},
		},
		"ch-claude": {
			{ID: "default", Name: "Default", Default: true, Resolved: "claude-opus-5-5"},
			{ID: "claude-opus-5-5", Description: "From channel"},
		},
	}

	levels := func(launcher string) map[string][]string {
		t.Helper()
		r := request(s, http.MethodGet, "/api/v1/machines/server/launchers/"+launcher+"/models?purpose=assistant", "")
		var got proto.LauncherModels
		if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || r.Code != http.StatusOK {
			t.Fatalf("%s model list: %d %s", launcher, r.Code, r.Body.String())
		}
		out := map[string][]string{}
		for _, m := range got.Models {
			out[m.ID] = m.Efforts
		}
		return out
	}

	all := []string{"low", "medium", "high", "xhigh", "max"}
	gwRows := levels("gw")
	for id, want := range map[string][]string{
		"default":                nil,
		"claude-opus-5-5":        nil,
		"claude-opus-5-5[1m]":    nil,
		"claude-sonnet-5[1m]":    nil,
		"vendor/claude-opus-5-5": nil,
		"claude-sonnet-5":        {"low", "high"},
		"claude-opus-5":          all,
	} {
		if !slices.Equal(gwRows[id], want) {
			t.Errorf("gw %s: levels %v, want %v", id, gwRows[id], want)
		}
	}

	chRows := levels("ch-claude")
	for id, want := range map[string][]string{
		"default":         nil,
		"claude-opus-5-5": nil,
	} {
		if !slices.Equal(chRows[id], want) {
			t.Errorf("ch-claude %s: levels %v, want %v", id, chRows[id], want)
		}
	}

	code, body := launcherCall(t, s.host.(*serviceHost), http.MethodGet, "/api/v1/execution/catalog?machine=server&purpose=assistant", "")
	var cat proto.ExecutionCatalog
	if err := json.Unmarshal([]byte(body), &cat); err != nil || code != http.StatusOK {
		t.Fatalf("catalog: %d %s", code, body)
	}
	verdictEfforts := map[string][]string{}
	for _, v := range cat.Verdicts {
		key := v.Spec.Channel + " " + v.Spec.Model
		verdictEfforts[key] = append(verdictEfforts[key], v.Spec.Effort)
	}
	for key, want := range map[string][]string{
		"gw claude-opus-5-5":        {""},
		"gw claude-sonnet-5[1m]":    {""},
		"gw vendor/claude-opus-5-5": {""},
		"gw claude-sonnet-5":        {"low", "high"},
		"gw claude-opus-5":          all,
		"ch claude-opus-5-5":        {""},
	} {
		if !slices.Equal(verdictEfforts[key], want) {
			t.Errorf("catalog verdict %s: efforts %q, want %q", key, verdictEfforts[key], want)
		}
	}
}

func keptOf(t *testing.T, out map[string]json.RawMessage) ([]string, []KeptPurpose) {
	t.Helper()
	var assigned []string
	var kept []KeptPurpose
	if err := json.Unmarshal(out["assigned"], &assigned); err != nil {
		t.Fatalf("assigned: %v %s", err, out["assigned"])
	}
	if err := json.Unmarshal(out["kept"], &kept); err != nil {
		t.Fatalf("kept: %v %s", err, out["kept"])
	}
	return assigned, kept
}

func TestAssignOnlyChangesCategoriesStillAtTheirDefault(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	code, out := postLauncher(t, s, "zh-Hans", `{"preset":"builtin/deepseek","api_key":"sk-test","assign":["assistant","agent.new"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	assigned, kept := keptOf(t, out)
	if !slices.Equal(assigned, []string{"assistant", "agent.new"}) || len(kept) != 0 {
		t.Fatalf("a fresh hub: %v %v", assigned, kept)
	}
	for _, id := range []string{"assistant", "agent.new"} {
		if b, err := s.ResolveModel(ctx, id); err != nil || b.Provider != "launcher.deepseek" || b.Model != "" {
			t.Fatalf("%s: %+v %v", id, b, err)
		}
	}
	// Both are chosen now: a second provider leaves them.
	code, out = postLauncher(t, s, "zh-Hans", `{"preset":"builtin/kimi","api_key":"sk-test","assign":["assistant","agent.new"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	assigned, kept = keptOf(t, out)
	if len(assigned) != 0 || !slices.Equal(kept, []KeptPurpose{{Purpose: "assistant", Reason: KeptCustomized}, {Purpose: "agent.new", Reason: KeptCustomized}}) {
		t.Fatalf("chosen ones are kept: %v %v", assigned, kept)
	}
	if b, _ := s.ResolveModel(ctx, "assistant"); b.Provider != "launcher.deepseek" {
		t.Fatalf("主对话 moved: %+v", b)
	}

	// A model picked for Agents counts as a choice; the main chat with nothing chosen still moves.
	s, _, _ = modelService(t)
	if r := modelRequest(s, "PATCH", "agent.new", `{"revision":0,"model":"claude-opus-5-5"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	code, out = postLauncher(t, s, "zh-Hans", `{"preset":"builtin/glm","api_key":"sk-test","assign":["assistant","agent.new"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	assigned, kept = keptOf(t, out)
	if !slices.Equal(assigned, []string{"assistant"}) || !slices.Equal(kept, []KeptPurpose{{Purpose: "agent.new", Reason: KeptCustomized}}) {
		t.Fatalf("%v %v", assigned, kept)
	}
	if b, _ := s.ResolveModel(ctx, "agent.new"); b.Provider != "launcher.claude" || b.Model != "claude-opus-5-5" {
		t.Fatalf("Agents' choice kept: %+v", b)
	}

	// A direct API on Responses cannot run the main chat or Agents: both stay where they were (an older client may
	// still ask).
	s, f, _ = modelService(t)
	f.presets = []LauncherPreset{{ID: "team/responses", Extension: "team", Name: "Responses", Kind: "api", API: "responses",
		BaseURL: "https://api.example.com", Model: "r-large"}}
	code, out = postLauncher(t, s, "zh-Hans", `{"preset":"team/responses","api_key":"sk-test","assign":["assistant","agent.new"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	assigned, kept = keptOf(t, out)
	if len(assigned) != 0 || !slices.Equal(kept, []KeptPurpose{{Purpose: "assistant", Reason: KeptIncompatible}, {Purpose: "agent.new", Reason: KeptIncompatible}}) {
		t.Fatalf("a direct API is not assigned: %v %v", assigned, kept)
	}
	for _, id := range []string{"assistant", "agent.new"} {
		if b, _ := s.ResolveModel(ctx, id); b.Provider == "launcher.responses" {
			t.Fatalf("%s moved to a direct API: %+v", id, b)
		}
	}

	// The main chat's launcher chosen in Settings › Assistant (or hub.json) is a choice too.
	s, f, _ = modelService(t)
	f.hello.Assistant.Launcher = "work"
	code, out = postLauncher(t, s, "zh-Hans", `{"preset":"builtin/glm","api_key":"sk-test","assign":["assistant"]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if assigned, kept = keptOf(t, out); len(assigned) != 0 || !slices.Equal(kept, []KeptPurpose{{Purpose: "assistant", Reason: KeptCustomized}}) {
		t.Fatalf("%v %v", assigned, kept)
	}

	// An empty list answers empty lists; an unknown category is refused before anything is stored.
	code, out = postLauncher(t, s, "zh-Hans", `{"preset":"builtin/kimi","api_key":"sk-test","assign":[]}`)
	if assigned, kept = keptOf(t, out); code != 200 || assigned == nil || kept == nil || len(assigned)+len(kept) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := postLauncher(t, s, "zh-Hans", `{"preset":"builtin/minimax","api_key":"sk-test","assign":["kb"]}`); code != 400 {
		t.Fatalf("assign kb: %d", code)
	}
	if slices.ContainsFunc(s.StoredLaunchers(ctx), func(l StoredLauncher) bool { return l.Name == "minimax" }) {
		t.Fatal("a refused request stored the provider")
	}
}

func TestProviderTestWithAPresetUsesItsDefaultModel(t *testing.T) {
	s, f, _ := modelService(t)
	var model, key, auth string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		model, key, auth = body.Model, r.Header.Get("x-api-key"), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"type":"message","content":[]}`))
	}))
	defer gw.Close()
	f.presets = []LauncherPreset{{ID: "team/gw", Extension: "team", Name: "GW", Kind: "launcher", BaseURL: gw.URL,
		Models: []extension.ProviderModel{{ID: "gw-large"}, {ID: "gw-small"}}}}
	out := probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/test", `{"preset":"team/gw","api_key":"`+fakeKey+`"}`)
	// The preset names no auth, so a provider saved from it launches with x-api-key, and the probe sends that alone.
	if out["ok"] != true || out["model"] != "gw-large" || model != "gw-large" || key != fakeKey || auth != "" {
		t.Fatalf("the preset's address and default model: %v (sent %q)", out, model)
	}
	out = probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/test", `{"preset":"team/gw","api_key":"`+fakeKey+`","model":"gw-small"}`)
	if out["ok"] != true || model != "gw-small" {
		t.Fatalf("a model given wins: %v", out)
	}
	out = probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/test", `{"preset":"team/none","api_key":"`+fakeKey+`"}`)
	if out["ok"] != false || out["error"] == "" {
		t.Fatalf("an unknown preset: %v", out)
	}
	// /discover resolves the preset the same way: its address when none is given, a base_url given wins.
	var listed string
	modelsGW := func(id string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				w.WriteHeader(404)
				return
			}
			listed = id
			_, _ = w.Write([]byte(`{"data":[{"id":"` + id + `"}]}`))
		}))
	}
	presetGW, otherGW := modelsGW("from-preset"), modelsGW("from-base-url")
	defer presetGW.Close()
	defer otherGW.Close()
	f.presets = []LauncherPreset{{ID: "team/gw", Extension: "team", Name: "GW", Kind: "launcher", BaseURL: presetGW.URL,
		Models: []extension.ProviderModel{{ID: "gw-large"}}}}
	out = probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/discover", `{"preset":"team/gw","api_key":"`+fakeKey+`"}`)
	if out["error"] != nil || listed != "from-preset" {
		t.Fatalf("discover with a preset: %v (listed %q)", out, listed)
	}
	out = probeResult(t, s.host.(*serviceHost), "/api/v1/launchers/discover", `{"preset":"team/gw","base_url":"`+otherGW.URL+`","api_key":"`+fakeKey+`"}`)
	if out["error"] != nil || listed != "from-base-url" {
		t.Fatalf("a base_url given beats the preset's: %v (listed %q)", out, listed)
	}
	// The built-in ones resolve the same way.
	pr, ok := s.PresetByID(context.Background(), "builtin/deepseek")
	if !ok || PresetModel(pr) != "deepseek-v4-pro" {
		t.Fatalf("%+v %v", pr, ok)
	}
}
