package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Four launchers of the same gateway (Claude Code, Codex, Antigravity, a direct Messages API) fold into one channel of
// three protocols: their names stay their runtimes' aliases, their addresses their protocols'.
func TestReplaceLaunchersMergesIntoOneMultiProtocolChannel(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	for _, l := range []string{
		`{"name":"gate","base_url":"https://gate.example.com","model":"m1","small_model":"m1-small","compact_window":150000,"api_key":"` + fakeKey + `"}`,
		`{"name":"gate-codex","agent":"codex","base_url":"https://gate.example.com/v1","model":"gpt-x","args":["--search"],"api_key":"` + fakeKey + `"}`,
		`{"name":"agy-gate","agent":"agy","base_url":"https://gate.example.com/gemini","model":"gemini-4-neon","api_key":"` + fakeKey + `"}`,
		`{"name":"gate_api","kind":"api","api":"messages","base_url":"https://gate.example.com","model":"m1","api_key":"` + fakeKey + `"}`,
	} {
		if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", l); code != 200 {
			t.Fatal(code, raw)
		}
	}
	body := `{"base_url":"https://gate.example.com","endpoints":[{"protocol":"anthropic_messages"},{"protocol":"openai_responses"},{"protocol":"gemini_native"}],
		"model_policy":{"mode":"passthrough"},"replace_launchers":["gate","gate-codex","agy-gate","gate_api"]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gate", body); code != 200 {
		t.Fatal(code, raw)
	}
	want := map[string]string{"gate": "https://gate.example.com", "gate-codex": "https://gate.example.com/v1",
		"agy-gate": "https://gate.example.com/gemini", "gate_api": "https://gate.example.com"}
	for name, url := range want {
		l, ok := s.ManagedNamed(ctx, name)
		if !ok || l.ChannelAlias != "gate" || l.BaseURL != url || l.KeySealed == "" {
			t.Fatalf("%s = %+v %v", name, l, ok)
		}
	}
	if l, _ := s.ManagedNamed(ctx, "gate_api"); l.Kind != "api" {
		t.Fatalf("the direct API stays one: %+v", l)
	}
	// The launch tuning of each folded launcher lives on in its alias, so older computers start it as before.
	if l, _ := s.ManagedNamed(ctx, "gate"); l.SmallModel != "m1-small" || l.CompactWindow != 150000 {
		t.Fatalf("claude alias lost its tuning: %+v", l.ManagedLauncher)
	}
	if l, _ := s.ManagedNamed(ctx, "gate-codex"); !slices.Equal(l.Args, []string{"--search"}) {
		t.Fatalf("codex alias lost its args: %+v", l.ManagedLauncher)
	}
	if l, _ := s.ManagedNamed(ctx, "gate-omp"); l.SmallModel != "" || l.CompactWindow != 0 || len(l.Args) != 0 {
		t.Fatalf("a runtime never folded takes no other runtime's tuning: %+v", l.ManagedLauncher)
	}
	// Saving the channel again, as an older client does with bindings naming only the alias, keeps the tuning.
	resave := `{"base_url":"https://gate.example.com","endpoints":[{"protocol":"anthropic_messages"},{"protocol":"openai_responses"},{"protocol":"gemini_native"}],
		"model_policy":{"mode":"passthrough"},"bindings":[{"runtime":"claude","alias":"gate"},{"runtime":"codex","alias":"gate-codex"}]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gate", resave); code != 200 {
		t.Fatal(code, raw)
	}
	if l, _ := s.ManagedNamed(ctx, "gate"); l.SmallModel != "m1-small" || l.CompactWindow != 150000 {
		t.Fatalf("a resave dropped claude's tuning: %+v", l.ManagedLauncher)
	}
	if l, _ := s.ManagedNamed(ctx, "gate-codex"); !slices.Equal(l.Args, []string{"--search"}) {
		t.Fatalf("a resave dropped codex's args: %+v", l.ManagedLauncher)
	}
	if l, ok := s.ManagedNamed(ctx, "gate-omp"); !ok || l.Agent != "omp" {
		t.Fatalf("omp speaks Messages and runs on the channel too: %+v %v", l, ok)
	}
	d := s.ExecDecl(ctx)
	if sup := d.Channels["gate"]; sup.Runtime != "" || !slices.Equal(sup.Runtimes, []string{"agy", "claude", "codex", "omp"}) {
		t.Fatalf("one channel, every runtime by protocol: %+v", sup)
	}
	// A second launcher of a runtime already folded is refused.
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gate2","base_url":"https://gate.example.com","model":"m1"}`); code != 200 {
		t.Fatal(code, raw)
	}
	again := strings.Replace(body, `"replace_launchers":["gate","gate-codex","agy-gate","gate_api"]`, `"replace_launchers":["gate2"]`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gate", strings.Replace(again, `"replace_launchers":["gate2"]`, `"replace_launchers":["gate2","gate2"]`, 1)); code != 400 {
		t.Fatalf("folded twice = %d %s", code, raw)
	}
}

