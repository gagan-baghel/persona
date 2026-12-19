package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/quota"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The model configuration (models.go, models_launchers.go): its records, providers and keys are the assistant's; the
// hub's facts (the machines' launchers, the plugins') come from the host's fake hub (serviceHost).

func TestModelConfigurationReadFailureIsNotAnOldHub(t *testing.T) {
	s, _, st := downModelServiceL1(t)
	st.failing(true)
	for _, method := range []string{"GET", "PATCH"} {
		body := ""
		if method == "PATCH" {
			body = `{"revision":0,"model":"selected"}`
		}
		if r := modelRequest(s, method, "agent.new", body); r.Code != http.StatusInternalServerError {
			t.Fatalf("%s database failure returned %d instead of 500: %s", method, r.Code, r.Body.String())
		}
	}
	st.failing(false)
	if r := modelRequest(s, "GET", "missing", ""); r.Code != http.StatusNotFound {
		t.Fatalf("unknown purpose returned %d", r.Code)
	}
}

func TestModelConfigurationPatchIsSparseAndVersioned(t *testing.T) {
	s, f, _ := modelService(t)
	f.hello.Models.AI = ai.Config{API: "responses", BaseURL: "https://api.example.com", APIKeyFile: "/tmp/test-key", Model: "original", ReasoningEffort: "low"}
	ctx := context.Background()
	r := modelRequest(s, "PATCH", "inbox.triage", `{"revision":0,"model":"selected"}`)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	r = modelRequest(s, "PATCH", "inbox.triage", `{"revision":1,"effort":"high"}`)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	b, err := s.ResolveModel(ctx, "inbox.triage")
	if err != nil || b.Model != "selected" || b.Effort != "high" {
		t.Fatalf("%+v %v", b, err)
	}
	if r := modelRequest(s, "PATCH", "inbox.triage", `{"revision":0,"model":"stale"}`); r.Code != 409 {
		t.Fatalf("stale write accepted: %d", r.Code)
	}
	if r := modelRequest(s, "PATCH", "inbox.triage", `{"revision":2,"model":null}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	b, _ = s.ResolveModel(ctx, "inbox.triage")
	if b.Model != "original" || b.Effort != "high" {
		t.Fatalf("restore inheritance: %+v", b)
	}
	if r := modelRequest(s, "PATCH", "kb", `{"revision":0,"model":"knowledge"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if b, _ = s.ResolveModel(ctx, "inbox.triage"); b.Model != "knowledge" || b.Effort != "high" {
		t.Fatalf("triage should inherit KB's model and keep its own effort: %+v", b)
	}
	for _, body := range []string{`{"revision":3,"model":""}`, `{"revision":3,"temperature":0.1}`, `{"model":"x"}`} {
		if r := modelRequest(s, "PATCH", "inbox.triage", body); r.Code != 400 {
			t.Fatalf("invalid patch accepted: %s (%d)", body, r.Code)
		}
	}
}

func TestModelConfigurationKeepsPinWhenLauncherDefaultChanges(t *testing.T) {
	const purpose = "agent.new"
	const original = "gpt-6.2-sol"
	const next = "gpt-6.2-astra"
	for _, tc := range []struct {
		name, modelJSON, override, after string
	}{
		{"pinned", `"gpt-6.2-sol"`, original, original},
		{"following", "null", "", next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := modelService(t)
			launcher := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx", Agent: "codex", Model: original}}
			putLaunchers(t, s, launcher)
			body := fmt.Sprintf(`{"revision":0,"provider":"launcher.cx","model":%s}`, tc.modelJSON)
			if r := modelRequest(s, "PATCH", purpose, body); r.Code != http.StatusOK {
				t.Fatalf("save model: %d %s", r.Code, r.Body.String())
			}
			check := func(want string) {
				t.Helper()
				p := purposeOf(t, s, purpose)
				if p.Override != (assistantwire.ModelBinding{Provider: "launcher.cx", Model: tc.override}) || p.Effective.Model != want {
					t.Fatalf("override = %+v, effective model = %q, want override %q and effective model %q", p.Override, p.Effective.Model, tc.override, want)
				}
			}
			check(original)
			launcher.Model = next
			putLaunchers(t, s, launcher)
			check(tc.after)
		})
	}
}

func TestModelConfigurationPreservesLegacyBaselines(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.Models = assistantwire.HubModels{AI: ai.Config{Model: "base", ReasoningEffort: "low"}, TriageAI: &ai.Config{Model: "triage"},
		JudgeAI: &ai.Config{Model: "judge"}, KBAI: &ai.Config{Model: "knowledge"}}
	f.hello.Assistant.Launcher = "conversation"
	s := newTestService(t, f)
	ctx := context.Background()
	if err := s.MigrateTriageInheritance(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"inbox.triage": "triage", "inbox.judge": "triage", "translate": "triage", "kb.compress": "knowledge", "assistant.title": "knowledge"} {
		b, err := s.ResolveModel(ctx, id)
		if err != nil {
			t.Errorf("%s: %+v %v", id, b, err)
			continue
		}
		if cfg, err := s.ApiConfig(ctx, b); err != nil || cfg.Model != want {
			t.Errorf("%s resolves to %q, %v, want %q", id, cfg.Model, err, want)
		}
	}
	for id, want := range map[string]string{"assistant": "conversation", "lark.agent": "conversation", "inbox.agent": "claude"} {
		b, err := s.ResolveModel(ctx, id)
		if err != nil || b.Provider != LauncherProvider(want) {
			t.Errorf("%s: %+v %v", id, b, err)
		}
	}
	for id, want := range map[string]string{PurposeLarkAgent: "launcher.conversation", PurposeAgent: "launcher.claude"} {
		if err := s.PutSetting(ctx, ModelKey(id), ModelRecord{Revision: 9, Binding: assistantwire.ModelBinding{Provider: "launcher.old"}}); err != nil {
			t.Fatal(err)
		}
		if b, _ := s.ResolveModel(ctx, id); b.Provider != want {
			t.Fatalf("%s: deprecated use override still applied", id)
		}
	}
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.new"}) // Lark /agent follows the Conversation defaults (#25834)
	for id, want := range map[string]string{PurposeLarkAgent: "launcher.conversation", PurposeAgent: "launcher.new"} {
		if b, _ := s.ResolveModel(ctx, id); b.Provider != want {
			t.Fatalf("%s: %s after the Agents selection, want %s", id, b.Provider, want)
		}
	}
	// manager.json's inbox.agent.machine (the hub has it) is where the AI twin runs.
	f.hello.Models.InboxAgentMachine = "server"
	f.hello.Assistant.Machines = []string{"server"}
	if p := purposeOf(t, s, "inbox.agent"); p.MachineID != "server" {
		t.Fatalf("%+v", p)
	}
}

func TestAllAPIModelPurposesReachTheSelectedModel(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	var mu sync.Mutex
	var model string
	srv := httptest.NewServer(noCatalog(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		var in struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		model = in.Model
		mu.Unlock()
		if r.Header.Get("x-api-key") != "private-test-key" {
			t.Error("wrong API credential")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": "{}"}}})
	}))
	defer srv.Close()
	key, err := s.SealKey("private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "direct", Kind: "api", API: "messages", BaseURL: srv.URL, Model: "provider-default"}, KeySealed: key})
	revisions := map[string]int{}
	for _, p := range ModelPurposes {
		if p.Kind != "api" {
			continue
		}
		category := ModelCategoryID(p.ID)
		r := modelRequest(s, "PATCH", category, fmt.Sprintf(`{"revision":%d,"provider":"launcher.direct","model":"%s"}`, revisions[category], p.ID))
		revisions[category]++
		if r.Code != 200 {
			t.Fatalf("%s: %d %s", p.ID, r.Code, r.Body.String())
		}
		if _, err := s.PurposeModel(p.ID).Complete(ctx, "", "x", 10); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		got := model
		mu.Unlock()
		if got != p.ID {
			t.Fatalf("%s sent %s", p.ID, got)
		}
	}
	listing := modelRequest(s, "GET", "", "").Body.String()
	if strings.Contains(listing, "private-test-key") || strings.Contains(listing, key) {
		t.Fatal("credential returned to client")
	}
	// A Messages API provider also runs claude on the nodes (#2455), so it goes to them with its key.
	if managed := mustManagedForNodes(t, s, ctx); len(managed) != 1 || managed[0].APIKey != "private-test-key" {
		t.Fatal("Messages API provider not sent to nodes")
	}
	_ = f
}

// A launcher for a gateway that takes only Bearer keeps that when added in the app, goes to the nodes with it, and the
// assistant's own Messages calls through it send Authorization: Bearer.
func TestBearerLauncherSavedSentAndCalled(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("authorization") != "Bearer private-test-key" || r.Header.Get("x-api-key") != "" {
			t.Errorf("credential sent as authorization %q, x-api-key %q", r.Header.Get("authorization"), r.Header.Get("x-api-key"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}})
	}))
	defer srv.Close()
	rec := request(s, "POST", "/api/v1/launchers", `{"name":"gw","base_url":"`+srv.URL+`","model":"m","api_key":"private-test-key","auth":"bearer"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"auth":"bearer"`) || strings.Contains(rec.Body.String(), "private-test-key") {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	// Every online node is given it, with the key (they keep it in memory for personad launch).
	f.mu.Lock()
	given := f.managed["server"]
	f.mu.Unlock()
	if len(given) != 1 || !given[0].BearerAuth() || given[0].APIKey != "private-test-key" {
		t.Fatalf("sent to nodes: %+v", given)
	}
	config, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.gw"})
	if err != nil {
		t.Fatal(err)
	}
	if text, err := ai.New(config).Complete(ctx, "", "hi", 10); err != nil || text != "ok" {
		t.Fatalf("complete: %q %v", text, err)
	}
	// A change from an app that predates auth sends none: the launcher stays bearer. One that says api_key changes it.
	for _, step := range []struct {
		body   string
		bearer bool
	}{
		{`{"base_url":"` + srv.URL + `","model":"m2"}`, true},
		{`{"base_url":"` + srv.URL + `","model":"m2","auth":"api_key"}`, false},
	} {
		if rec := request(s, "PUT", "/api/v1/launchers/gw", step.body); rec.Code != 200 {
			t.Fatalf("update %s: %d %s", step.body, rec.Code, rec.Body.String())
		}
		if managed := mustManagedForNodes(t, s, ctx); len(managed) != 1 || managed[0].BearerAuth() != step.bearer || managed[0].APIKey != "private-test-key" {
			t.Fatalf("after %s: %+v", step.body, managed)
		}
	}
}

