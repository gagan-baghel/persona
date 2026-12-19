package models

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestLauncherImportPreviewHasNoSecrets(t *testing.T) {
	_, mux := importTestHub(t, importAliases, nil)
	r := importRequest(mux, "GET", "")
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	body := r.Body.String()
	for _, secret := range []string{importKeyA, importKeyB, "hdr-test-value", importEnvSecret, importProxySecret, "team blue", "64000",
		`"api_key":`, `"headers":`, `"env":`} {
		if strings.Contains(body, secret) {
			t.Fatalf("the preview carries %q: %s", secret, body)
		}
	}
	var out struct {
		Machine   string             `json:"machine"`
		Providers []ImportedProvider `json:"providers"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &out)
	if out.Machine != "m1" || len(out.Providers) != 2 || !out.Providers[0].HasKey || !out.Providers[0].HasHeaders ||
		len(out.Providers[0].Models) != 2 || out.Providers[1].Models[0].ContextWindow != 1000000 {
		t.Fatalf("%+v", out)
	}
	g := out.Providers[0]
	wantSkipped := []SkippedEnv{{Name: "AWS_SECRET_ACCESS_KEY", Reason: "credential"}, {Name: "HTTPS_PROXY", Reason: "credential"}}
	if !g.HasEnv || !slices.Equal(g.EnvNames, []string{"CLAUDE_CODE_MAX_OUTPUT_TOKENS", "DISABLE_TELEMETRY", "EXTRA_MARK", "GATEWAY_LABEL"}) ||
		!reflect.DeepEqual(g.SkippedEnv, wantSkipped) || g.Proxy != "" || g.OwnService != proto.OwnServiceUse {
		t.Fatalf("env: %+v", g)
	}
	// gcc and gcc2 share the gateway and key: each is also a provider of its own; headers and env differ (the proxy
	// with a password is left out, so neither has one).
	if !slices.Equal(g.Differs, []string{"headers", "env"}) || len(g.Variants) != 2 || g.Variants[1].Name != "gcc2" ||
		g.Variants[1].HasEnv || len(g.Variants[1].Models) != 1 || g.Variants[0].Variants != nil || g.Variants[0].Differs != nil {
		t.Fatalf("variants: %+v", g)
	}
	if len(g.Sources) != 2 || g.Sources[0].File != "~/.bashrc" || g.Sources[1].File != "~/.zshrc" || g.Sources[0].Hide != "none" {
		t.Fatalf("sources: %+v", g.Sources)
	}
	// A provider without env still says so (has_env false), and the fields the web reads are there.
	for _, field := range []string{`"has_env":false`, `"own_service":"use"`, `"sources":[`, `"differs":["headers","env"]`, `"variants":[`,
		`"skipped_env":[{"name":"AWS_SECRET_ACCESS_KEY","reason":"credential"}`} {
		if !strings.Contains(body, field) {
			t.Fatalf("no %s in %s", field, body)
		}
	}
}

func TestLauncherImportCommitSealsAndMergesExisting(t *testing.T) {
	s, mux := importTestHub(t, importAliases, nil)
	ctx := context.Background()
	sealed, err := s.SealKey(importKeyB)
	if err != nil {
		t.Fatal(err)
	}
	existing := StoredLauncher{KeySealed: sealed, ManagedLauncher: proto.ManagedLauncher{Name: "kimi", BaseURL: "https://k.example.com",
		Model: "kept", Effort: "low", Models: []proto.ProviderModel{{ID: "kept"}}}}
	taken := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gcc", BaseURL: "https://elsewhere.example.com", Model: "x"}}
	if err := s.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{existing, taken}); err != nil {
		t.Fatal(err)
	}
	r := importRequest(mux, "POST", `{"machine":"m1","providers":["gcc","kcc"]}`)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if want := `{"created":["gcc-2"],"updated":["kimi"],"hidden":[],"kept":[]}`; strings.TrimSpace(r.Body.String()) != want {
		t.Fatalf("%s", r.Body.String())
	}
	for _, s := range []string{importKeyA, importKeyB, "hdr-test-value", importEnvSecret, importProxySecret} {
		if strings.Contains(r.Body.String(), s) {
			t.Fatal("the answer carries a secret")
		}
	}
	list := s.StoredLaunchers(ctx)
	if len(list) != 3 {
		t.Fatalf("%+v", list)
	}
	kimi, gcc := list[0], list[2]
	if kimi.Model != "kept" || kimi.Effort != "low" || kimi.KeySealed != sealed ||
		!reflect.DeepEqual(kimi.Models, []proto.ProviderModel{{ID: "kept"}, {ID: "kimi-k3", ContextWindow: 1000000}}) {
		t.Fatalf("an existing provider changed beyond its models: %+v", kimi)
	}
	if gcc.Name != "gcc-2" || gcc.Source != "zshrc:gcc@m1" || gcc.Auth != "" || gcc.APIKey != "" || gcc.Headers != "" || gcc.Env != "" ||
		gcc.HasEnv || len(gcc.Models) != 2 || gcc.OwnService != proto.OwnServiceUse || gcc.Share != ShareAll ||
		gcc.Delivery != proto.DeliveryOnDemand {
		t.Fatalf("%+v", gcc)
	}
	raw, _ := json.Marshal(list)
	for _, secret := range []string{importKeyA, "hdr-test-value", importEnvSecret, "team blue"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s stored in the clear", secret)
		}
	}
	env, err := s.OpenKey(gcc.EnvSealed)
	if want := "CLAUDE_CODE_MAX_OUTPUT_TOKENS=64000\nDISABLE_TELEMETRY=1\nEXTRA_MARK=" + importEnvSecret + "-kept\nGATEWAY_LABEL=\"team blue\""; err != nil || env != want {
		t.Fatalf("env %q %v, want %q", env, err, want)
	}
	if err := CheckEnv(env); err != nil {
		t.Fatalf("the imported env does not pass checkEnv: %v", err)
	}
	if key, err := s.OpenKey(gcc.KeySealed); err != nil || key != importKeyA {
		t.Fatalf("key not sealed: %v", err)
	}
	if hd, err := s.OpenKey(gcc.HeadersSealed); err != nil || !strings.Contains(hd, "hdr-test-value") {
		t.Fatalf("headers not sealed: %v", err)
	}
	if r := importRequest(mux, "POST", `{"machine":"m1","providers":["nope"]}`); r.Code != 400 {
		t.Fatalf("an unknown provider: %d", r.Code)
	}
}

func TestLauncherImportMachineErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
		body string
	}{
		{fmt.Errorf("m1: %w", apierr.ErrOffline), 503, `"code":"offline"`},
		{&rpc.Error{Message: "unknown method launchers.zshrc"}, 409, `"code":"node_outdated"`},
		{ErrNoSuchMachine, 404, ""},
	}
	for _, c := range cases {
		_, mux := importTestHub(t, nil, c.err)
		for _, method := range []string{"GET", "POST"} {
			r := importRequest(mux, method, `{"machine":"m1","providers":["x"]}`)
			if r.Code != c.code || !strings.Contains(r.Body.String(), c.body) {
				t.Fatalf("%v %s: %d %s", c.err, method, r.Code, r.Body.String())
			}
		}
	}
}

func TestLauncherPickerDefault(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	if err := s.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.gw", Model: "m1", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	// The main chat's record as an older hub stored it, on the Agent SDK: its default names no runtime.
	if err := s.host.Store().PutSetting(ctx, ModelRecordKey("assistant"), json.RawMessage(`{"revision":1,"binding":{"runtime":"agentsdk"}}`)); err != nil {
		t.Fatal(err)
	}
	if got := s.LauncherDefault(ctx, "agent.new"); !reflect.DeepEqual(got, map[string]any{"provider": "gw", "model": "m1", "effort": "high"}) {
		t.Fatalf("agent.new: %+v", got)
	}
	if got := s.LauncherDefault(ctx, "assistant"); got["provider"] != "claude" || got["runtime"] != nil {
		t.Fatalf("assistant: %+v", got)
	}
	if got := s.LauncherDefault(ctx, "kb"); got != nil {
		t.Fatalf("an API use has no launcher default: %+v", got)
	}
	r := httptest.NewRequest("GET", "/api/v1/machines/m1/launchers?purpose=assistant", nil)
	if got := s.PickerDefault(ctx, r, nil); got["provider"] != "claude" {
		t.Fatalf("?purpose= ignored: %+v", got)
	}
}

// One question decides whether an imported alias is hidden: the preview's hide and the import's agree, and an alias
// stays when something uses it or a computer would not get the provider in its place.
func TestImportHideCheck(t *testing.T) {
	laptop := []proto.Launcher{{Name: "acc", BaseURL: "https://a.example.com", Model: "a1"}}
	lang := func(s *Component) i18n.Lang { return s.RequestCtxLang(context.Background()) }
	// studio is m2's own acc: env over hideAlias's.
	studio := func(env map[string]string) map[string]hideRemote {
		a := hideAlias
		a.Env = maps.Clone(hideAlias.Env)
		for k, v := range env {
			if v == "" {
				delete(a.Env, k)
				continue
			}
			a.Env[k] = v
		}
		return map[string]hideRemote{"m2": {aliases: []ZshrcAlias{a}}}
	}
	onStudio := map[string][]proto.Launcher{"m1": laptop, "m2": {{Name: "acc", BaseURL: "https://a.example.com"}}}
	cases := []struct {
		name   string
		rc     map[string][]proto.Launcher
		remote map[string]hideRemote
		setup  func(t *testing.T, s *Component)
		want   func(s *Component) ImportSource
		asked  []string // the other computers asked for their aliases (nil: none)
	}{
		{
			name: "listed only where it comes from",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			want: func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "ok"} },
		},
		{
			name:   "another computer's alias reaches the same address with the same key",
			rc:     onStudio,
			remote: studio(map[string]string{"ANTHROPIC_BASE_URL": "https://a.example.com/v1/", "ANTHROPIC_MODEL": "other"}),
			want:   func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "ok"} },
			asked:  []string{"m2", "m2"}, // the preview's request, then the import's
		},
		{
			name:   "the same key as a bearer token",
			rc:     onStudio,
			remote: studio(map[string]string{"ANTHROPIC_API_KEY": "", "ANTHROPIC_AUTH_TOKEN": "Bearer " + importKeyA}),
			want:   func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "ok"} },
			asked:  []string{"m2", "m2"},
		},
		{
			name:   "another computer's alias reaches another address",
			rc:     onStudio,
			remote: studio(map[string]string{"ANTHROPIC_BASE_URL": "https://b.example.com"}),
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name:   "another computer's alias has the same address and another key: hiding it would switch accounts",
			rc:     onStudio,
			remote: studio(map[string]string{"ANTHROPIC_API_KEY": importKeyB}),
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name:   "another computer's alias has no address",
			rc:     onStudio,
			remote: studio(map[string]string{"ANTHROPIC_BASE_URL": ""}),
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name: "another computer lists it but has no such alias (a shell function)",
			rc:   onStudio,
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name:   "another computer is offline",
			rc:     onStudio,
			remote: map[string]hideRemote{"m2": {err: apierr.ErrOffline}},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name:   "another computer's node is too old to say",
			rc:     onStudio,
			remote: map[string]hideRemote{"m2": {err: &rpc.Error{Message: "unknown method launchers.zshrc"}}},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			asked: []string{"m2", "m2"},
		},
		{
			name:   "the existing provider has another computer's own key: that computer would switch accounts",
			rc:     onStudio,
			remote: studio(nil),
			setup: func(t *testing.T, s *Component) {
				putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), ManagedLauncher: proto.ManagedLauncher{
					Name: "gw-a", BaseURL: "https://a.example.com", Model: "a1"}})
				putMachineKeysL1(t, s, MachineKey{Launcher: "gw-a", Machine: "m2", KeySealed: sealedKeyL1(t, s, importKeyB)})
			},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
			// its own key differs: not asked
		},
		{
			name: "the existing provider's own key for this computer is another: it would switch accounts here",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), ManagedLauncher: proto.ManagedLauncher{
					Name: "gw-a", BaseURL: "https://a.example.com", Model: "a1"}})
				putMachineKeysL1(t, s, MachineKey{Launcher: "gw-a", Machine: "m1", KeySealed: sealedKeyL1(t, s, importKeyB)})
			},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Laptop"}}
			},
		},
		{
			name: "the existing provider skips computers with a service of their own",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), Share: ShareAll, ManagedLauncher: proto.ManagedLauncher{
					Name: "gw-a", BaseURL: "https://a.example.com", Model: "a1", OwnService: proto.OwnServiceSkip}})
			},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Laptop"}}
			},
		},
		{
			name: "the existing provider is out of another computer's scope (not asked)",
			rc:   onStudio,
			setup: func(t *testing.T, s *Component) {
				putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), Share: ShareSelected, ScopeMachines: []string{"m1"},
					ManagedLauncher: proto.ManagedLauncher{Name: "gw-a", BaseURL: "https://a.example.com", Model: "a1", OwnService: proto.OwnServiceUse}})
			},
			want: func(*Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "elsewhere", Elsewhere: []string{"Studio"}}
			},
		},
		{
			name: "merged into an existing provider that stands in everywhere",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), ManagedLauncher: proto.ManagedLauncher{
					Name: "gw-a", BaseURL: "https://a.example.com", Model: "a1"}})
			},
			want: func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "ok"} },
		},
		{
			name: "a purpose uses it",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				if err := s.SaveModelRecord(context.Background(), "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.acc"}); err != nil {
					t.Fatal(err)
				}
			},
			want: func(s *Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "in_use", Uses: agentUses(t, s, "acc")}
			},
		},
		{
			name: "a profile not in use names it, and a profile's Agent preset runs on it",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				putProfiles(t, s, ModelProfile{ID: "economy", Name: "Economy", Purposes: map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.acc"}}},
					ModelProfile{ID: "performance", Name: "Performance", Tiers: map[string]ModelTier{"fast": {Launcher: "acc"}, "slow": {Launcher: "other"}}})
			},
			want: func(s *Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "in_use", Uses: []string{
					i18n.T(lang(s), "assistant-models_import.use_profile", i18n.Args{"name": "Economy"}),
					i18n.T(lang(s), "assistant-models_import.use_tier", i18n.Args{"tier": "fast", "profile": "Performance"})}}
			},
		},
		{
			name: "in use wins over elsewhere, and no other computer is asked",
			rc:   onStudio,
			setup: func(t *testing.T, s *Component) {
				putProfiles(t, s, ModelProfile{ID: "performance", Name: "Performance", Tiers: map[string]ModelTier{"fast": {Launcher: "acc"}}})
			},
			want: func(s *Component) ImportSource {
				return ImportSource{Alias: "acc", Hide: "in_use", Uses: []string{
					i18n.T(lang(s), "assistant-models_import.use_tier", i18n.Args{"tier": "fast", "profile": "Performance"})}}
			},
		},
		{
			name: "Persona does not list it",
			rc:   map[string][]proto.Launcher{"m1": {{Name: "other", BaseURL: "https://a.example.com"}}},
			want: func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "none"} },
		},
		{
			name: "already hidden",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				if err := s.PutSetting(context.Background(), LaunchersHiddenKey, []string{"acc"}); err != nil {
					t.Fatal(err)
				}
			},
			want: func(*Component) ImportSource { return ImportSource{Alias: "acc", Hide: "none"} },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, mux, asked := hideTestHubOn(t, &downStoreL1{MemStore: &platformtest.MemStore{}}, []ZshrcAlias{hideAlias}, c.rc, c.remote)
			if c.setup != nil {
				c.setup(t, s)
			}
			defer func() {
				if !slices.Equal(*asked, c.asked) {
					t.Errorf("asked %v, want %v", *asked, c.asked)
				}
			}()
			want := c.want(s)
			preview := want
			preview.File = "~/.bashrc"
			if got := previewSources(t, mux); !reflect.DeepEqual(got, []ImportSource{preview}) {
				t.Fatalf("preview %+v, want %+v", got, preview)
			}
			ctx := context.Background()
			before, hiddenBefore := importWatchedL1(t, s), s.HiddenLaunchers(ctx)
			res := importAnswer(t, mux, `{"machine":"m1","providers":["acc"],"hide_aliases":true}`)
			wantHidden, wantKept := []string{}, []ImportSource{}
			switch want.Hide {
			case "ok":
				wantHidden = []string{"acc"}
			case "in_use", "elsewhere":
				wantKept = []ImportSource{want}
			}
			if !slices.Equal(res.Hidden, wantHidden) || !reflect.DeepEqual(res.Kept, wantKept) {
				t.Fatalf("hidden %v kept %+v, want %v %+v", res.Hidden, res.Kept, wantHidden, wantKept)
			}
			if hidden := s.HiddenLaunchers(ctx); !slices.Equal(hidden, append(hiddenBefore, wantHidden...)) {
				t.Fatalf("launchers.hidden %v", hidden)
			}
			if after := importWatchedL1(t, s); after != before {
				t.Fatalf("the import changed what uses launchers:\n%s\n%s", before, after)
			}
		})
	}
}

// A body from before hide_aliases (iOS, Android, an older web) merges the group and hides nothing.
func TestImportWithoutHideHidesNothing(t *testing.T) {
	_, mux := hideTestHub(t, []ZshrcAlias{hideAlias}, map[string][]proto.Launcher{"m1": {{Name: "acc", BaseURL: "https://a.example.com"}}})
	// The alias is listed, so its name is taken: the preview says the name the import really gives.
	if got := previewProviders(t, mux)[0]; got.Name != "acc" || got.CreateAs != "acc-2" || got.Sources[0].Hide != "ok" {
		t.Fatalf("%+v", got)
	}
	r := importRequest(mux, "POST", `{"machine":"m1","providers":["acc"]}`)
	if want := `{"created":["acc-2"],"updated":[],"hidden":[],"kept":[]}`; r.Code != 200 || strings.TrimSpace(r.Body.String()) != want {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
}

// Plain claude and the reserved names are never hidden: an alias named claude is imported, and stays listed.
func TestImportNeverHidesClaude(t *testing.T) {
	s, _ := hideTestHub(t, nil, map[string][]proto.Launcher{"m1": {{Name: "claude", BaseURL: "https://a.example.com"},
		{Name: "presets", BaseURL: "https://a.example.com", Source: "zshrc"}}})
	ctx := context.Background()
	f, err := s.ImportHideFacts(ctx, "m1", s.ZshrcLaunchers(ctx, false), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append([]string{"claude"}, ReservedLauncherNames...) {
		src, err := s.AliasHide(ctx, f, name, ImportedLauncher(ImportGroup{}, time.Time{}), "")
		if err != nil || src.Hide != "none" {
			t.Fatalf("%s: %+v %v", name, src, err)
		}
	}
}

// Aliases on one gateway and key that set more than the model differently: split imports each as its own provider
// with its own settings; a variant made from its alias before merges its model there; hiding goes per alias.
func TestImportSplitGroup(t *testing.T) {
	gw := func(alias string, env map[string]string, args ...string) ZshrcAlias {
		e := map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com", "ANTHROPIC_AUTH_TOKEN": importKeyA}
		for k, v := range env {
			e[k] = v
		}
		return ZshrcAlias{Alias: alias, Env: e, Command: "claude", Args: args}
	}
	aliases := []ZshrcAlias{
		gw("fast", map[string]string{"ANTHROPIC_MODEL": "m-fast", "ANTHROPIC_DEFAULT_HAIKU_MODEL": "m-mini", "CLAUDE_CODE_EFFORT_LEVEL": "low",
			"DISABLE_TELEMETRY": "1"}, "--verbose"),
		gw("deep", map[string]string{"ANTHROPIC_MODEL": "m-deep[1m]", "ANTHROPIC_DEFAULT_OPUS_MODEL": "m-deep", "CLAUDE_CODE_EFFORT_LEVEL": "high",
			"API_TIMEOUT_MS": "900000", "ANTHROPIC_CUSTOM_MODEL_OPTION": "m-extra"}),
		gw("again", map[string]string{"ANTHROPIC_MODEL": "m-again"}),
	}
	rc := map[string][]proto.Launcher{"m1": {{Name: "fast", BaseURL: "https://gw.example.com"}, {Name: "deep", BaseURL: "https://gw.example.com"},
		{Name: "again", BaseURL: "https://gw.example.com"}}}
	s, mux := hideTestHub(t, aliases, rc)
	ctx := context.Background()
	// "again" was imported on another computer before: its variant merges there.
	putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), ManagedLauncher: proto.ManagedLauncher{
		Name: "again-old", BaseURL: "https://gw.example.com", Model: "m-again", Source: "zshrc:again@m2", Models: []proto.ProviderModel{{ID: "m-again"}}}})
	if err := s.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.deep"}); err != nil {
		t.Fatal(err)
	}

	r := importRequest(mux, "GET", "")
	var out struct {
		Providers []ImportedProvider `json:"providers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || len(out.Providers) != 1 {
		t.Fatalf("%s", r.Body.String())
	}
	g := out.Providers[0]
	if g.Existing != "again-old" || !slices.Equal(g.Differs, []string{"tiers", "effort", "args", "limits", "env", "custom_model"}) || len(g.Variants) != 3 {
		t.Fatalf("group: existing %q differs %v variants %d", g.Existing, g.Differs, len(g.Variants))
	}
	if v := g.Variants; v[0].Existing != "" || v[1].Existing != "" || v[2].Existing != "again-old" ||
		v[1].Sources[0].Hide != "in_use" || v[0].Sources[0].Hide != "ok" || v[2].Sources[0].Hide != "ok" {
		t.Fatalf("variants: %+v", v)
	}
	// The names the import gives: the listed aliases' are taken; one that lands in a stored provider creates none.
	if v := g.Variants; g.CreateAs != "" || v[0].CreateAs != "fast-2" || v[1].CreateAs != "deep-2" || v[2].CreateAs != "" {
		t.Fatalf("create_as: %q %q %q %q", g.CreateAs, v[0].CreateAs, v[1].CreateAs, v[2].CreateAs)
	}

	res := importAnswer(t, mux, `{"machine":"m1","providers":["fast"],"split":["fast"],"hide_aliases":true}`)
	if !slices.Equal(res.Created, []string{"fast-2", "deep-2"}) || !slices.Equal(res.Updated, []string{"again-old"}) ||
		!slices.Equal(res.Hidden, []string{"fast", "again"}) ||
		!reflect.DeepEqual(res.Kept, []ImportSource{{Alias: "deep", Hide: "in_use", Uses: agentUses(t, s, "deep")}}) {
		t.Fatalf("%+v", res)
	}
	byName := map[string]StoredLauncher{}
	for _, l := range s.StoredLaunchers(ctx) {
		byName[l.Name] = l
	}
	fast, deep, again := byName["fast-2"], byName["deep-2"], byName["again-old"]
	if fast.Model != "m-fast" || fast.HaikuModel != "m-mini" || fast.Effort != "low" || !slices.Equal(fast.Args, []string{"--verbose"}) ||
		!reflect.DeepEqual(fast.Models, []proto.ProviderModel{{ID: "m-fast"}}) || fast.OwnService != proto.OwnServiceUse || fast.Source != "zshrc:fast@m1" {
		t.Fatalf("fast: %+v", fast)
	}
	if env, err := s.OpenKey(fast.EnvSealed); err != nil || env != "DISABLE_TELEMETRY=1" {
		t.Fatalf("fast env %q %v", env, err)
	}
	if deep.Model != "m-deep" || deep.OpusModel != "m-deep" || deep.Effort != "high" || deep.TimeoutMS != 900000 || deep.CustomModel != "m-extra" ||
		deep.Args != nil || deep.EnvSealed != "" || !reflect.DeepEqual(deep.Models, []proto.ProviderModel{{ID: "m-deep", ContextWindow: 1000000}}) {
		t.Fatalf("deep: %+v", deep)
	}
	if again.Model != "m-again" || again.Source != "zshrc:again@m2" || !reflect.DeepEqual(again.Models, []proto.ProviderModel{{ID: "m-again"}}) {
		t.Fatalf("again changed beyond its models: %+v", again)
	}
	if b, _ := s.ModelRecord(ctx, "agent.new"); b.Binding.Provider != "launcher.deep" {
		t.Fatalf("a purpose moved: %+v", b)
	}
}

// create_as is the name the import gives, as the import counts what is taken: the launchers Persona lists on every
// computer, the stored providers, and the names given earlier in the same import (groups and variants in order).
func TestImportPreviewSaysTheNameItCreates(t *testing.T) {
	alias := func(name, base, key string) ZshrcAlias {
		return ZshrcAlias{Alias: name, Command: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": base, "ANTHROPIC_API_KEY": key, "ANTHROPIC_MODEL": "m"}}
	}
	aliases := []ZshrcAlias{
		alias("a.cc", "https://one.example.com", importKeyA), // named a-cc, which another alias is
		alias("a-cc", "https://two.example.com", importKeyA),
		alias("fresh", "https://three.example.com", importKeyA), // listed nowhere under that name
		alias("kept", "https://four.example.com", importKeyB),   // its name is a stored provider's
	}
	rc := map[string][]proto.Launcher{"m1": {{Name: "a.cc"}, {Name: "a-cc"}}, "m2": {{Name: "kept"}}}
	s, mux := hideTestHub(t, aliases, rc)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "fresh-old", BaseURL: "https://other.example.com", Model: "x"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "kept-2", BaseURL: "https://other.example.com", Model: "x"}})
	var names, createAs []string
	for _, p := range previewProviders(t, mux) {
		names, createAs = append(names, p.Name), append(createAs, p.CreateAs)
	}
	if !slices.Equal(names, []string{"a-cc", "a-cc", "fresh", "kept"}) || !slices.Equal(createAs, []string{"a-cc-2", "a-cc-3", "", "kept-3"}) {
		t.Fatalf("names %v create_as %v", names, createAs)
	}
	res := importAnswer(t, mux, `{"machine":"m1","providers":["fresh","kept"]}`)
	if !slices.Equal(res.Created, []string{"fresh", "kept-3"}) {
		t.Fatalf("%+v", res)
	}
}

// Every name a group may take (its own, its variants') is taken for the groups after it, whichever the user picks:
// the preview and the import name alike. A name sent twice is imported once.
func TestImportNamesCountEveryPossibleName(t *testing.T) {
	gw := func(alias, base string) ZshrcAlias {
		return ZshrcAlias{Alias: alias, Command: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": base, "ANTHROPIC_API_KEY": importKeyA,
			"ANTHROPIC_MODEL": alias + "-model"}}
	}
	// p and q.r share a gateway (merged as p, or split as p and q-r); q-r is another gateway's alias. None is listed.
	aliases := []ZshrcAlias{gw("p", "https://one.example.com"), gw("q.r", "https://one.example.com"), gw("q-r", "https://two.example.com")}
	_, mux := hideTestHub(t, aliases, map[string][]proto.Launcher{})
	got := previewProviders(t, mux)
	if len(got) != 2 || got[0].CreateAs != "" || got[0].Variants[0].CreateAs != "" || got[0].Variants[1].CreateAs != "" ||
		got[1].Name != "q-r" || got[1].CreateAs != "q-r-2" {
		t.Fatalf("%+v", got)
	}
	// Only the later group, named twice: it still takes the name the preview said.
	if res := importAnswer(t, mux, `{"machine":"m1","providers":["q-r","q-r"]}`); !slices.Equal(res.Created, []string{"q-r-2"}) {
		t.Fatalf("%+v", res)
	}
}