// "Answering questions" is a category of its own: by default on the triage's connection with Opus when that connection serves Claude
// models, the triage's model on another vendor's; a model the user picks for it wins, and the triage does not move.
func TestDelegateModel(t *testing.T) {
	for _, tc := range []struct{ triage, want string }{
		{"claude-haiku-5-5", "claude-opus-5-5"},
		{"gpt-5-mini", "gpt-5-mini"},
	} {
		f := newFakeHub()
		f.ownModels = true
		key := t.TempDir() + "/key"
		if err := os.WriteFile(key, []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.hello.Models.AI = ai.Config{BaseURL: "http://127.0.0.1:1", APIKeyFile: key, Model: tc.triage}
		s := newTestService(t, f)
		ctx := context.Background()
		b, err := s.ResolveModel(ctx, "agent.delegate")
		if err != nil || b.Model != tc.want || b.Provider != "legacy.kb" {
			t.Fatalf("%s: agent.delegate %+v %v, want %s", tc.triage, b, err, tc.want)
		}
		if b, _ := s.ResolveModel(ctx, "agent.triage"); b.Model != tc.triage {
			t.Fatalf("agent.triage moved: %+v", b)
		}
		p, err := s.ModelPurpose(ctx, "agent.delegate", s.ModelProviders(ctx))
		if err != nil || p.CategoryID != "agent.delegate" || len(p.Fields) == 0 || p.Effective.Model != tc.want {
			t.Fatalf("%s: settings show %+v %v", tc.triage, p, err)
		}
		// "Inherited From" says what it runs on: the triage's connection, and the model actually on it.
		if want := "跟「信息筛选」同一个接入（Persona 服务器知识 API），模型 " + tc.want; p.InheritedFrom != want {
			t.Fatalf("%s: inherited from %q, want %q", tc.triage, p.InheritedFrom, want)
		}
		setModel(t, s, "agent.delegate", assistantwire.ModelBinding{Model: "claude-sonnet-5-5"})
		if b, _ := s.ResolveModel(ctx, "agent.delegate"); b.Model != "claude-sonnet-5-5" {
			t.Fatalf("the user's pick: %+v", b)
		}
		if p, _ := s.ModelPurpose(ctx, "agent.delegate", s.ModelProviders(ctx)); p.InheritedFrom != "跟「信息筛选」同一个接入（Persona 服务器知识 API）" {
			t.Fatalf("%s: a model of the user's: inherited from %q", tc.triage, p.InheritedFrom)
		}
		setModel(t, s, "agent.delegate", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-sonnet-5-5"})
		if p, _ := s.ModelPurpose(ctx, "agent.delegate", s.ModelProviders(ctx)); p.InheritedFrom != "" {
			t.Fatalf("%s: a connection of the user's: inherited from %q", tc.triage, p.InheritedFrom)
		}
	}
}

// When no computer in the fleet reports claude_version or lists plain claude, native:claude is not declared at all.
func TestNativeClaudeAbsentWithoutClaudeVersion(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	f.devices = []assistantwire.Device{
		{ID: "box", Name: "Workstation", Online: true, Reachable: true},
	}
	s.ModelsConfigState().ZshrcMu.Lock()
	s.ModelsConfigState().Zshrc = map[string][]proto.Launcher{
		"box": {{Name: "work-claude", BaseURL: "https://gw.example.com", Source: "zshrc"}},
	}
	s.ModelsConfigState().ZshrcSync = map[string]LauncherSync{
		"box": {Machine: "box", Name: "Workstation", State: "ok", SyncedAt: &now},
	}
	s.ModelsConfigState().ZshrcMu.Unlock()

	d := s.ExecDecl(ctx)
	if _, ok := d.Channels[proto.NativeChannel("claude")]; ok {
		t.Fatalf("native:claude declared without claude_version: %+v", d.Channels)
	}
	if _, ok := d.Alias("claude"); ok {
		t.Fatalf("claude alias declared without claude_version: %+v", d.Aliases)
	}
	v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: proto.NativeChannel("claude")}, "box")
	if !v.Blocked() || !slices.Contains(reasonCodes(v), proto.ReasonChannelUnknown) {
		t.Fatalf("verdict without claude_version = %+v, want blocked channel_unknown", v)
	}
}

// withBindingTurn populates exec turn metadata for plain "claude" even when launchers.zshrc only lists shell aliases
// (plain claude comes from assistantwire.Device.ClaudeVersion).
func TestWithBindingTurnPlainClaudeWithShellAliasOnly(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	f.devices = []assistantwire.Device{
		{ID: "box", Name: "Workstation", Online: true, Reachable: true, ClaudeVersion: "2.1.322"},
	}
	s.ModelsConfigState().ZshrcMu.Lock()
	s.ModelsConfigState().Zshrc = map[string][]proto.Launcher{
		"box": {{Name: "work-claude", BaseURL: "https://gw.example.com", Source: "zshrc"}},
	}
	s.ModelsConfigState().ZshrcSync = map[string]LauncherSync{
		"box": {Machine: "box", Name: "Workstation", State: "ok", SyncedAt: &now},
	}
	s.ModelsConfigState().ZshrcMu.Unlock()

	params := map[string]any{}
	s.WithBindingTurn(ctx, params, "claude", "", "")
	turn, ok := params["exec"].(proto.ExecTurn)
	if !ok || turn.Spec.Runtime != "claude" || turn.Spec.Channel != proto.NativeChannel("claude") {
		t.Fatalf("withBindingTurn(claude) params[exec] = %#v, want native:claude", params["exec"])
	}
}

func TestLauncherHealthManualProbeCannotEraseNewLimit(t *testing.T) {
	s, f := launcherHealthHub(t)
	ctx := context.Background()
	oldReset, newReset := time.Now().Add(time.Hour), time.Now().Add(7*24*time.Hour)
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "You've hit your session limit", Kind: ErrKindUsageLimit, ResetsAt: &oldReset, Source: HealthSourceSession})
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, _ json.RawMessage) (any, error) {
		s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "You've hit your weekly limit", Kind: ErrKindUsageLimit, ResetsAt: &newReset, Source: HealthSourceSession})
		return proto.LauncherCheck{OK: true, Model: "m"}, nil
	})
	postJSON(t, s, "/api/v1/launchers/work/check?machine=l4")
	if r := healthState(s, "l4", "work"); !r.Unusable() || r.ResetsAt == nil || !r.ResetsAt.Equal(newReset) {
		t.Fatalf("manual probe erased new weekly exhaustion: %+v", r)
	}
}

func TestExternalNeverEntersAutomaticFallbackCandidates(t *testing.T) {
	s, _, l := externalPickFixture(t)
	fakeShell := l
	fakeShell.Source = "path" // the reserved identity still wins over a stale/misclassified source
	for _, list := range [][]proto.Launcher{{l}, {fakeShell}, {l, {Name: "ordinary", Source: "path"}}} {
		if got := LauncherInstead(assistantwire.Device{}, list); proto.IsExternalLauncher(got) {
			t.Fatalf("external launcher chosen as an Agent fallback: %s", got)
		}
	}
	if got := s.MainChatInstead(t.Context(), assistantwire.Device{ID: "server"}, "missing", "claude", []assistantwire.ConfiguredLauncher{{Launcher: l, AgentType: "claude"}}, []string{l.Name}); got != "" {
		t.Fatalf("external launcher chosen as main-chat fallback: %s", got)
	}
	withoutList, _ := s.LauncherWithoutInventory(t.Context(), "mac", l.Name)
	if StartableLauncher(l) || StartableLauncher(fakeShell) || withoutList.Agent != "" {
		t.Fatal("reserved external identity was treated as an ordinary automatic launcher")
	}
	if !StartableLauncher(proto.Launcher{Name: "external_example", Source: "path"}) {
		t.Fatal("the reserved prefix accidentally captured an ordinary shell launcher")
	}
	// A corrupt old managed record cannot participate in an API fallback.
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: l.Name, BaseURL: "https://example.invalid", Model: "vendor/model-one"}, KeySealed: "sealed"})
	if got := s.FallbackAPIProvider(t.Context()); got != "" {
		t.Fatalf("external launcher chosen as API fallback: %s", got)
	}
	if names, _, err := s.HealthLaunchers(t.Context(), "server"); err != nil || slices.Contains(names, l.Name) {
		t.Fatalf("reserved managed record became a health candidate: %v %v", names, err)
	}
	// The manual availability-test endpoint is not permission to execute this source.
	r := request(s, "POST", "/api/v1/launchers/"+l.Name+"/check", "")
	if r.Code != 400 {
		t.Fatalf("external availability probe: %d %s", r.Code, r.Body.String())
	}
}