func TestModelProviderSwitchDoesNotInheritAnotherProvidersModel(t *testing.T) {
	b := MergeModel(assistantwire.ModelBinding{Provider: "legacy.ai", Model: "old-model", Effort: "high"}, assistantwire.ModelBinding{Provider: "launcher.other"})
	if b.Model != "" || b.Effort != "" {
		t.Fatalf("mixed provider fields: %+v", b)
	}
}

func TestExplicitLauncherResetsPurposeSpecificModel(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.original", Model: "specific", Effort: "high"})
	params := map[string]any{"launcher": "different"}
	if err := s.ApplyModel(ctx, "agent.new", params); err != nil {
		t.Fatal(err)
	}
	if params["model"] != nil || params["effort"] != nil {
		t.Fatalf("old provider options inherited: %+v", params)
	}
	params = map[string]any{"launcher": "different", "model": "request-model"}
	if err := s.ApplyModel(ctx, "agent.new", params); err != nil {
		t.Fatal(err)
	}
	if params["model"] != "request-model" {
		t.Fatal("explicit request model lost")
	}
}

func TestModelDatabaseFailureDoesNotFallback(t *testing.T) {
	s, f, st := downModelServiceL1(t)
	f.hello.Models.AI = ai.Config{BaseURL: "https://api.example.com", Model: "old", APIKeyFile: "/tmp/key"}
	st.failing(true)
	if _, err := s.PurposeModel("inbox.triage").Complete(context.Background(), "", "", 1); err == nil {
		t.Fatal("database failure silently treated as unconfigured")
	}
}