// split names a group that is not imported: refused like an unknown name, nothing saved.
func TestImportSplitMustBeImported(t *testing.T) {
	s, mux := importTestHub(t, importAliases, nil)
	r := importRequest(mux, "POST", `{"machine":"m1","providers":["kcc"],"split":["gcc"]}`)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "gcc") {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if list := s.StoredLaunchers(context.Background()); len(list) != 0 {
		t.Fatalf("saved %+v", list)
	}
}

// The merged group keeps the first alias's settings; its aliases are each hidden when that is safe.
func TestImportMergedGroupHidesEachAlias(t *testing.T) {
	aliases := []ZshrcAlias{
		{Alias: "one", Command: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com", "ANTHROPIC_API_KEY": importKeyA,
			"ANTHROPIC_MODEL": "m1", "CLAUDE_CODE_EFFORT_LEVEL": "low"}},
		{Alias: "two", Command: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com", "ANTHROPIC_API_KEY": importKeyA,
			"ANTHROPIC_MODEL": "m2", "CLAUDE_CODE_EFFORT_LEVEL": "high"}},
	}
	rc := map[string][]proto.Launcher{"m1": {{Name: "one", BaseURL: "https://gw.example.com"}, {Name: "two", BaseURL: "https://gw.example.com"}},
		"m2": {{Name: "two", BaseURL: "https://elsewhere.example.com"}}}
	s, mux := hideTestHub(t, aliases, rc)
	putLaunchers(t, s, StoredLauncher{KeySealed: sealedKeyL1(t, s, importKeyA), ManagedLauncher: proto.ManagedLauncher{
		Name: "gw", BaseURL: "https://gw.example.com", Model: "m1", Effort: "medium", Models: []proto.ProviderModel{{ID: "m1"}}}})
	res := importAnswer(t, mux, `{"machine":"m1","providers":["one"],"hide_aliases":true}`)
	if !slices.Equal(res.Updated, []string{"gw"}) || len(res.Created) != 0 || !slices.Equal(res.Hidden, []string{"one"}) ||
		!reflect.DeepEqual(res.Kept, []ImportSource{{Alias: "two", Hide: "elsewhere", Elsewhere: []string{"Studio"}}}) {
		t.Fatalf("%+v", res)
	}
	gw := s.StoredLaunchers(context.Background())[0]
	if gw.Effort != "medium" || !reflect.DeepEqual(gw.Models, []proto.ProviderModel{{ID: "m1"}, {ID: "m2"}}) {
		t.Fatalf("%+v", gw)
	}
}

// agentUses are the purposes that follow New Agent's choice (alias), as Model configuration names them.
func agentUses(t *testing.T, s *Component, alias string) []string {
	t.Helper()
	ctx := context.Background()
	uses, err := s.ProviderModelUses(ctx, LauncherProvider(alias))
	p, _ := s.ModelPurposeDef(ctx, "agent.new")
	if err != nil || !slices.Contains(uses, p.Name) {
		t.Fatalf("%v %v", uses, err)
	}
	return uses
}

func putProfiles(t *testing.T, s *Component, profiles ...ModelProfile) {
	t.Helper()
	if err := s.PutSetting(context.Background(), ModelProfilesKey, ModelProfiles{Revision: 1, Profiles: profiles}); err != nil {
		t.Fatal(err)
	}
}