func TestExternalFailureDoesNotTriggerHealthChecks(t *testing.T) {
	s, f, l := externalPickFixture(t)
	s.RecordStartFailure(t.Context(), "server", l.Name, errors.New("adapter_config_conflict"))
	if _, ok := s.LauncherHealth(t.Context(), "server", l.Name); ok {
		t.Fatal("adapter configuration failure became provider health")
	}
	if _, asked := s.ProbeLauncherHealth(t.Context(), "server", l.Name); asked {
		t.Fatal("external source was automatically probed")
	}
	list, _, err := s.HealthLaunchers(t.Context(), "server")
	if err != nil || slices.Contains(list, l.Name) || len(f.checked) != 0 {
		t.Fatalf("external source entered automatic health polling: %v %v %v", list, err, f.checked)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.ApplyPick(ctx, map[string]any{}, ModelPick{MachineID: "server", Launcher: l.Name, Model: "vendor/model-one"}); err == nil {
		t.Fatal("an arbitrary modelPick struct granted external scope")
	}
}

func TestSavedDefaultPlaceholderDoesNotReachExecutionWire(t *testing.T) {
	s, mux := launcherTestService(t)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannelM8); code != 200 {
		t.Fatal(code, raw)
	}
	params := map[string]any{"model": "default"}
	pick := s.WithExecTurn(t.Context(), params, ModelPick{Launcher: "gw-codex", Runtime: "codex", Channel: "gw", Model: "default"})
	if pick.Model != "" || params["model"] != nil {
		t.Fatalf("saved placeholder reached send: %+v %+v", pick, params)
	}
	params = map[string]any{"model": "default"}
	s.WithBindingTurn(t.Context(), params, "gw-codex", "default", "")
	if params["model"] != nil {
		t.Fatal("legacy binding forwarded a placeholder")
	}
}

// Every change is a rollback point; a rollback restores it (the launchers a change folded in included) and is a point
// itself, so it can be undone.
func TestChannelLedgerRollback(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw-claude","base_url":"https://old.example.com","model":"m1","api_key":"`+fakeKey+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	folded := strings.Replace(testChannelM8, `"bindings"`, `"replace_launchers":["gw-claude"],"bindings"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", folded); code != 200 {
		t.Fatal(code, raw)
	}
	if l, _ := s.ManagedNamed(ctx, "gw-claude"); l.ChannelAlias != "gw" {
		t.Fatalf("gw-claude not folded into the channel: %+v", l)
	}
	moved := strings.Replace(testChannelM8, "https://gw.example.com", "https://new.example.com", 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw?x=1", strings.Replace(moved, `{"base_url"`, `{"revision":2,"base_url"`, 1)); code != 409 {
		t.Fatalf("a stale revision = %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", strings.Replace(moved, `{"base_url"`, `{"revision":1,"base_url"`, 1)); code != 200 {
		t.Fatal(code, raw)
	}
	if l, _ := s.ManagedNamed(ctx, "gw-codex"); l.BaseURL != "https://new.example.com" {
		t.Fatalf("after the move: %+v", l)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/rollback", ""); code != 200 {
		t.Fatal(code, raw)
	}
	if l, _ := s.ManagedNamed(ctx, "gw-codex"); l.BaseURL != "https://gw.example.com" {
		t.Fatalf("rolled back: %+v", l)
	}
	v, err := s.ChannelCatalogView(ctx)
	if err != nil || v.Revision != 3 || len(v.Rollbacks) != 2 || v.Rollbacks[0].Action != "rollback" {
		t.Fatalf("ledger = %+v %v", v, err)
	}
	// Back to before the channel: gw-claude is the launcher of its own again, its key kept.
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/rollback", `{}`); code != 200 {
		t.Fatal(code, raw)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/rollback", `{"revision":`+jsonInt(v.Rollbacks[1].Revision)+`}`); code != 200 {
		t.Fatal(code, raw)
	}
	l, ok := s.ManagedNamed(ctx, "gw-claude")
	if !ok || l.ChannelAlias != "" || l.BaseURL != "https://old.example.com" || l.KeySealed == "" {
		t.Fatalf("gw-claude restored = %+v %v", l, ok)
	}
	if _, ok := s.ManagedNamed(ctx, "gw-codex"); ok {
		t.Fatal("the channel's alias outlived the channel")
	}
	if code, raw := launcherCall(t, mux, "DELETE", "/api/v1/execution/channels/nope", ""); code != 404 {
		t.Fatalf("delete unknown = %d %s", code, raw)
	}
}

func TestHealthRecognizesIndividualQuota(t *testing.T) {
	s, _ := launcherHealthHubOnL2(t, newStorelessService)
	r := s.RecordHealth(context.Background(), "box", "agy", HealthResult{Err: "API Error: Individual quota reached. Resets in 72h.", Source: HealthSourceCheck})
	if r.Kind != ErrKindUsageLimit || !r.Unusable() || r.RepairNow() || r.ResetsAt == nil || time.Until(*r.ResetsAt) < 71*time.Hour {
		t.Fatalf("quota treated as repairable failure: %+v", r)
	}
	if ClassifyLauncherError("API Error: 429 quota reached") == ErrKindUsageLimit {
		t.Fatal("generic gateway quota misclassified")
	}
}

func TestTierUnreadableCatalogStaysUnknown(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.launcherList = []proto.Launcher{{Name: "fast"}, {Name: "claude"}}
	putTierProfilesL3(t, s, "economy", map[string]ModelTier{
		"dev": {Launcher: "fast", Model: "m0", Candidates: []TierCandidate{{Launcher: "fast", Model: "m0"}, {Launcher: "claude", Model: "m1"}}},
	}, nil)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
		return nil, errors.New("model list unavailable")
	})
	pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
	if err != nil {
		t.Fatal(err)
	}
	if pick.Candidate != 0 || pick.Checks[0].ModelRejected {
		t.Fatalf("an unreadable catalog became proof of removal: %+v", pick)
	}
}