// #388: with no manager.json "ai", API uses run on a keyed connection the assistant already has instead of failing, and
// say so.
func TestAPIModelPurposesFallBackToAKeyedConnection(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	var mu sync.Mutex
	var model string
	srv := httptest.NewServer(noCatalog(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not this test's client
			http.NotFound(w, r)
			return
		}
		var in struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		model = in.Model
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}})
	}))
	defer srv.Close()
	sent := func() string { mu.Lock(); defer mu.Unlock(); return model }
	key, err := s.SealKey("private-test-key")
	if err != nil {
		t.Fatal(err)
	}

	// Nothing to call: the status and the error say where to fix it, not only hub.json.
	if p := purposeOf(t, s, "inbox.draft"); p.Status != Mc(i18n.Default, ModelNoAPIStatus) {
		t.Fatalf("unconfigured status: %+v", p)
	}
	if _, err := s.PurposeModel("inbox.draft").Complete(ctx, "", "", 10); err == nil || !strings.Contains(err.Error(), "设置 › 模型配置") {
		t.Fatalf("unconfigured error: %v", err)
	}
	if triageUsableOf(t, s) {
		t.Fatal("nothing to call is usable")
	}

	// Keyless, hidden, Responses and model-less launchers are not candidates; a keyed Messages launcher is.
	launchers := []StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "nokey", BaseURL: srv.URL, Model: "m"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "hidden", BaseURL: srv.URL, Model: "m"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Name: "responses", API: "responses", BaseURL: srv.URL, Model: "m"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Name: "nomodel", BaseURL: srv.URL}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Name: "claude-gw", BaseURL: srv.URL, Model: "gateway-default"}, KeySealed: key},
	}
	putLaunchers(t, s, launchers...)
	if err := s.PutSetting(ctx, LaunchersHiddenKey, []string{"hidden"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"inbox.triage", "inbox.judge", "inbox.draft", "translate", "kb.compress", "assistant.title", "agent.title"} {
		p := purposeOf(t, s, id)
		if p.Effective.Provider != "launcher.claude-gw" || p.Effective.Model != "gateway-default" || p.Status != "未验证" {
			t.Fatalf("%s did not fall back: %+v", id, p)
		}
		if _, err := s.PurposeModel(id).Complete(ctx, "", "", 10); err != nil || sent() != "gateway-default" {
			t.Fatalf("%s: sent %q, %v", id, sent(), err)
		}
	}
	if !triageUsableOf(t, s) {
		t.Fatal("the keyed connection is usable")
	}
	if p := purposeOf(t, s, "kb"); p.InheritedFrom != "自动选择：claude-gw（Persona 服务器上能直接调用的接入）" {
		t.Fatalf("fallback not labelled: %+v", p)
	}
	if p := purposeOf(t, s, "translate"); p.CategoryID != "translate" || p.Parent != "" {
		t.Fatalf("translation is not an independent category: %+v", p)
	}

	// A direct API provider comes before a launcher; nothing is written as an override.
	launchers = append(launchers, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "direct", Kind: "api", API: "responses", BaseURL: srv.URL, Model: "api-default"}, KeySealed: key})
	putLaunchers(t, s, launchers...)
	if b, _ := s.ResolveModel(ctx, "inbox.draft"); b.Provider != "launcher.direct" {
		t.Fatalf("API provider not preferred: %+v", b)
	}
	if r, _ := s.ModelRecord(ctx, "inbox.draft"); r.Revision != 0 || r.Binding != (assistantwire.ModelBinding{}) {
		t.Fatalf("fallback was stored: %+v", r)
	}

	// An explicit choice wins over the fallback, and manager.json's "ai" still wins over it too.
	if r := modelRequest(s, "PATCH", "kb", `{"revision":0,"provider":"launcher.claude-gw","model":"picked"}`); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if b, _ := s.ResolveModel(ctx, "inbox.draft"); b.Provider != "launcher.claude-gw" || b.Model != "picked" {
		t.Fatalf("explicit choice lost: %+v", b)
	}
	f.hello.Models.AI = ai.Config{BaseURL: srv.URL, APIKeyFile: "/tmp/test-key", Model: "hub-json"}
	if b, _ := s.ResolveModel(ctx, "inbox.triage"); b.Provider != "launcher.claude-gw" || b.Model != "picked" {
		t.Fatalf("triage did not follow KB's explicit choice: %+v", b)
	}
	if r := modelRequest(s, "PATCH", "kb", `{"revision":1,"provider":null}`); r.Code != 200 {
		t.Fatalf("clear KB: %d %s", r.Code, r.Body.String())
	}
	if b, _ := s.ResolveModel(ctx, "inbox.triage"); b.Provider != "legacy.kb" || b.Model != "hub-json" {
		t.Fatalf("hub.json baseline replaced: %+v", b)
	}
}

