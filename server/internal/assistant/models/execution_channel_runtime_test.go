package models

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// refusedWith checks that a save answered 400 with err's own words: the check that refused it, not just any.
func refusedWith(t *testing.T, what string, code int, raw string, err error) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(raw), &body) != nil || code != 400 || body.Error != err.Error() {
		t.Errorf("%s = %d %s, want 400 %q", what, code, raw, err.Error())
	}
}

// fieldErr is the refusal of channel gw's field.
func fieldErr(field string) error {
	return i18n.Err("assistant-execution.err_channel_field", i18n.Args{"channel": "gw", "field": field})
}

// aliasView reads one launcher of GET /api/v1/launchers (the list) and GET /api/v1/launchers/{name} (the detail).
type aliasView struct {
	Name    string `json:"name"`
	Channel string `json:"channel"`
}

// A channel's alias says whose alias it is on every launcher read, so clients show it read-only instead of offering
// an editor the hub then refuses; a launcher of its own says nothing. Edit and delete of the alias stay refused.
func TestLauncherViewNamesTheChannelOfAnAlias(t *testing.T) {
	_, mux := launcherTestService(t)
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"own","base_url":"https://own.example.com","model":"m1","api_key":"`+fakeKey+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	body := `{"base_url":"https://gw.example.com","api_key":"` + fakeKey + `","endpoints":[{"protocol":"anthropic_messages"}],"model_policy":{"mode":"passthrough"}}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	code, raw := launcherCall(t, mux, "GET", "/api/v1/launchers", "")
	if code != 200 {
		t.Fatal(code, raw)
	}
	var list struct {
		Launchers []aliasView `json:"launchers"`
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatal(err)
	}
	byName := map[string]aliasView{}
	for _, v := range list.Launchers {
		byName[v.Name] = v
	}
	if v, ok := byName["gw-claude"]; !ok || v.Channel != "gw" {
		t.Fatalf("the list's alias = %+v (%v) in %s", v, ok, raw)
	}
	if v := byName["own"]; v.Channel != "" {
		t.Fatalf("a launcher of its own names a channel: %+v", v)
	}
	code, raw = launcherCall(t, mux, "GET", "/api/v1/launchers/gw-claude", "")
	if code != 200 {
		t.Fatal(code, raw)
	}
	var one struct {
		Launcher aliasView `json:"launcher"`
	}
	if err := json.Unmarshal([]byte(raw), &one); err != nil || one.Launcher.Channel != "gw" {
		t.Fatalf("the detail's alias = %+v %v in %s", one.Launcher, err, raw)
	}
	code, raw = launcherCall(t, mux, "GET", "/api/v1/launchers/own", "")
	var own struct {
		Launcher aliasView `json:"launcher"`
	}
	if err := json.Unmarshal([]byte(raw), &own); code != 200 || err != nil || own.Launcher.Name != "own" || own.Launcher.Channel != "" {
		t.Fatalf("the detail of a launcher of its own = %d %+v %s", code, own.Launcher, raw)
	}
	readOnly := i18n.Err("assistant-execution.err_alias_read_only", i18n.Args{"launcher": "gw-claude", "channel": "gw"})
	for _, c := range []struct{ method, body string }{
		{"PUT", `{"base_url":"https://gw.example.com","model":"m2"}`},
		{"DELETE", ""},
	} {
		code, raw := launcherCall(t, mux, c.method, "/api/v1/launchers/gw-claude", c.body)
		refusedWith(t, c.method+" of an alias", code, raw, readOnly)
	}
}