// Editing or deleting a profile tells the apps, as a switch does.
func TestProfileEditTellsTheApps(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	if _, err := s.SaveModelProfile(ctx, nil, "custom", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
		p.Name = "Custom"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := eventTypesB1(f); got != "model_profile" {
		t.Fatalf("save: %q", got)
	}
	if err := s.DeleteModelProfile(ctx, nil, "custom", ProfileActor{Kind: "hub"}); err != nil {
		t.Fatal(err)
	}
	if got := eventTypesB1(f); got != "model_profile model_profile" {
		t.Fatalf("delete: %q", got)
	}
}

func TestModelProfilesInheritedOverridesAndValidation(t *testing.T) {
	for _, tt := range []struct {
		name      string
		b         assistantwire.ModelBinding
		want      assistantwire.ModelBinding
		api       string
		wantError bool
	}{
		{"inherited model", assistantwire.ModelBinding{Model: "test-selected"}, assistantwire.ModelBinding{Model: "test-selected"}, "responses", false},
		{"inherited effort", assistantwire.ModelBinding{Effort: "high"}, assistantwire.ModelBinding{Effort: "high"}, "responses", false},
		{"messages effort", assistantwire.ModelBinding{Effort: "high"}, assistantwire.ModelBinding{Effort: "high"}, "messages", false},
		{"chat effort", assistantwire.ModelBinding{Effort: "high"}, assistantwire.ModelBinding{Effort: "high"}, "chat", false},
		{"missing provider", assistantwire.ModelBinding{Provider: "launcher.missing", Model: "test-selected"}, assistantwire.ModelBinding{}, "responses", true},
		{"bad effort", assistantwire.ModelBinding{Effort: "invalid"}, assistantwire.ModelBinding{}, "responses", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, f, st := modelService(t)
			ctx := context.Background()
			f.hello.Models.AI = ai.Config{API: tt.api, BaseURL: "https://example.invalid", APIKey: "test-key", Model: "test-original"}
			storeProfiles(t, st, ModelProfile{ID: "selected", Name: "Selected", Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": tt.b}})
			before, puts := profileStoreSnapshot(st)
			_, err := s.ApplyModelProfile(ctx, "selected", ProfileActor{Kind: "hub"})
			if (err != nil) != tt.wantError {
				t.Fatalf("switch error: %v", err)
			}
			if tt.wantError {
				requireProfileStoreUnchanged(t, st, before, puts)
				if eventTypesB1(f) != "" {
					t.Fatal("failed validation broadcast an event")
				}
			} else if r, err := s.ModelRecord(ctx, "inbox.triage"); err != nil || r.Binding != tt.want {
				t.Fatalf("binding = %+v, want %+v (err=%v)", r, tt.want, err)
			}
		})
	}
}

func TestAGYPartialQuotaRecoveryNotifiesModelCatalog(t *testing.T) {
	s, f := launcherHealthHub(t)
	fail := HealthResult{Agent: "agy", Model: "carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", Source: HealthSourceSession}
	s.RecordHealth(t.Context(), "l4", "agy", fail)
	fail.Model = "hydrogen"
	s.RecordHealth(t.Context(), "l4", "agy", fail)
	before := strings.Count(eventTypesB1(f), "launcher_health")
	s.RecordHealth(t.Context(), "l4", "agy", HealthResult{Ok: true, Agent: "agy", Model: "carbon", Source: HealthSourceCheck})
	if got := strings.Count(eventTypesB1(f), "launcher_health"); got != before+1 {
		t.Fatalf("partial recovery events %d, want %d", got, before+1)
	}
}

func TestAGYRepeatSameModelQuotaDoesNotSpamChangedEvents(t *testing.T) {
	s, f := launcherHealthHub(t)
	resetsSoon := time.Now().Add(10 * time.Hour).UTC().Truncate(time.Second)
	fail := HealthResult{
		Agent:    "agy",
		Model:    "carbon",
		Kind:     ErrKindUsageLimit,
		Err:      "usage limit reached. Resets in 10h0m0s.",
		Source:   HealthSourceSession,
		ResetsAt: &resetsSoon,
	}
	first := s.RecordHealth(t.Context(), "l4", "agy", fail)
	afterFirst := strings.Count(eventTypesB1(f), "launcher_health")
	if afterFirst != 1 {
		t.Fatalf("first failing event count = %d, want 1", afterFirst)
	}

	// Repeat probe and session failures on the same already-limited model (with drifting countdowns or stale Observed)
	// must not emit redundant failing -> failing launcher_health events.
	laterReset := resetsSoon.Add(2 * time.Minute)
	fail.Err = "usage limit reached. Resets in 10h2m0s."
	fail.ResetsAt = &laterReset
	fail.Source = HealthSourceCheck
	s.RecordHealth(t.Context(), "l4", "agy", fail)
	fail.Observed = &first
	s.RecordHealth(t.Context(), "l4", "agy", fail)
	if got := strings.Count(eventTypesB1(f), "launcher_health"); got != afterFirst {
		t.Fatalf("repeat same-model quota events = %d, want unchanged %d", got, afterFirst)
	}

	// A second model hitting quota changes LimitModels and emits one new event.
	fail.Observed = nil
	fail.Model = "hydrogen"
	s.RecordHealth(t.Context(), "l4", "agy", fail)
	if got := strings.Count(eventTypesB1(f), "launcher_health"); got != afterFirst+1 {
		t.Fatalf("new-model quota event count = %d, want %d", got, afterFirst+1)
	}
}

func TestChatSaveTierAliasRollbackOnlyKeepsProfileRevision(t *testing.T) {
	s, f, st := chatAliasFixtureM8(t)
	ctx := context.Background()
	profiles := ModelProfiles{Revision: 9, Profiles: []ModelProfile{{ID: "one", Name: "One"}}}
	launchers := LauncherModels{
		Model: ProfileValue("sonnet"), SmallModel: ProfileValue("haiku"), SubagentModel: ProfileValue("sonnet"),
		OpusModel: ProfileValue("haiku"), SonnetModel: ProfileValue("sonnet"), HaikuModel: ProfileValue("haiku"),
		FableModel: ProfileValue("sonnet"), Effort: ProfileValue("high"),
	}
	state := ModelProfileState{Active: "one", Previous: &ModelProfileImage{
		Purposes:  map[string]assistantwire.ModelBinding{"kb": {Provider: "launcher.chat", Model: "sonnet"}},
		Launchers: map[string]LauncherModels{"chat": launchers},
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
	if gotProfiles.Revision != 9 {
		t.Fatalf("rollback-only save changed profile revision to %d", gotProfiles.Revision)
	}
	gotState, err := s.ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gotState.Previous.Purposes["kb"].Model != "gw/sonnet" {
		t.Fatalf("rollback purpose = %+v", gotState.Previous.Purposes["kb"])
	}
	modelList := gotState.Previous.Launchers["chat"]
	for _, field := range LauncherModelFields(&modelList, nil) {
		if *field.Set == nil {
			t.Fatalf("%s was cleared", field.Name)
		}
		want := "gw/sonnet"
		if field.Name == "small_model" || field.Name == "opus_model" || field.Name == "haiku_model" {
			want = "gw/fast"
		} else if field.Name == "effort" {
			want = "high"
		}
		if **field.Set != want {
			t.Fatalf("%s = %q, want %q", field.Name, **field.Set, want)
		}
	}
	if eventTypesB1(f) != "model_profile" {
		t.Fatalf("rollback-only event = %q", eventTypesB1(f))
	}
}

func TestClaudeTierAliasEvidenceIsScopedToTheMachineAndLauncher(t *testing.T) {
	s, f := pickFixture(t)
	ctx := t.Context()
	f.devices = []assistantwire.Device{
		{ID: "server", Online: true, ClaudeVersion: "2.1.0"},
		{ID: "other", Online: true, ClaudeVersion: "2.1.0"},
	}
	const newer, older = "claude-opus-5-5", "claude-opus-4-6"
	modelList := []proto.ProviderModel{{ID: newer}, {ID: older}}
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Models: modelList}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "relay", Models: modelList}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "bare", Models: modelList, OpusModel: newer, DisableOneMillionSuffix: true}},
	)
	cache := func(machine, launcher, model string) {
		s.CacheLauncherModelRows(ctx, machine, launcher, []proto.AgentModel{{ID: model, Aliases: []string{"opus"}}})
	}
	cache("server", "gw", newer)
	cache("other", "gw", older)
	cache("server", "relay", older)
	cache("server", "claude", newer)
	cache("other", "claude", older)

	for _, tc := range []struct{ machine, channel, id, want string }{
		{"server", "gw", "opus", newer}, {"other", "gw", "opus", older},
		{"server", "relay", "opus", older}, {"other", "relay", "opus", ""},
		{"server", "native:claude", "opus", newer}, {"other", "native:claude", "opus", older},
		{"server", "bare", "opus[1m]", newer},
	} {
		v := s.ExecDecl(ctx).Judge(proto.ExecutionSpec{Runtime: "claude", Channel: tc.channel, Model: tc.id}, tc.machine)
		if tc.want == "" {
			if !v.Blocked() || v.Reasons[0].Code != proto.ReasonModelNotOffered {
				t.Fatalf("unmapped %+v resolved as %+v", tc, v)
			}
		} else if v.Blocked() || v.Spec.Model != tc.want || v.WireModel != tc.want {
			t.Fatalf("%+v resolved as %+v", tc, v)
		}
	}
	old := ModelPick{MachineID: "other", Launcher: "gw", Runtime: "claude", Channel: "gw", Model: "opus"}
	params := map[string]any{}
	if got := s.WithExecTurn(ctx, params, old); got.Model != older {
		t.Fatalf("old saved pick: %+v with %+v", got, params)
	}

	cache("server", "bare", older) // disagrees with the configured tier
	s.CacheLauncherModelRows(ctx, "server", "relay", []proto.AgentModel{{ID: "opus", Resolved: newer}, {ID: "opus", Resolved: older}})
	for _, channel := range []string{"bare", "relay"} {
		d := s.ExecDecl(ctx)
		for _, pick := range []proto.ExecutionSpec{{Model: "opus"}, {Runtime: "claude", Channel: channel, Model: "opus"}} {
			if _, err := d.ProjectSpec(channel, pick, "server"); err == nil {
				t.Fatalf("accepted conflicting mapping on %s for %+v", channel, pick)
			}
		}
	}
}