// A runtime's launcher (DSH) is offered in the new-chat picker under its own source, and is not listed among the
// models of Settings › Models (it is not a ~/.zshrc function to probe, edit or hide).
func TestRuntimeLauncherKeepsItsSource(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	list := []proto.Launcher{{Name: "cc_ds", Model: "m1"}, {Name: "dsh", Model: "DeepSeek Harness", Source: "dsh"}}
	f.launcherList = list
	got, err := s.MachineLaunchers(ctx, "server")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != "zshrc" || got[1].Name != "dsh" || got[1].Source != "dsh" {
		t.Fatalf("picker %+v", got)
	}
	views := s.LauncherViews(ctx)
	if len(views) != 1 || views[0].Name != "cc_ds" || len(views[0].Machines) != 1 {
		t.Fatalf("设置 › 模型 lists %+v", views)
	}
}

// The list: the managed ones first, then the machines' ~/.zshrc ones by name (one row for a name on several machines);
// deleting a ~/.zshrc one hides it (the pickers leave it out), restore brings it back; a managed one in use is not
// deleted under its category, and the nodes are told when one goes.
func TestLaunchersListHideRestoreDelete(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["laptop"] = nil
	f.devices = []assistantwire.Device{{ID: "server", Name: "server", Online: true}, {ID: "laptop", Name: "laptop", Online: true}}
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "work", BaseURL: "https://gw.example.com"}, {Name: "claude"}},
		"laptop": {{Name: "work"}, {Name: "alpha"}, {Name: "claude-demo", BaseURL: "https://gw2.example.com", Source: "path"}}}
	f.mu.Unlock()
	// No key: not what the API categories fall back to (that would keep it from being deleted).
	if rec := request(s, "POST", "/api/v1/launchers", `{"name":"mine","base_url":"https://gw.example.com","model":"m","api_key":""}`); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := request(s, "POST", "/api/v1/launchers", `{"name":"work","base_url":"https://gw.example.com","model":"m"}`); rec.Code != http.StatusConflict {
		t.Fatalf("a name taken by a ~/.zshrc launcher: %d", rec.Code)
	}
	var list struct {
		Launchers []LauncherView `json:"launchers"`
	}
	rec := request(s, "GET", "/api/v1/launchers", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, v := range list.Launchers {
		names = append(names, v.Name+":"+v.Source+":"+strings.Join(v.Machines, "+"))
	}
	// A wrapper script on the laptop's PATH (#5954) is one of its own launchers too, its source kept. Plain claude (the
	// server lists it) comes last as the built-in launcher (#2854).
	if strings.Join(names, " ") != "mine:persona: alpha:zshrc:laptop claude-demo:path:laptop work:zshrc:server+laptop claude:builtin:server" {
		t.Fatalf("%v %s", names, rec.Body.String())
	}
	if rec := request(s, "DELETE", "/api/v1/launchers/alpha", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"hidden":true`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	picker, _ := s.MachineLaunchers(ctx, "laptop")
	if fmt.Sprint(picker) != fmt.Sprint([]proto.Launcher{{Name: "work", Source: "zshrc"}, {Name: "claude-demo", BaseURL: "https://gw2.example.com", Source: "path"},
		{Name: "mine", BaseURL: "https://gw.example.com", Model: "m", Source: "persona", Pi: true}}) {
		t.Fatalf("picker: %+v", picker)
	}
	if rec := request(s, "POST", "/api/v1/launchers/alpha/restore", ""); rec.Code != 200 || slices.Contains(s.HiddenLaunchers(ctx), "alpha") {
		t.Fatalf("%d %v", rec.Code, s.HiddenLaunchers(ctx))
	}
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.mine"})
	if rec := request(s, "DELETE", "/api/v1/launchers/mine", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Agents") {
		t.Fatalf("deleted under its category: %d %s", rec.Code, rec.Body.String())
	}
	setModel(t, s, "agent.new", assistantwire.ModelBinding{})
	if rec := request(s, "DELETE", "/api/v1/launchers/mine", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	f.mu.Lock()
	given := f.managed["server"]
	f.mu.Unlock()
	if given == nil || len(given) != 0 {
		t.Fatalf("the nodes are told it went: %+v", given)
	}
}

// Automatic selection is not a user's assignment: deleting its provider leaves the next automatic pick, while an
// explicit choice still protects the provider underneath it (#3198).
func TestAutomaticProviderDeletionDoesNotCountAsExplicitUse(t *testing.T) {
	s, _, _ := modelService(t)
	key, err := s.SealKey("synthetic-provider-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "first", Kind: "api", BaseURL: "https://api.example.com", Model: "first-model"}, KeySealed: key},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "second", Kind: "api", BaseURL: "https://api.example.com", Model: "second-model"}, KeySealed: key})
	ctx := context.Background()
	for _, id := range []string{"kb", "inbox.triage", "agent.delegate"} {
		p := purposeOf(t, s, id)
		if p.Override != (assistantwire.ModelBinding{}) || p.Effective.Provider != "launcher.first" {
			t.Fatalf("%s did not start on the automatic provider: %+v", id, p)
		}
	}
	if rec := request(s, http.MethodDelete, "/api/v1/launchers/first", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("automatic selection blocked deletion: %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{"kb", "inbox.triage", "agent.delegate"} {
		if b, err := s.ResolveModel(ctx, id); err != nil || b.Provider != "launcher.second" {
			t.Fatalf("%s did not move to the next automatic provider: %+v %v", id, b, err)
		}
	}
	setModel(t, s, "kb", assistantwire.ModelBinding{Provider: "launcher.second"})
	use := purposeOf(t, s, "kb").Name
	if rec := request(s, http.MethodDelete, "/api/v1/launchers/second", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), use) {
		t.Fatalf("an explicit provider was not protected: %d %s", rec.Code, rec.Body.String())
	}
}

// When only one provider is eligible, deleting it leaves automatic API categories with no model, so deletion is
// still refused with 409 Conflict naming the affected purposes.
func TestDeletingLastAutomaticProviderStillProtectsBuiltinPurposes(t *testing.T) {
	s, _, _ := modelService(t)
	key, err := s.SealKey("synthetic-provider-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "only", Kind: "api", BaseURL: "https://api.example.com", Model: "only-model"}, KeySealed: key})
	p := purposeOf(t, s, "kb")
	if p.Effective.Provider != "launcher.only" {
		t.Fatalf("kb did not start on the automatic provider: %+v", p)
	}
	rec := request(s, http.MethodDelete, "/api/v1/launchers/only", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), p.Name) {
		t.Fatalf("deleting the last automatic provider was not protected: %d %s", rec.Code, rec.Body.String())
	}
}

// A node's new connection gets the launchers added in Persona with their keys (main.go's devices NodeCalls), not
// the direct Responses API connections (a Messages one runs claude too, #2455).
func TestANodeThatReconnectsGetsTheManagedLaunchers(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	key, _ := s.SealKey("sk-node")
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example.com", Model: "m"}, KeySealed: key},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "api", Kind: "api", API: "responses", BaseURL: "https://api.example.com", Model: "m"}, KeySealed: key})
	if g := mustManagedForNodes(t, s, ctx); len(g) != 1 || g[0].Name != "gw" || g[0].APIKey != "sk-node" {
		t.Fatalf("given %+v", g)
	}
}

// The hub's quota plugins and launcher sections reach a managed provider's gateway through the assistant, which puts
// the key in (models.launcher_http); another name is no_launcher (the hub goes to the machines' ~/.zshrc then).
func TestLauncherHTTPSendsWithTheKey(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	var gotAgent, gotProviderHeader string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" { // #25509's catalog discovery: the provider's own headers to its own gateway
			gotAgent, gotProviderHeader = r.UserAgent(), r.Header.Get("X-Provider")
		}
		if r.Header.Get("Authorization") != "Bearer sk-gw" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"key":"sk-gw","today":3}`)
	}))
	defer gw.Close()
	key, _ := s.SealKey("sk-gw")
	headers, _ := s.SealKey("User-Agent: provider/1\nX-Provider: private")
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: gw.URL, Model: "m"}, KeySealed: key, HeadersSealed: headers})
	if out, err := s.LauncherHTTP(ctx, "gw", "", nil); err != nil || fmt.Sprint(out) != "map[base_url:"+gw.URL+" machine:]" {
		t.Fatalf("%v %v", out, err)
	}
	out, err := s.LauncherHTTP(ctx, "gw", "", &quota.Request{Method: "GET", URL: "/me", Headers: map[string]string{"Authorization": "Bearer " + quota.KeyPlaceholder}})
	resp, _ := out.(quota.Response)
	if err != nil || resp.Status != 200 || strings.Contains(resp.Body, "sk-gw") || !strings.Contains(resp.Body, quota.KeyPlaceholder) {
		t.Fatalf("%+v %v", out, err)
	}
	if gotAgent != modelhttp.UserAgent() || gotProviderHeader != "" {
		t.Fatalf("quota inherited provider headers: User-Agent %q, X-Provider %q", gotAgent, gotProviderHeader)
	}
	if _, err = s.LauncherHTTP(ctx, "gw", "", &quota.Request{URL: "/me", Headers: map[string]string{"Authorization": "Bearer " + quota.KeyPlaceholder, "User-Agent": "plugin/1"}}); err != nil || gotAgent != "plugin/1" || gotProviderHeader != "" {
		t.Fatalf("quota plugin headers: User-Agent %q, X-Provider %q, error %v", gotAgent, gotProviderHeader, err)
	}
	var re *rpc.Error
	if _, err := s.LauncherHTTP(ctx, "zshrc-one", "", nil); !errors.As(err, &re) || re.Code != assistantwire.CodeNoLauncher {
		t.Fatalf("%v", err)
	}
}