// The launcher the hub sends a computer for a channel's Claude Code carries the launch settings the owner set on the
// channel: default model and level, tiers, small and subagent models, windows, arguments.
func TestChannelRuntimeSettingsReachTheAlias(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	body := `{"base_url":"https://gw.example.com","api_key":"` + fakeKey + `","endpoints":[{"protocol":"anthropic_messages"},{"protocol":"openai_responses"}],
		"model_policy":{"mode":"passthrough"},
		"runtime_settings":[{"runtime":"claude","model":"claude-opus-5-5","effort":"high","small_model":"claude-haiku-5-5",
			"subagent_model":"claude-sonnet-5-5","subagent_force":true,"opus_model":"claude-opus-5-5","sonnet_model":"claude-sonnet-5-5",
			"haiku_model":"claude-haiku-5-5","fable_model":"claude-fable-5-2","compact_window":180000,"max_context":1000000,
			"disable_one_million_suffix":true,"args":["--verbose"]},
			{"runtime":"codex","model":"gpt-6.2-sol","args":["--search"]}]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	l, ok := s.ManagedNamed(ctx, "gw-claude")
	if !ok || l.ChannelAlias != "gw" {
		t.Fatalf("no claude alias: %+v %v", l, ok)
	}
	m := l.ManagedLauncher
	if m.Model != "claude-opus-5-5" || m.Effort != "high" || m.SmallModel != "claude-haiku-5-5" || m.SubagentModel != "claude-sonnet-5-5" ||
		!m.SubagentForce || m.OpusModel != "claude-opus-5-5" || m.SonnetModel != "claude-sonnet-5-5" || m.HaikuModel != "claude-haiku-5-5" ||
		m.FableModel != "claude-fable-5-2" || m.CompactWindow != 180000 || m.MaxContext != 1000000 || !m.DisableOneMillionSuffix ||
		!slices.Equal(m.Args, []string{"--verbose"}) {
		t.Fatalf("claude alias = %+v", m)
	}
	if cx, _ := s.ManagedNamed(ctx, "gw-codex"); cx.Model != "gpt-6.2-sol" || !slices.Equal(cx.Args, []string{"--search"}) || cx.OpusModel != "" {
		t.Fatalf("codex alias = %+v", cx.ManagedLauncher)
	}
	// What a computer receives is the alias as it reads it, the settings included.
	stored, err := s.ReadStoredLaunchers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	node, err := s.NodeLaunchers(stored)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(node, func(n proto.ManagedLauncher) bool { return n.Name == "gw-claude" })
	if i < 0 || node[i].OpusModel != "claude-opus-5-5" || node[i].CompactWindow != 180000 || node[i].Channel != "gw" {
		t.Fatalf("the computers' alias = %+v", node)
	}
	// The channel's view lists the settings of every runtime that runs, each under its alias name.
	v := storedChannelNamedB1(t, s, "gw").View(s.RuntimeCaps(ctx))
	j := slices.IndexFunc(v.RuntimeSettings, func(r proto.ChannelRuntimeSettings) bool { return r.Runtime == "claude" })
	if j < 0 || v.RuntimeSettings[j].Alias != "gw-claude" || v.RuntimeSettings[j].OpusModel == nil || *v.RuntimeSettings[j].OpusModel != "claude-opus-5-5" ||
		v.RuntimeSettings[j].SubagentForce != proto.BoolTrue || v.RuntimeSettings[j].Args == nil {
		t.Fatalf("view runtime settings = %+v", v.RuntimeSettings)
	}
	if k := slices.IndexFunc(v.RuntimeSettings, func(r proto.ChannelRuntimeSettings) bool { return r.Runtime == "omp" }); k < 0 || v.RuntimeSettings[k].Model != nil {
		t.Fatalf("a runtime with nothing set is listed bare: %+v", v.RuntimeSettings)
	}
}

// A save that leaves runtime_settings out (an older client), or names a slot with only some fields, keeps every other
// stored value; a field given empty clears it.
func TestChannelRuntimeSettingsKeepWhatASaveLeavesOut(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	base := `"base_url":"https://gw.example.com","endpoints":[{"protocol":"anthropic_messages"}],"model_policy":{"mode":"passthrough"}`
	put := func(extra string) {
		t.Helper()
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", `{`+base+extra+`}`); code != 200 {
			t.Fatal(code, raw)
		}
	}
	put(`,"api_key":"` + fakeKey + `","runtime_settings":[{"runtime":"claude","model":"claude-opus-5-5","small_model":"claude-haiku-5-5",
		"opus_model":"claude-opus-5-5","compact_window":150000,"subagent_force":true,"args":["--verbose"]}]`)
	put(``) // an older client: no runtime settings at all
	l, _ := s.ManagedNamed(ctx, "gw-claude")
	if l.Model != "claude-opus-5-5" || l.SmallModel != "claude-haiku-5-5" || l.OpusModel != "claude-opus-5-5" || l.CompactWindow != 150000 ||
		!l.SubagentForce || !slices.Equal(l.Args, []string{"--verbose"}) {
		t.Fatalf("a save without runtime settings changed them: %+v", l.ManagedLauncher)
	}
	put(`,"runtime_settings":[{"runtime":"claude","sonnet_model":"claude-sonnet-5-5"}]`) // one field
	l, _ = s.ManagedNamed(ctx, "gw-claude")
	if l.SonnetModel != "claude-sonnet-5-5" || l.OpusModel != "claude-opus-5-5" || l.Model != "claude-opus-5-5" || l.CompactWindow != 150000 {
		t.Fatalf("a one-field save changed the others: %+v", l.ManagedLauncher)
	}
	put(`,"runtime_settings":[{"runtime":"claude","small_model":"","compact_window":0,"subagent_force":false,"args":[]}]`) // cleared on purpose
	l, _ = s.ManagedNamed(ctx, "gw-claude")
	if l.SmallModel != "" || l.CompactWindow != 0 || l.SubagentForce || len(l.Args) != 0 || l.OpusModel != "claude-opus-5-5" {
		t.Fatalf("clearing = %+v", l.ManagedLauncher)
	}
	// An older client's binding for the slot keeps the settings it does not carry, as it kept a folded launcher's.
	put(`,"bindings":[{"runtime":"claude","alias":"gw-claude"}]`)
	l, _ = s.ManagedNamed(ctx, "gw-claude")
	if l.OpusModel != "claude-opus-5-5" || l.SonnetModel != "claude-sonnet-5-5" {
		t.Fatalf("an older client's binding dropped the settings: %+v", l.ManagedLauncher)
	}
}

// Runtime settings are checked as a launcher's own are, with the same words, and a refused save changes nothing.
func TestChannelRuntimeSettingsValidation(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	base := `{"base_url":"https://gw.example.com","api_key":"` + fakeKey + `","endpoints":[{"protocol":"anthropic_messages","api":true}],"model_policy":{"mode":"passthrough"},"runtime_settings":`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", base+`[{"runtime":"claude","model":"m1"}]}`); code != 200 {
		t.Fatal(code, raw)
	}
	for _, c := range []struct {
		settings string
		want     error
	}{
		{`[{"runtime":"claude","effort":"ultra"}]`, i18n.Err("assistant-models_launchers.err_effort_default",
			i18n.Args{"effort": strconv.Quote("ultra"), "levels": strings.Join(proto.EffortLevels, " / ")})},
		{`[{"runtime":"claude","compact_window":-1}]`, i18n.Err("assistant-models_launchers.err_compact_window_negative")},
		{`[{"runtime":"claude","max_context":-5}]`, i18n.Err("assistant-models_launchers.err_max_context_negative")},
		{`[{"runtime":"claude","args":["verbose"]}]`, i18n.Err("assistant-models_launchers.err_arg_dash", i18n.Args{"arg": strconv.Quote("verbose")})},
		{`[{"runtime":"claude","args":["--` + strings.Repeat("x", maxRuntimeArgLen) + `"]}]`, fieldErr("runtime_settings")},
		{`[{"runtime":"claude","opus_model":"bad model id"}]`, errModelInvalid("bad model id")},
		{`[{"runtime":"codex","model":"gpt"}]`, i18n.Err("assistant-execution.err_channel_runtime_unknown", i18n.Args{"channel": "gw", "runtime": "codex"})},
		{`[{"runtime":"claude","api":"messages"}]`, fieldErr("runtime_settings")},
		{`[{}]`, fieldErr("runtime_settings")},
		{`[{"runtime":"claude"},{"runtime":"claude"}]`, fieldErr("runtime_settings")},
		{`[{"api":"messages","small_model":"m-small"}]`, i18n.Err("assistant-models_launchers.err_api_launch_fields")},
	} {
		code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", base+c.settings+`}`)
		refusedWith(t, c.settings, code, raw, c.want)
	}
	if l, _ := s.ManagedNamed(ctx, "gw-claude"); l.Model != "m1" || l.Effort != "" || l.CompactWindow != 0 {
		t.Fatalf("a refused save changed the alias: %+v", l.ManagedLauncher)
	}
	// A direct API's own default model and thinking level are fine.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", base+`[{"api":"messages","model":"m1","effort":"low"}]}`); code != 200 {
		t.Fatal(code, raw)
	}
	if l, _ := s.ManagedNamed(ctx, "gw-api-messages"); l.Model != "m1" || l.Effort != "low" {
		t.Fatalf("direct API alias = %+v", l.ManagedLauncher)
	}
}

// A launcher folded into a channel keeps all its Claude Code settings on its alias, tiers and windows included,
// so the computers start it as before; a later save names only what it changes.
func TestFoldedLauncherKeepsItsClaudeSettings(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	l := `{"name":"gate","base_url":"https://gate.example.com","model":"claude-opus-5-5","small_model":"claude-haiku-5-5",
		"subagent_model":"claude-sonnet-5-5","subagent_force":true,"opus_model":"claude-opus-5-5","sonnet_model":"claude-sonnet-5-5",
		"haiku_model":"claude-haiku-5-5","fable_model":"claude-fable-5-2","max_context":1000000,"compact_window":160000,
		"disable_one_million_suffix":true,"effort":"high","api_key":"` + fakeKey + `"}`
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", l); code != 200 {
		t.Fatal(code, raw)
	}
	body := `{"base_url":"https://gate.example.com","endpoints":[{"protocol":"anthropic_messages"}],"model_policy":{"mode":"passthrough"},"replace_launchers":["gate"]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gate", body); code != 200 {
		t.Fatal(code, raw)
	}
	got, _ := s.ManagedNamed(ctx, "gate")
	m := got.ManagedLauncher
	if got.ChannelAlias != "gate" || m.Model != "claude-opus-5-5" || m.Effort != "high" || m.SmallModel != "claude-haiku-5-5" ||
		m.SubagentModel != "claude-sonnet-5-5" || !m.SubagentForce || m.OpusModel != "claude-opus-5-5" || m.SonnetModel != "claude-sonnet-5-5" ||
		m.HaikuModel != "claude-haiku-5-5" || m.FableModel != "claude-fable-5-2" || m.MaxContext != 1000000 || m.CompactWindow != 160000 ||
		!m.DisableOneMillionSuffix {
		t.Fatalf("folded alias = %+v", m)
	}
	// Saving a value the folded launcher had (even one a save would refuse now) passes as it is.
	resave := `{"base_url":"https://gate.example.com","endpoints":[{"protocol":"anthropic_messages"}],"model_policy":{"mode":"passthrough"},
		"runtime_settings":[{"runtime":"claude","model":"claude-opus-5-5","haiku_model":"claude-haiku-5-6"}]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gate", resave); code != 200 {
		t.Fatal(code, raw)
	}
	if got, _ := s.ManagedNamed(ctx, "gate"); got.HaikuModel != "claude-haiku-5-6" || got.OpusModel != "claude-opus-5-5" || got.Name != "gate" {
		t.Fatalf("resaved alias = %+v", got.ManagedLauncher)
	}
}

// Settings saves a channel's model list with each model's context window and thinking levels; the hub refuses
// a level list it would not take from a discovery, in its own words.
func TestChannelModelEditsAreChecked(t *testing.T) {
	s, mux := launcherTestService(t)
	put := func(models string) (int, string) {
		return launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", `{"base_url":"https://gw.example.com","api_key":"`+fakeKey+
			`","endpoints":[{"protocol":"anthropic_messages"}],"model_policy":{"mode":"fixed"},"models":`+models+`}`)
	}
	if code, raw := put(`[{"canonical":"m1","context_window":200000,"efforts":["low","high"],"default_effort":"high"},{"canonical":"m2"}]`); code != 200 {
		t.Fatal(code, raw)
	}
	c := storedChannelNamedB1(t, s, "gw")
	if m := modelNamed(t, c.Models, "m1"); m.ContextWindow != 200000 || !slices.Equal(m.Efforts, []string{"low", "high"}) || m.DefaultEffort != "high" {
		t.Fatalf("m1 = %+v", m)
	}
	m1 := i18n.Args{"model": "m1"}
	long := strings.Repeat("x", 40)
	for _, bad := range []struct {
		models string
		want   error
	}{
		{`[{"canonical":"m1","context_window":-1}]`, i18n.Err("assistant-models_launchers.err_model_context_negative", m1)},
		{`[{"canonical":"m1","max_output_tokens":-1}]`, i18n.Err("assistant-models_launchers.err_model_output_negative", m1)},
		{`[{"canonical":"m1","efforts":["low",""]}]`, i18n.Err("assistant-models_launchers.err_model_effort_empty", m1)},
		{`[{"canonical":"m1","efforts":["low","low"]}]`, fieldErr("models")},
		{`[{"canonical":"m1","efforts":["` + long + `"]}]`, i18n.Err("assistant-models_launchers.err_effort_model",
			i18n.Args{"model": "m1", "effort": strconv.Quote(long), "levels": strings.Join(proto.EffortWords, " / ")})},
		{`[{"canonical":"m1"},{"canonical":"m1"}]`, fieldErr("models")},
	} {
		code, raw := put(bad.models)
		refusedWith(t, bad.models, code, raw, bad.want)
	}
	// A level list a discovery wrote (here: stored as it came) passes when sent back unchanged, even past today's bounds.
	c = storedChannelNamedB1(t, s, "gw")
	if err := checkModelEdits("gw", c.Models, c.Models); err != nil {
		t.Fatalf("an unchanged list was refused: %v", err)
	}
	stored := []proto.ChannelModel{{Canonical: "m1", Efforts: []string{"low", "low"}}}
	if err := checkModelEdits("gw", stored, stored); err != nil {
		t.Fatalf("a stored list sent back as it was was refused: %v", err)
	}
}