func TestModelProfilesCaptureCurrentConfiguration(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	sealed, err := s.SealKey("test-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	l := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "current", Model: "test-current", SmallModel: "test-small",
		SubagentModel: "test-subagent", OpusModel: "test-opus", SonnetModel: "test-sonnet", HaikuModel: "test-haiku",
		FableModel: "test-fable", Effort: "high", BaseURL: "https://example.invalid", Args: []string{"test-argument"}}, KeySealed: sealed}
	putLaunchers(t, s, l)
	for id, binding := range map[string]assistantwire.ModelBinding{
		"assistant":      {Provider: "launcher.current", Model: "test-chat", ConfigDir: AssistantConfigDirLegacy},
		"agent.new":      {Provider: "launcher.current", Model: "test-agents"},
		"agent.delegate": {Model: "test-delegate"},
	} {
		if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 3, Binding: binding}); err != nil {
			t.Fatal(err)
		}
	}
	before, puts := profileStoreSnapshot(st)
	for revision, id := range []string{"performance", "economy"} {
		body := fmt.Sprintf(`{"revision":%d,"name":%q,"capture":true}`, revision, id)
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/"+id, body); r.Code != http.StatusOK {
			t.Fatalf("creating a profile from current settings: %d %s", r.Code, r.Body.String())
		}
	}
	v := profilesOf(t, s)
	if v.Revision != 2 || v.Active != "" || v.Rollback != nil || len(v.Events) != 2 || v.Events[0].Action != "save" ||
		len(v.Profiles) != 2 {
		t.Fatalf("captured profiles: %+v", v)
	}
	for _, p := range v.Profiles {
		if p.Purposes["assistant"].Model != "test-chat" || p.Purposes["assistant"].ConfigDir != "" ||
			p.Purposes["agent.delegate"].Model != "test-delegate" || len(p.Changes) != 0 {
			t.Fatalf("capture differs from the current model-only configuration: %+v", p)
		}
		m := p.Launchers["current"]
		for _, field := range LauncherModelFields(&m, &l.ManagedLauncher) {
			if *field.Set == nil || **field.Set != *field.Launcher {
				t.Fatalf("capture lost launcher field %s", field.Name)
			}
		}
		// With Roles off, core follows Main chat and dev follows New Agents.
		core, dev := p.Tiers["core"], p.Tiers["dev"]
		if core.Description == "" || dev.Description == "" || len(p.Tiers) != 2 {
			t.Fatalf("captured tiers lack descriptions: %+v", p.Tiers)
		}
		core.Description, dev.Description = "", ""
		core.DisplayName, dev.DisplayName = "", ""
		// Each answers to its older name too, as a migrated one does (#15010).
		if !core.Equal(ModelTier{Launcher: "current", Model: "test-chat", Aliases: []string{"strong"}}) ||
			!dev.Equal(ModelTier{Launcher: "current", Model: "test-agents", Aliases: []string{"standard"}}) {
			t.Fatalf("tiers are not the current configuration: %+v", p.Tiers)
		}
	}
	after, n := profileStoreSnapshot(st)
	delete(after, ModelProfilesKey)
	delete(after, ModelProfileStateKey)
	if !reflect.DeepEqual(before, after) || n != puts+4 {
		t.Fatal("capturing reset model defaults or changed another setting")
	}
	if eventTypesB1(f) != "model_profile model_profile" || len(f.managed) != 0 {
		t.Fatal("capturing did not publish catalog changes or pushed launcher settings")
	}
	before, puts = profileStoreSnapshot(st)
	profilesOf(t, s)
	requireProfileStoreUnchanged(t, st, before, puts)

	// Recapturing an existing profile with Roles off leaves its tier definitions intact.
	if err := st.PutSetting(ctx, ModelRecordKey("assistant"), ModelRecord{Revision: 4,
		Binding: assistantwire.ModelBinding{Provider: "launcher.current", Model: "test-later", ConfigDir: AssistantConfigDirLegacy}}); err != nil {
		t.Fatal(err)
	}
	customTiers := map[string]ModelTier{"custom": {Launcher: "current", Model: "test-custom"}}
	if _, err := s.SaveModelProfile(ctx, nil, "performance", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
		p.Tiers = customTiers
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := request(s, "PUT", "/api/v1/model-profiles/performance", `{"revision":3,"name":"Captured","capture":true}`)
	if r.Code != http.StatusOK {
		t.Fatalf("capture: %d %s", r.Code, r.Body.String())
	}
	v = profilesOf(t, s)
	if v.Profiles[0].Purposes["assistant"].Model != "test-later" ||
		!reflect.DeepEqual(v.Profiles[0].Tiers, customTiers) || v.Profiles[1].Purposes["assistant"].Model != "test-chat" || v.Active != "" {
		t.Fatalf("capture applied or overwrote other profile data: %+v", v)
	}
	if got, err := s.ModelRecord(ctx, "assistant"); err != nil || got.Binding.Model != "test-later" || got.Revision != 4 {
		t.Fatalf("capture changed running configuration: %+v %v", got, err)
	}
}