// The hub's plugins list the launchers that have a gateway (models.launchers, for gateway.launchers): names and
// addresses, never a key; one without an address of its own is left out.
func TestModelsLaunchersListsTheGatewaysWithoutKeys(t *testing.T) {
	s, _, _ := modelService(t)
	key, _ := s.SealKey("sk-listed")
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example.com/v1", Model: "m"}, KeySealed: key},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "official", Model: "m"}, KeySealed: key})
	out, ok, err := s.ModelsRequest(context.Background(), assistantwire.MethodModelsLaunchers, json.RawMessage(`{}`))
	if !ok || err != nil {
		t.Fatalf("models.launchers: %v %v", ok, err)
	}
	b, _ := json.Marshal(out)
	if string(b) != `{"launchers":[{"name":"gw","base_url":"https://gw.example.com/v1"}]}` || strings.Contains(string(b), "sk-listed") {
		t.Fatalf("%s", b)
	}
}

// A preset's models count for a send's check too: a model picked from the gateway's list is not dropped.
func TestPresetModelsCountForTheSendCheck(t *testing.T) {
	s, f, _ := modelService(t)
	f.presets = []LauncherPreset{{ID: "gw/team", Kind: "launcher", BaseURL: "https://gw.example.com", Models: []extension.ProviderModel{{ID: "gw-small"}}}}
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "gw-alias", BaseURL: "https://gw.example.com/"}}}
	f.agentModels = map[string][]proto.AgentModel{"gw-alias": {{ID: "default", Default: true}}}
	if !s.LauncherHasModel(context.Background(), "server", "gw-alias", "gw-small") {
		t.Fatal("a send with a preset model is checked against the list that offered it")
	}
	if s.LauncherHasModel(context.Background(), "server", "gw-alias", "gw-gone") {
		t.Fatal("a model in no list")
	}
}