// A discovered model the owner removes stays out on every later refresh while the upstream lists it; the view offers
// it back, and a save that lists it again brings it back for good. Models the owner edited keep their edits.
func TestRemovedDiscoveredModelStaysRemoved(t *testing.T) {
	s, mux := launcherTestService(t)
	gateway := discoveryGateway(t, 0, `{"id":"alpha"}`, `{"id":"beta"}`, `{"id":"gamma"}`)
	defer gateway.Close()
	saveDiscoveryChannel(t, mux, gateway.URL, `{"path":"/v1/models"}`)
	refreshDiscovery(t, mux)
	view := storedChannelNamedB1(t, s, "gw").View(nil)
	if len(view.Models) != 3 {
		t.Fatalf("first refresh = %+v", view.Models)
	}
	// The owner removes beta and gives alpha a context window and levels.
	view.Models = slices.DeleteFunc(view.Models, func(m proto.ChannelModel) bool { return m.Canonical == "beta" })
	for i := range view.Models {
		if view.Models[i].Canonical == "alpha" {
			view.Models[i].ContextWindow, view.Models[i].Efforts, view.Models[i].DefaultEffort = 400000, []string{"low", "high"}, "low"
		}
	}
	b, _ := json.Marshal(view)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", string(b)); code != 200 {
		t.Fatal(code, raw)
	}
	refreshDiscovery(t, mux)
	refreshDiscovery(t, mux)
	c := storedChannelNamedB1(t, s, "gw")
	if slices.ContainsFunc(c.Models, func(m proto.ChannelModel) bool { return m.Canonical == "beta" }) {
		t.Fatalf("a removed model came back on refresh: %+v", c.Models)
	}
	if a := modelNamed(t, c.Models, "alpha"); a.ContextWindow != 400000 || !slices.Equal(a.Efforts, []string{"low", "high"}) || a.DefaultEffort != "low" {
		t.Fatalf("the owner's edits were overwritten: %+v", a)
	}
	view = c.View(nil)
	if len(view.RemovedModels) != 1 || view.RemovedModels[0].Canonical != "beta" {
		t.Fatalf("view removed_models = %+v", view.RemovedModels)
	}
	// An older client saves the list it read (without beta): beta stays removed.
	b, _ = json.Marshal(proto.ChannelConfig{Name: "gw", BaseURL: view.BaseURL, Endpoints: view.Endpoints, Models: view.Models, ModelPolicy: view.ModelPolicy})
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", string(b)); code != 200 {
		t.Fatal(code, raw)
	}
	refreshDiscovery(t, mux)
	if c := storedChannelNamedB1(t, s, "gw"); slices.ContainsFunc(c.Models, func(m proto.ChannelModel) bool { return m.Canonical == "beta" }) {
		t.Fatalf("beta came back after an unrelated save: %+v", c.Models)
	}
	// Offering it back: the save lists beta again, and a refresh keeps it.
	view = storedChannelNamedB1(t, s, "gw").View(nil)
	view.Models = append(view.Models, view.RemovedModels...)
	b, _ = json.Marshal(view)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", string(b)); code != 200 {
		t.Fatal(code, raw)
	}
	refreshDiscovery(t, mux)
	c = storedChannelNamedB1(t, s, "gw")
	if !slices.ContainsFunc(c.Models, func(m proto.ChannelModel) bool { return m.Canonical == "beta" }) || len(c.DiscoveryRemoved) != 0 {
		t.Fatalf("beta was not brought back: %+v %v", c.Models, c.DiscoveryRemoved)
	}
}