func TestDiscoverySaveFailureAndRevisionConflict(t *testing.T) {
	s, mux := launcherTestService(t)
	status := 200
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(status)
		fmt.Fprint(w, `{"data":[{"id":"discovered"}]}`)
	}))
	defer gateway.Close()
	body := strings.Replace(testChannelM8, "https://gw.example.com", gateway.URL, 1)
	body = strings.Replace(body, `"models":`, `"model_policy":{"mode":"passthrough","discover":{"path":"/v1/models","refresh":"save"}},"models":`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	before := storedChannelNamedB1(t, s, "gw")
	if calls != 1 || before.ModelPolicy.DiscoveredAt.IsZero() {
		t.Fatal("save did not discover once")
	}
	status = 503
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/refresh-models", `{}`); code != 400 {
		t.Fatal(code, raw)
	}
	after := storedChannelNamedB1(t, s, "gw")
	if before.Rev() != after.Rev() || !before.ModelPolicy.DiscoveredAt.Equal(after.ModelPolicy.DiscoveredAt) {
		t.Fatal("failure changed saved channel")
	}
	status = 200
	revision := int64(-1)
	if err := s.RefreshChannelModels(t.Context(), "gw", &revision); err != ErrChannelRevision {
		t.Fatalf("stale refresh: %v", err)
	}
	if storedChannelNamedB1(t, s, "gw").Rev() != before.Rev() {
		t.Fatal("stale refresh wrote")
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/missing/refresh-models", `{}`); code != 404 {
		t.Fatal(code, raw)
	}
}

func TestDiscoveryDoesNotHoldMutationLockAndRejectsConcurrentSave(t *testing.T) {
	for _, trigger := range []string{"refresh", "save"} {
		t.Run(trigger, func(t *testing.T) {
			s, _ := launcherTestService(t)
			started, release := make(chan struct{}), make(chan struct{})
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
				fmt.Fprint(w, `{"data":[{"id":"discovered"}]}`)
			}))
			defer gateway.Close()
			releaseOnce := sync.OnceFunc(func() { close(release) })
			defer releaseOnce()
			cfg := proto.ChannelConfig{Name: "gw", BaseURL: gateway.URL, APIKey: fakeKey, Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}}
			if err := s.SaveChannel(t.Context(), cfg, nil); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				if trigger == "refresh" {
					done <- s.RefreshChannelModels(t.Context(), "gw", nil)
					return
				}
				discovering := cfg
				discovering.ModelPolicy = &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough, Discover: &proto.ModelDiscover{Path: "/v1/models", Refresh: "save"}}
				done <- s.SaveChannel(t.Context(), discovering, nil)
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("discovery did not start")
			}
			edited := cfg
			edited.DisplayName = "Manual edit"
			saved := make(chan error, 1)
			go func() { saved <- s.SaveChannel(t.Context(), edited, nil) }()
			select {
			case err := <-saved:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("upstream held the mutation lock")
			}
			releaseOnce()
			select {
			case err := <-done:
				if err != ErrChannelRevision {
					t.Fatalf("stale discovery: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("discovery did not finish")
			}
			c := storedChannelNamedB1(t, s, "gw")
			if c.DisplayName != "Manual edit" || len(c.Models) != 0 {
				t.Fatalf("stale discovery overwrote concurrent save: %+v", c)
			}
		})
	}
}