// triageUsableOf is models.usable inbox.triage, as the hub asks it.
func triageUsableOf(t *testing.T, s *Component) bool {
	t.Helper()
	out, ok, err := s.ModelsRequest(context.Background(), assistantwire.MethodModelsUsable, json.RawMessage(`{"purpose":"inbox.triage"}`))
	if !ok || err != nil {
		t.Fatalf("models.usable: %v %v", ok, err)
	}
	return out.(assistantwire.ModelsUsableResult).Usable
}

func TestSessionLauncherTypes(t *testing.T) {
	list := SessionLaunchers([]assistantwire.ConfiguredLauncher{
		{Launcher: proto.Launcher{Name: "claude", Model: "default"}},
		{Launcher: proto.Launcher{Name: "codex"}},
		{Launcher: proto.Launcher{Name: "wrapper", Model: "configured-model"}},
	}, []assistantwire.ConfiguredLauncher{
		{Launcher: proto.Launcher{Name: "wrapper"}, AgentType: "traex"},
		{Launcher: proto.Launcher{Name: "other-wrapper"}, AgentType: "codex"},
	})
	if len(list) != 4 || list[0].AgentType != "claude" || list[1].AgentType != "codex" ||
		list[2].AgentType != "traex" || list[2].Model != "configured-model" || list[3].AgentType != "codex" {
		t.Fatalf("launchers = %+v", list)
	}
	// The old iOS launcher model ignores the optional type and retains its existing fields.
	raw, _ := json.Marshal(list)
	var legacy []proto.Launcher
	if json.Unmarshal(raw, &legacy) != nil || len(legacy) != 4 || legacy[0].Name != "claude" {
		t.Fatalf("legacy launchers = %s", raw)
	}
}