func TestDiscoveryTimestampIsReadOnly(t *testing.T) {
	s, _ := launcherTestService(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"data":[]}`) }))
	defer gateway.Close()
	cfg := proto.ChannelConfig{Name: "gw", BaseURL: gateway.URL, Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}, ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough, DiscoveredAt: time.Unix(1, 0)}}
	if err := s.SaveChannel(t.Context(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	if !storedChannelNamedB1(t, s, "gw").ModelPolicy.DiscoveredAt.IsZero() {
		t.Fatal("client forged a discovery timestamp")
	}
	if err := s.RefreshChannelModels(t.Context(), "gw", nil); err != nil {
		t.Fatal(err)
	}
	discoveredAt := storedChannelNamedB1(t, s, "gw").ModelPolicy.DiscoveredAt
	if err := s.SaveChannel(t.Context(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	if !storedChannelNamedB1(t, s, "gw").ModelPolicy.DiscoveredAt.Equal(discoveredAt) {
		t.Fatal("client overwrote the successful timestamp")
	}
	cfg.ModelPolicy = nil // an older client does not send the policy
	if err := s.SaveChannel(t.Context(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	if got := storedChannelNamedB1(t, s, "gw").ModelPolicy; got == nil || !got.DiscoveredAt.Equal(discoveredAt) {
		t.Fatal("an omitted policy cleared the successful timestamp")
	}

}

func TestDiscoveryKeepsImplicitPassthrough(t *testing.T) {
	s, _ := launcherTestService(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"data":[{"id":"recommended"}]}`) }))
	defer gateway.Close()
	cfg := proto.ChannelConfig{Name: "gw", BaseURL: gateway.URL, Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}}
	if err := s.SaveChannel(t.Context(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshChannelModels(t.Context(), "gw", nil); err != nil {
		t.Fatal(err)
	}
	c := storedChannelNamedB1(t, s, "gw")
	if len(c.Models) != 1 || c.ModelPolicy.Mode != proto.ModelPolicyPassthrough {
		t.Fatalf("discovery changed channel policy: %+v", c)
	}
	if v := s.ExecDecl(t.Context()).Judge(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "custom-unlisted"}, ""); v.Blocked() {
		t.Fatal("discovery blocked custom models")
	}
}

func TestLegacyClientSavePreservesPassthroughAndDiscoverWithDiscoveredModels(t *testing.T) {
	s, _ := launcherTestService(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"recommended-a"},{"id":"recommended-b"}]}`)
	}))
	defer gateway.Close()

	// 1. Implicit passthrough channel gains discovered models, then an older client (ModelPolicy == nil)
	// saves it back carrying the discovered models list. It must stay passthrough, not flip to fixed.
	implicit := proto.ChannelConfig{
		Name:      "gw-implicit",
		BaseURL:   gateway.URL,
		Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}},
	}
	if err := s.SaveChannel(t.Context(), implicit, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshChannelModels(t.Context(), "gw-implicit", nil); err != nil {
		t.Fatal(err)
	}
	before := storedChannelNamedB1(t, s, "gw-implicit")
	if before.ModelPolicy == nil || before.ModelPolicy.Mode != proto.ModelPolicyPassthrough || len(before.Models) != 2 {
		t.Fatalf("after discovery = %+v", before)
	}
	legacySave := implicit
	legacySave.DisplayName = "Legacy Edit"
	legacySave.Models = before.Models
	legacySave.ModelPolicy = nil
	if err := s.SaveChannel(t.Context(), legacySave, nil); err != nil {
		t.Fatal(err)
	}
	after := storedChannelNamedB1(t, s, "gw-implicit")
	if after.ModelPolicy == nil || after.ModelPolicy.Mode != proto.ModelPolicyPassthrough || !after.ModelPolicy.DiscoveredAt.Equal(before.ModelPolicy.DiscoveredAt) {
		t.Fatalf("legacy save flipped or cleared policy: %+v", after.ModelPolicy)
	}
	if v := s.ExecDecl(t.Context()).Judge(proto.ExecutionSpec{Runtime: "codex", Channel: "gw-implicit", Model: "custom-unlisted"}, ""); v.Blocked() {
		t.Fatalf("legacy save blocked custom passthrough model: %+v", v)
	}

	// 2. Explicit passthrough channel with custom Discover config keeps both Mode and Discover across a legacy save.
	explicit := proto.ChannelConfig{
		Name:      "gw-explicit",
		BaseURL:   gateway.URL,
		Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}},
		ModelPolicy: &proto.ModelPolicy{
			Mode:     proto.ModelPolicyPassthrough,
			Discover: &proto.ModelDiscover{Path: "/custom/models", Protocol: proto.ProtocolOpenAIResponses, Refresh: "manual"},
		},
	}
	if err := s.SaveChannel(t.Context(), explicit, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshChannelModels(t.Context(), "gw-explicit", nil); err != nil {
		t.Fatal(err)
	}
	beforeExp := storedChannelNamedB1(t, s, "gw-explicit")
	legacyExp := explicit
	legacyExp.DisplayName = "Legacy Edit 2"
	legacyExp.Models = beforeExp.Models
	legacyExp.ModelPolicy = nil
	if err := s.SaveChannel(t.Context(), legacyExp, nil); err != nil {
		t.Fatal(err)
	}
	afterExp := storedChannelNamedB1(t, s, "gw-explicit")
	if afterExp.ModelPolicy == nil || afterExp.ModelPolicy.Mode != proto.ModelPolicyPassthrough ||
		afterExp.ModelPolicy.Discover == nil || afterExp.ModelPolicy.Discover.Path != "/custom/models" ||
		afterExp.ModelPolicy.Discover.Protocol != proto.ProtocolOpenAIResponses ||
		afterExp.ModelPolicy.Discover.Refresh != "manual" ||
		!afterExp.ModelPolicy.DiscoveredAt.Equal(beforeExp.ModelPolicy.DiscoveredAt) {
		t.Fatalf("legacy save lost explicit policy/discover: %+v", afterExp.ModelPolicy)
	}
}

func TestMachineDoctorChecksStaleSnapshotAndFixRefresh(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	f.devices = []assistantwire.Device{
		{ID: "box", Name: "Workstation", Online: true, Reachable: true, ClaudeVersion: "2.1.322"},
	}
	f.sessions["box"] = nil
	// Live launchers.list has a newly added shell alias "fresh-alias", while persisted launchers.zshrc only has "work".
	f.zshrc = map[string][]proto.Launcher{
		"box": {
			{Name: "work", BaseURL: "https://gw.example.com", Source: "zshrc"},
			{Name: "fresh-alias", BaseURL: "https://gw2.example.com", Source: "zshrc"},
		},
	}
	s.ModelsConfigState().ZshrcMu.Lock()
	s.ModelsConfigState().Zshrc = map[string][]proto.Launcher{
		"box": {{Name: "work", BaseURL: "https://gw.example.com", Source: "zshrc"}},
	}
	s.ModelsConfigState().ZshrcSync = map[string]LauncherSync{
		"box": {Machine: "box", Name: "Workstation", State: "ok", SyncedAt: &now},
	}
	s.ModelsConfigState().ZshrcMu.Unlock()

	// Read-only check catches the stale snapshot gap (fresh-alias is in picker but not yet in execution catalog).
	checks := s.MachineDoctorChecks(ctx, "box", i18n.En, false)
	if len(checks) != 1 || checks[0].Name != DoctorExecutionChannelsCheck || checks[0].Status != devicewire.DoctorStatusWarn {
		t.Fatalf("read-only doctor checks = %+v, want warn for fresh-alias", checks)
	}
	if !strings.Contains(checks[0].Detail, "fresh-alias") || !strings.Contains(checks[0].Hint, "fresh-alias") {
		t.Fatalf("read-only doctor detail/hint = %+v", checks[0])
	}

	// Fix refreshes the computer's launcher snapshot and clears the stale-snapshot mismatch (plain claude is also ready).
	fixedChecks := s.MachineDoctorChecks(ctx, "box", i18n.En, true)
	if len(fixedChecks) != 1 || fixedChecks[0].Name != DoctorExecutionChannelsCheck || fixedChecks[0].Status != devicewire.DoctorStatusOK {
		t.Fatalf("post-fix doctor checks = %+v, want ok", fixedChecks)
	}
}

// The three levels: native runs silently and is recommended, an experimental bridge runs with its notice and is never
// recommended, a combination with no common protocol is blocked with the reason and alternatives.
func TestValidateCombinationLevels(t *testing.T) {
	d := testDecl()
	native := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "m1"}, "m1")
	if native.Level() != proto.CombinationAllowed || !native.Recommended() || native.Launcher != "gw-claude" || len(native.Reasons) != 0 {
		t.Fatalf("native = %+v", native)
	}
	stable := d.Judge(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "m1"}, "m1")
	if stable.Level() != proto.CombinationAllowed || stable.Tier != proto.EdgeBridgedStable || stable.Protocol != proto.ProtocolOpenAIResponses {
		t.Fatalf("stable bridge = %+v", stable)
	}
	exp := d.Judge(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "m-exp"}, "m1")
	if exp.Level() != proto.CombinationNotice || exp.Recommended() || exp.Blocked() ||
		!slices.Contains(reasonCodes(exp), proto.ReasonBridgedExperimental) || !slices.Contains(reasonCodes(exp), proto.ReasonBridgeWarning) {
		t.Fatalf("experimental bridge = %+v", exp)
	}
	w := exp.ProtoVerdict(i18n.Lang("zh-Hans"))
	if w.Level != proto.CombinationNotice || len(w.Reasons) == 0 || !strings.Contains(w.Reasons[0].Text, "兼容桥接") {
		t.Fatalf("experimental bridge worded = %+v", w)
	}
	blocked := d.Resolve(proto.ExecutionSpec{Runtime: "agy", Channel: "gw", Model: "m1"}, "m1")
	if !blocked.Blocked() || reasonCodes(blocked)[0] != proto.ReasonNoCommonProtocol || len(blocked.Alternatives) == 0 {
		t.Fatalf("blocked = %+v", blocked)
	}
	if blocked.Err() == nil || blocked.ProtoVerdict(i18n.Lang("en")).Level != proto.CombinationBlocked {
		t.Fatalf("blocked err/wire = %v", blocked.Err())
	}
	for _, alt := range blocked.Alternatives {
		if alt.Model != "m1" || d.Judge(alt, "m1").Blocked() {
			t.Fatalf("alternative %+v does not run m1 on m1", alt)
		}
	}
	if v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "nope"}, ""); reasonCodes(v)[0] != proto.ReasonModelNotOffered {
		t.Fatalf("unknown model = %+v", v)
	}
	if v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "m1"}, "m2"); !slices.Contains(reasonCodes(v), proto.ReasonChannelOutOfScope) || !v.Blocked() {
		t.Fatalf("out of scope = %+v", v)
	}
	if v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "m1"}, "m9"); !slices.Contains(reasonCodes(v), proto.ReasonMachineUnknown) {
		t.Fatalf("unknown machine = %+v", v)
	}
}

// The model policy: fixed refuses an unlisted model, passthrough runs it with a notice; an old channel without a
// policy reads as passthrough with no models and fixed with some.
func TestChannelModelPolicy(t *testing.T) {
	d := testDecl()
	if v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "other"}, ""); !v.Blocked() || reasonCodes(v)[0] != proto.ReasonModelNotOffered {
		t.Fatalf("listed models without a policy are fixed: %+v", v)
	}
	gw := d.Channels["gw"]
	gw.ModelPolicy = &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough}
	d.Channels["gw"] = gw
	v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "other"}, "")
	if v.Blocked() || v.Level() != proto.CombinationNotice || !slices.Contains(reasonCodes(v), proto.ReasonModelUnlisted) || v.WireModel != "other" {
		t.Fatalf("passthrough = %+v", v)
	}
	if got := proto.EffectiveModelPolicy(nil, nil); got != proto.ModelPolicyPassthrough {
		t.Fatalf("no models, no policy = %s", got)
	}
}

// An empty runtime or channel is filled as the hub would run it: the best runnable alias.
func TestResolveFillsEmptyDimensions(t *testing.T) {
	d := testDecl()
	v := d.Resolve(proto.ExecutionSpec{Channel: "gw", Model: "m-exp"}, "m1")
	if v.Blocked() || v.Spec.Runtime != "claude" || v.Launcher != "gw-claude" || !v.Recommended() {
		t.Fatalf("resolve = %+v, want the native claude alias over the experimental codex one", v)
	}
	v = d.Resolve(proto.ExecutionSpec{Runtime: "codex", Model: "m1"}, "m1")
	if v.Blocked() || v.Spec.Channel != "gw" || v.Launcher != "gw-codex" {
		t.Fatalf("resolve runtime only = %+v", v)
	}
}

func TestProjectSpecNormalizesDefaultPlaceholder(t *testing.T) {
	d := testDecl()
	ch := d.Channels["gw"]
	ch.Models = nil
	d.Channels["gw"] = ch
	for _, launcher := range []string{"", "gw-codex", "unreported-codex"} {
		spec := proto.ExecutionSpec{Model: "default"}
		if launcher == "" {
			spec.Runtime = "codex"
			spec.Channel = "gw"
		}
		p, err := d.ProjectSpec(launcher, spec, "")
		if err != nil || p.Spec.Model != "" {
			t.Fatalf("placeholder escaped projection: %+v %v", p, err)
		}
	}
	if v := d.Resolve(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "default"}, ""); v.Blocked() || v.Spec.Model != "" {
		t.Fatalf("validation: %+v", v)
	}
	ch.Models = []proto.ChannelModel{{Canonical: "default"}}
	d.Channels["gw"] = ch
	if v := d.Judge(proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "default"}, ""); v.Spec.Model != "default" {
		t.Fatal("explicit listed ID was lost")
	}

}