func TestUpdateManagedLauncherPreservesAgentWhenOmitted(t *testing.T) {
	s, _, _ := modelService(t)
	if w := request(s, "POST", "/api/v1/launchers", `{"name":"my-codex","kind":"launcher","agent":"codex","model":"gpt-5.4"}`); w.Code != 200 {
		t.Fatalf("create codex launcher: %d %s", w.Code, w.Body)
	}
	// An older client (such as iOS/Mac LauncherInput without an agent field) omits agent and base_url on PUT.
	if w := request(s, "PUT", "/api/v1/launchers/my-codex", `{"name":"my-codex","kind":"launcher","model":"gpt-5.5"}`); w.Code != 200 {
		t.Fatalf("update codex launcher without agent: %d %s", w.Code, w.Body)
	}
	got := s.StoredLaunchers(context.Background())
	if len(got) != 1 || got[0].Agent != "codex" || got[0].Model != "gpt-5.5" {
		t.Fatalf("expected agent=codex preserved, got %+v", got)
	}
}

func TestAskLauncherModelsAddsOnlyExactCatalogPrices(t *testing.T) {
	s, f, _ := modelService(t)
	own := &proto.ModelPrice{Input: 9, Output: 99}
	f.agentModels = map[string][]proto.AgentModel{"relay": {
		{ID: "opus", Resolved: "claude-opus-5-5"},
		// its 1M window keeps it a row of its own (two aliases of one model and window are one row, foldModels)
		{ID: "other-alias", Resolved: "claude-opus-5-5[1m]", Price: own},
		{ID: "claude-opus-5-6", Price: own},
		{ID: "private-model", Price: &proto.ModelPrice{Input: 4}},
	}}
	res, err := s.AskLauncherModels(context.Background(), "server", "relay", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Models) != 4 || res.Models[0].Price == nil || res.Models[0].Price.Input != 4 || res.Models[0].Price.Output != 20 {
		t.Fatalf("exact model price: %+v", res.Models)
	}
	if got := res.Models[1].Price; got == own || got == nil || got.Input != 4 || got.Output != 20 {
		t.Fatalf("an external price survived or replaced the exact reference price: %+v", res.Models)
	}
	if res.Models[2].Price != nil || res.Models[3].Price != nil {
		t.Fatalf("an inherited or unknown model kept or gained a non-catalog price: %+v", res.Models)
	}
}

// A managed provider's own models are listed after Claude Code's /model entries (which already resolve to some of them)
// and count for a send's check: one picked in "New Agent" is not dropped.
func TestProviderModelsListedAndCountForTheSendCheck(t *testing.T) {
	s, f, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{DisplayName: "Relay", ManagedLauncher: proto.ManagedLauncher{Name: "relay", Model: "gw/a",
		Models: []proto.ProviderModel{{ID: "gw/a"}, {ID: "gw/b", Name: "Model B", Efforts: []string{"low", "high"}}, {ID: ""}, {ID: "gw/c"}, {ID: "gw/b"}}}})
	f.agentModels = map[string][]proto.AgentModel{"relay": {{ID: "default", Default: true, Resolved: "gw/a"}, {ID: "opus", Resolved: "gw/a"}}}
	res, err := s.AskLauncherModels(context.Background(), "server", "relay", false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range res.Models {
		ids = append(ids, m.ID)
	}
	if fmt.Sprint(ids) != "[default opus gw/b gw/c]" {
		t.Fatal(ids)
	}
	if b := res.Models[2]; b.Name != "Model B" || b.Description != "Relay" || fmt.Sprint(b.Efforts) != "[low high]" || res.Models[3].Name != "gw/c" {
		t.Fatalf("%+v", res.Models[2:])
	}
	if !s.LauncherHasModel(context.Background(), "server", "relay", "gw/c") {
		t.Fatal("a send with the provider's model is checked against the list that offered it")
	}
	if s.LauncherHasModel(context.Background(), "server", "relay", "gw/gone") {
		t.Fatal("a model in no list")
	}
}

func TestTriageDefaultEffortIsOffAndHonoursMessagesAPI(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()

	b, err := s.ResolveModel(ctx, "inbox.triage")
	if err != nil {
		t.Fatal(err)
	}
	if b.Effort != "off" {
		t.Fatalf("expected triage default effort off, got %q", b.Effort)
	}

	key, err := s.SealKey("test-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s,
		StoredLauncher{
			ManagedLauncher: proto.ManagedLauncher{Name: "anthropic", Kind: "api", API: "messages", BaseURL: "https://api.anthropic.com", Model: "claude-haiku-5-5"},
			KeySealed:       key,
		},
		StoredLauncher{
			ManagedLauncher: proto.ManagedLauncher{Name: "other", Kind: "api", API: "messages", BaseURL: "https://api.example.com", Model: "claude-haiku-5-5"},
			KeySealed:       key,
		})

	p := purposeOf(t, s, "inbox.triage")
	if !slices.Contains(p.Fields, "effort") {
		t.Fatalf("expected Fields to include effort, got %v", p.Fields)
	}

	r := modelRequest(s, http.MethodPatch, "inbox.triage", fmt.Sprintf(`{"revision":%d,"provider":"launcher.other"}`, p.Revision))
	if r.Code != http.StatusOK {
		t.Fatalf("select Messages provider: %d %s", r.Code, r.Body.String())
	}
	b, err = s.ResolveModel(ctx, "inbox.triage")
	if err != nil || b.Provider != "launcher.other" || b.Effort != "off" {
		t.Fatalf("provider-only selection must keep triage's default off: %+v, %v", b, err)
	}
	cfg, err := s.ApiConfig(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReasoningEffort != "off" {
		t.Fatalf("expected apiConfig ReasoningEffort to be off, got %q", cfg.ReasoningEffort)
	}

	p = purposeOf(t, s, "inbox.triage")
	r = modelRequest(s, http.MethodPatch, "inbox.triage", fmt.Sprintf(`{"revision":%d,"effort":"low"}`, p.Revision))
	if r.Code != http.StatusOK {
		t.Fatalf("save Messages effort: %d %s", r.Code, r.Body.String())
	}
	b, err = s.ResolveModel(ctx, "inbox.triage")
	if err != nil || b.Effort != "low" {
		t.Fatalf("explicit Messages effort was not preserved: %+v, %v", b, err)
	}
}
