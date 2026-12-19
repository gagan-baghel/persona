//go:build !assistant_shard || assistant_models

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestTraexIsOfferedForTerminalAgentsAndInboxExecution(t *testing.T) {
	s, f, _ := modelService(t)
	f.inbox = newFakeInbox()
	f.inbox.cfg.Agent.Enabled = true
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "traex", Agent: "traex", Source: "zshrc"}}}
	f.agentModels = map[string][]proto.AgentModel{"traex": {{ID: "example-fast", Name: "Example Fast", Efforts: []string{"xhigh"}}}}

	if p := purposeOf(t, s, "agent.new"); !slices.Contains(p.ProviderIDs, "launcher.traex") {
		t.Fatalf("terminal provider missing: %+v", p)
	}
	if p := purposeOf(t, s, models.PurposeAgent); !slices.Contains(p.ProviderIDs, "launcher.traex") {
		t.Fatalf("TRAE CLI missing for Inbox execution: %+v", p)
	}
	w := request(s, http.MethodGet, "/api/v1/model-config/providers/launcher.traex/models", "")
	var catalog proto.LauncherModels
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || catalog.Agent != "traex" ||
		len(catalog.Models) != 1 || catalog.Models[0].ID != "example-fast" || !slices.Equal(catalog.Models[0].Efforts, []string{"xhigh"}) {
		t.Fatalf("provider catalog: %d %s", w.Code, w.Body.String())
	}
	body := `{"revision":0,"provider":"launcher.traex","model":"example-fast","effort":"xhigh"}`
	if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusOK {
		t.Fatalf("Inbox write: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "agent.new", body); w.Code != http.StatusOK {
		t.Fatalf("terminal write: %d %s", w.Code, w.Body.String())
	}
	if p := purposeOf(t, s, "agent.new"); p.Effective.Model != "example-fast" || p.Effective.Effort != "xhigh" {
		t.Fatalf("terminal configuration did not keep picker values: %+v", p.Effective)
	}
	params, err := s.AgentStartParams(context.Background(), AgentStartParams{MachineID: "server"})
	if err != nil || params["launcher"] != "traex" || params["model"] != "example-fast" || params["effort"] != "xhigh" {
		t.Fatalf("saved terminal configuration did not reach session.start: %+v, %v", params, err)
	}
	if p := purposeOf(t, s, models.PurposeAgent); p.Effective.Model != "example-fast" || p.Effective.Effort != "xhigh" {
		t.Fatalf("Inbox configuration did not keep picker values: %+v", p)
	}
	for _, unsupported := range []string{proto.ModePlan, "unknown"} {
		body := fmt.Sprintf(`{"revision":1,"permission_mode":%q}`, unsupported)
		if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusBadRequest {
			t.Fatalf("Inbox %s write: %d %s", unsupported, w.Code, w.Body.String())
		}
	}
	for revision, mode := range []string{proto.ModeDefault, "acceptEdits", "auto", proto.ModeBypass} {
		body := fmt.Sprintf(`{"revision":%d,"permission_mode":%q}`, revision+1, mode)
		if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusOK {
			t.Fatalf("Inbox %s write: %d %s", mode, w.Code, w.Body.String())
		}
		if got := purposeOf(t, s, models.PurposeAgent).Effective.PermissionMode; got != mode {
			t.Fatalf("Inbox mode = %q, want %q", got, mode)
		}
	}
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":1,"permission_mode":"default"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("terminal TRAE permission write: %d %s", w.Code, w.Body.String())
	}
	it := &InboxItem{ID: "event-traex", Title: "Fixture", Agent: &InboxAgent{State: AgentRunning, ProcessingTurn: "traex-model"}}
	s.inbox.mu.Lock()
	s.inbox.items = map[string]*InboxItem{it.ID: it}
	s.inbox.mu.Unlock()
	before := len(f.sends)
	if _, _, err := s.startInboxAgent(context.Background(), InboxAgentConfig{Enabled: true}, it, "TRAE Inbox fixture"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.sends) <= before {
		f.mu.Unlock()
		t.Fatal("Inbox dispatch did not reach the node")
	}
	params = f.sends[before]
	f.mu.Unlock()
	for key, want := range map[string]any{"launcher": "traex", "model": "example-fast", "effort": "xhigh", "origin": OriginInbox, "origin_known": true, "inbox_permission_mode": proto.ModeBypass} {
		if params[key] != want {
			t.Errorf("assistant.send %s = %#v, want %#v", key, params[key], want)
		}
	}
}

func TestInboxReplyKeepsSessionLauncherAndModel(t *testing.T) {
	s, f, _ := modelService(t)
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "traex", Agent: "traex", Source: "zshrc"}}}
	f.agentModels = map[string][]proto.AgentModel{"traex": {{ID: "example-fast"}}}
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy"})
	const sid = "inbox-chat"
	f.setSessions("server", proto.Session{SessionID: sid, Assistant: true, Launcher: "traex", Agent: "traex", Model: "example-fast", Effort: "xhigh"})
	s.originSet(t.Context(), "server", sid, OriginInbox, "", "")
	params, err := s.sendParams(t.Context(), SendParams{MachineID: "server", SessionID: sid, Params: map[string]any{"text": "Continue"}})
	if err != nil || params["launcher"] != "traex" || params["model"] != "example-fast" || params["origin"] != OriginInbox {
		t.Fatalf("Inbox reply: %v, %v", params, err)
	}
}

// The AI twin's opt-in override (#4232), checked through the twin's own start (startInboxAgent) and the parameters the
// node is started with, not only through resolution.
func TestInboxAgentModelOverrideAndReset(t *testing.T) {
	s, f, st := modelService(t)
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "claude", Source: "builtin"}}
	f.mu.Unlock()
	f.inbox = newFakeInbox()
	f.inbox.cfg.Agent.Enabled = true
	ctx := context.Background()
	inherited := ModelBinding{Provider: "launcher.claude", Model: "agents-default", Effort: "medium"}
	setModel(t, s, "agent.new", inherited)
	// What the twin had before category-only settings: still there, never read or copied.
	legacy := models.ModelRecord{Revision: 42, Binding: ModelBinding{Provider: "launcher.retired", Model: "retired", Effort: "low"}}
	if err := st.PutSetting(ctx, models.ModelKey(models.PurposeAgent), legacy); err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "twin-fast", Model: "provider-default"}})
	// Lark /agent set apart: the twin neither follows nor changes it.
	lark := ModelBinding{Provider: "launcher.claude", Model: "lark-selected", Effort: "high"}
	setModel(t, s, models.PurposeLarkAgent, lark)

	assertState := func(want ModelBinding, revision int64, overridden bool) {
		t.Helper()
		p := purposeOf(t, s, models.PurposeAgent)
		if p.Effective != want || p.Revision != revision || p.CategoryID != "agent.new" || p.Parent != "agent.new" ||
			!slices.Equal(p.Fields, []string{"provider", "model", "effort", "permission_mode"}) {
			t.Fatalf("purpose: %+v; want binding %+v at revision %d", p, want, revision)
		}
		if overridden {
			if p.Override != want || p.InheritedFrom != "" {
				t.Fatalf("independent binding not exposed: %+v", p)
			}
		} else if p.Override != (ModelBinding{}) || p.InheritedFrom == "" {
			t.Fatalf("inheritance not exposed: %+v", p)
		}
		it := &InboxItem{ID: "event", Title: "Message", Agent: &InboxAgent{State: AgentRunning, ProcessingTurn: "model-override"}}
		s.inbox.mu.Lock()
		s.inbox.items = map[string]*InboxItem{it.ID: it}
		s.inbox.mu.Unlock()
		before := len(f.sends)
		machine, session, err := s.startInboxAgent(ctx, InboxAgentConfig{Enabled: true}, it, "Model configuration test only")
		if err != nil || machine == "" || session == "" {
			t.Fatalf("twin start: %s/%s %v", machine, session, err)
		}
		f.mu.Lock()
		if len(f.sends) == before {
			f.mu.Unlock()
			t.Fatal("the twin's start reached no node")
		}
		send := f.sends[len(f.sends)-1]
		f.mu.Unlock()
		if send["launcher"] != want.Provider[len("launcher."):] || send["model"] != want.Model || send["effort"] != want.Effort || send["model_fingerprint"] == "" {
			t.Fatalf("node startup: %+v; want %+v", send, want)
		}
		t.Logf("node startup launcher=%s model=%s effort=%s revision=%d", send["launcher"], send["model"], send["effort"], revision)
		var untouched models.ModelRecord
		if _, err := st.Setting(ctx, models.ModelKey(models.PurposeAgent), &untouched); err != nil || !reflect.DeepEqual(untouched, legacy) {
			t.Fatalf("dormant record changed: %+v %v", untouched, err)
		}
		if b, err := s.models().ResolveModel(ctx, models.PurposeLarkAgent); err != nil || b != lark {
			t.Fatalf("Lark /agent changed: %+v %v", b, err)
		}
		if b, err := s.models().ResolveModel(ctx, "agent.new"); err != nil || b != inherited {
			t.Fatalf("Agents changed: %+v %v", b, err)
		}
	}

	t.Run("no override ignores dormant record", func(t *testing.T) { assertState(inherited, 0, false) })
	custom := ModelBinding{Provider: "launcher.twin-fast", Model: "twin-selected", Effort: "low"}
	keys := settingsSnapshot(st)
	w := modelRequest(s, http.MethodPut, models.PurposeAgent, `{"revision":0,"provider":"launcher.twin-fast","model":"twin-selected","effort":"low"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	// A save writes the twin's own record and nothing else: not Agents, Lark /agent or the Inbox's settings.
	if changed := changedSettings(keys, settingsSnapshot(st)); !slices.Equal(changed, []string{"model_config.overrides.v1.inbox.agent"}) {
		t.Fatalf("save wrote %v", changed)
	}
	t.Run("explicit override reaches node", func(t *testing.T) { assertState(custom, 1, true) })
	// A sparse update keeps the provider and model; both verbs share optimistic locking.
	w = modelRequest(s, http.MethodPatch, models.PurposeAgent, `{"revision":1,"effort":"high"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("sparse update: %d %s", w.Code, w.Body.String())
	}
	custom.Effort = "high"
	assertState(custom, 2, true)
	// Agents changing underneath leaves a saved override as it is.
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude", Model: "agents-meanwhile"})
	if p := purposeOf(t, s, models.PurposeAgent); p.Effective != custom {
		t.Fatalf("Agents' change reached the override: %+v", p)
	}
	setModel(t, s, "agent.new", inherited)
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		w = modelRequest(s, method, models.PurposeAgent, `{"revision":0,"model":"stale"}`)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s stale write: %d %s", method, w.Code, w.Body.String())
		}
	}
	w = modelRequest(s, http.MethodPut, models.PurposeAgent, `{"revision":2,"provider":null,"model":null,"effort":null}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body.String())
	}
	t.Run("reset follows Agents again", func(t *testing.T) { assertState(inherited, 3, false) })
	inherited.Model = "agents-changed"
	setModel(t, s, "agent.new", inherited)
	assertState(inherited, 3, false)
	// The reset survives a manager restart, without restoring the retired namespace.
	s2 := newServiceOn(t, f, st)
	p := purposeOf(t, s2, models.PurposeAgent)
	if p.Revision != 3 || p.Override != (ModelBinding{}) || p.Effective != inherited {
		t.Fatalf("restart: %+v", p)
	}
}

// settingsSnapshot is a copy of what st holds, key by key.
func settingsSnapshot(st *downStore) map[string][]byte {
	vals := st.memStore.RawPrefix("")
	out := make(map[string][]byte, len(vals))
	for k, v := range vals {
		out[k] = bytes.Clone(v)
	}
	return out
}

// changedSettings are the keys added, removed or changed from before to after, sorted.
func changedSettings(before, after map[string][]byte) []string {
	changed := []string{}
	for k, v := range after {
		if old, ok := before[k]; !ok || !bytes.Equal(old, v) {
			changed = append(changed, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	return slices.Compact(changed)
}

func TestInboxAgentModelConfigCompatibilityAndInheritance(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	l := s.models().RequestCtxLang(ctx)
	f.mu.Lock()
	f.hello.Models.AI.API = "messages"
	f.hello.Models.AI.BaseURL = "https://api.example.invalid"
	f.hello.Models.AI.Model = "legacy-model"
	f.devices = []Device{
		{ID: "server", Name: "server", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "m2", Name: "m2", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.sessions["m2"] = nil
	f.hello.Assistant.Machines = []string{"server", "m2"}
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
			{Name: "traex", Source: "zshrc", Agent: "traex"},
			{Name: "omp", Source: "zshrc", Agent: "omp"},
			{Name: "pi", Source: "zshrc", Agent: "pi"},
			{Name: "cursor", Source: "zshrc", Agent: "cursor"},
			{Name: "codex-app", Source: proto.SourceCodexApp, Agent: "codex"},
			{Name: "claude-desktop", Source: proto.SourceClaudeDesktop, Agent: "claude"},
			{Name: "agy", Source: "agy", Agent: "agy", DisplayName: "Antigravity", Assistant: true, BuiltinCompanion: true, InboxPolicy: false},
			{Name: "agy-ext", Source: "agy-ext", Agent: "agy", DisplayName: "External AGY", Assistant: true, BuiltinCompanion: false, InboxPolicy: true},
			{Name: "grok", Source: "paseo", Agent: "paseo", DisplayName: "Grok", Assistant: true},
		},
		"m2": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "agy", Source: "agy", Agent: "agy", DisplayName: "Antigravity", Assistant: true, BuiltinCompanion: true, InboxPolicy: false},
		},
	}
	f.mu.Unlock()
	putLaunchers(t, s,
		apiProvider(t, s, "msgs", "messages"),
		apiProvider(t, s, "resp", "responses"),
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "agy-gw", Agent: "agy", BaseURL: "https://gw.example.invalid", Model: "m1"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "omp-gw", Agent: "omp", BaseURL: "https://gw.example.invalid", Model: "m1"}},
	)

	p := purposeOf(t, s, models.PurposeAgent)
	for _, want := range []string{"launcher.claude", "launcher.codex", "launcher.traex", "launcher.msgs"} {
		if !slices.Contains(p.ProviderIDs, want) {
			t.Fatalf("inbox.agent missing compatible provider %s: %v", want, p.ProviderIDs)
		}
	}
	for _, forbid := range []string{"launcher.omp", "launcher.pi", "launcher.cursor", "launcher.codex-app", "launcher.claude-desktop", "launcher.agy", "launcher.agy-ext", "launcher.agy-gw", "launcher.omp-gw", "launcher.resp", "legacy.ai"} {
		if slices.Contains(p.ProviderIDs, forbid) {
			t.Fatalf("inbox.agent offered incompatible provider %s: %v", forbid, p.ProviderIDs)
		}
	}

	wantErr := i18n.T(l, "assistant-models.err_inbox_agent_launcher")
	// Direct save with empty model must reject every incompatible provider with localized 400.
	for _, bad := range []string{"launcher.omp", "launcher.pi", "launcher.cursor", "launcher.agy", "launcher.agy-ext", "launcher.agy-gw", "launcher.omp-gw", "launcher.grok", "launcher.resp", "legacy.ai"} {
		w := modelRequest(s, http.MethodPatch, models.PurposeAgent, fmt.Sprintf(`{"revision":0,"provider":%q}`, bad))
		if w.Code != http.StatusBadRequest || errorOf(t, w.Body.Bytes()) != wantErr {
			t.Fatalf("save %s on inbox.agent = %d %s; want 400 %q", bad, w.Code, w.Body.String(), wantErr)
		}
	}

	// Online modelCheck must also reject a wrapper whose probed agent is incompatible with inbox.agent.
	f.mu.Lock()
	f.zshrc["server"] = append(f.zshrc["server"], proto.Launcher{Name: "mystery-wrap", Source: "zshrc"})
	f.mu.Unlock()
	s.models().InvalidateLauncherListCache("server")
	s.models().ZshrcLaunchers(ctx, true)
	for _, probedAgent := range []string{"omp", "pi", "agy"} {
		var gotPurpose string
		f.answerNode(assistantwire.DeviceLaunchersModelCheck, func(_ string, raw json.RawMessage) (any, error) {
			var p map[string]any
			_ = json.Unmarshal(raw, &p)
			gotPurpose, _ = p["purpose"].(string)
			return map[string]any{"agent": probedAgent}, nil
		})
		w := modelRequest(s, http.MethodPatch, models.PurposeAgent, `{"revision":0,"provider":"launcher.mystery-wrap","model":"m1"}`)
		if w.Code != http.StatusBadRequest || errorOf(t, w.Body.Bytes()) != wantErr {
			t.Fatalf("modelCheck agent=%s on inbox.agent = %d %s; want 400 %q", probedAgent, w.Code, w.Body.String(), wantErr)
		}
		if gotPurpose != "assistant" {
			t.Fatalf("modelCheck on inbox.agent sent purpose=%q, want %q", gotPurpose, "assistant")
		}
	}
	f.answerNode(assistantwire.DeviceLaunchersModelCheck, nil)

	// Inheriting an incompatible launcher from agent.new preserves transparency and surfaces a clear status (never "未验证"),
	// and startOn fails fast with CodeLauncherIncompatible before reaching the node.
	for _, tc := range []struct {
		provider string
		label    string
	}{
		{"launcher.omp", "omp"},
		{"launcher.agy", "Antigravity"},
		{"launcher.grok", "Grok"},
	} {
		setModel(t, s, "agent.new", ModelBinding{Provider: tc.provider})
		got := purposeOf(t, s, models.PurposeAgent)
		wantStatus := models.Mc(l, "status_inbox_agent_incompatible", i18n.Args{"launcher": tc.label})
		if got.Effective.Provider != tc.provider || got.Status != wantStatus || got.Status == models.ModelUnverified || !got.ProviderIncompatible {
			t.Fatalf("inherited %s: effective=%+v status=%q incompatible=%v, want %q / true", tc.provider, got.Effective, got.Status, got.ProviderIncompatible, wantStatus)
		}
		before := len(f.sends)
		_, err := s.startOn(ctx, "server", StartParams{Text: "handle inbox", Purpose: models.PurposeAgent, Origin: OriginInbox}, false)
		var re *rpc.Error
		if !errors.Is(err, models.ErrInboxLauncherIncompatible) || !errors.As(err, &re) || re.Code != proto.CodeLauncherIncompatible {
			t.Fatalf("startOn inbox with %s returned %v, want CodeLauncherIncompatible", tc.provider, err)
		}
		if len(f.sends) != before {
			t.Fatalf("incompatible inbox start with %s sent RPC to node", tc.provider)
		}
	}

	// Once server's verified built-in agy advertises InboxPolicy=true, both agy and managed agy-gw unlock automatically on server
	// while remaining excluded on m2 (where InboxPolicy is still false).
	f.mu.Lock()
	for i := range f.zshrc["server"] {
		if f.zshrc["server"][i].Name == "agy" {
			f.zshrc["server"][i].InboxPolicy = true
		}
	}
	f.mu.Unlock()
	s.models().InvalidateLauncherListCache("server")
	s.models().ZshrcLaunchers(ctx, true)
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.agy"})
	unlocked := purposeOf(t, s, models.PurposeAgent)
	for _, id := range []string{"launcher.agy", "launcher.agy-gw"} {
		if !slices.Contains(unlocked.ProviderIDs, id) {
			t.Fatalf("verified built-in agy with InboxPolicy missing %s: %v", id, unlocked.ProviderIDs)
		}
	}
	if slices.Contains(unlocked.ProviderIDs, "launcher.agy-ext") {
		t.Fatalf("external agy without BuiltinCompanion must stay excluded: %v", unlocked.ProviderIDs)
	}
	if unlocked.Status != models.ModelUnverified || unlocked.ProviderIncompatible {
		t.Fatalf("unlocked inbox.agent status = %q incompatible=%v, want %q / false", unlocked.Status, unlocked.ProviderIncompatible, models.ModelUnverified)
	}
	if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, `{"revision":0,"provider":"launcher.agy"}`); w.Code != http.StatusOK {
		t.Fatalf("save verified built-in agy on inbox.agent: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, `{"revision":1,"provider":"launcher.agy-gw"}`); w.Code != http.StatusOK {
		t.Fatalf("save managed agy-gw with InboxPolicy companion on inbox.agent: %d %s", w.Code, w.Body.String())
	}
	// Switching inbox machine to m2 (no InboxPolicy) excludes both agy and managed agy-gw again.
	f.mu.Lock()
	f.hello.Models.InboxAgentMachine = "m2"
	f.mu.Unlock()
	onM2 := purposeOf(t, s, models.PurposeAgent)
	if slices.Contains(onM2.ProviderIDs, "launcher.agy") || slices.Contains(onM2.ProviderIDs, "launcher.agy-gw") {
		t.Fatalf("m2 without InboxPolicy offered agy: %v", onM2.ProviderIDs)
	}
	if onM2.Status == models.ModelUnverified || !onM2.ProviderIncompatible {
		t.Fatalf("m2 without InboxPolicy did not flag incompatibility: %+v", onM2)
	}
}

func TestInboxAgentAgyPermissionModeGuard(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	f.inbox = newFakeInbox()
	f.inbox.cfg.Agent.Enabled = true
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "agy", Source: "agy", Agent: "agy", DisplayName: "Antigravity", Assistant: true, BuiltinCompanion: true, InboxPolicy: true},
		},
	}
	f.mu.Unlock()
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "agy-gw", Agent: "agy", BaseURL: "https://gw.example.invalid", Model: "m1"}})
	s.models().InvalidateLauncherListCache("server")
	s.models().ZshrcLaunchers(ctx, true)

	// Select verified built-in agy for inbox.agent.
	if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, `{"revision":0,"provider":"launcher.agy"}`); w.Code != http.StatusOK {
		t.Fatalf("save agy on inbox.agent: %d %s", w.Code, w.Body.String())
	}

	// Plan and auto MUST be rejected (400) for inbox.agent + agy.
	for _, forbidden := range []string{proto.ModePlan, "auto"} {
		body := fmt.Sprintf(`{"revision":1,"permission_mode":%q}`, forbidden)
		if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusBadRequest {
			t.Fatalf("save agy inbox.agent permission_mode=%q = %d %s, want 400", forbidden, w.Code, w.Body.String())
		}
	}

	// Default, acceptEdits, and bypassPermissions MUST be accepted.
	rev := 1
	for _, allowed := range []string{proto.ModeDefault, "acceptEdits", proto.ModeBypass} {
		body := fmt.Sprintf(`{"revision":%d,"permission_mode":%q}`, rev, allowed)
		if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusOK {
			t.Fatalf("save agy inbox.agent permission_mode=%q = %d %s, want 200", allowed, w.Code, w.Body.String())
		}
		rev++
		if got := purposeOf(t, s, models.PurposeAgent).Effective.PermissionMode; got != allowed {
			t.Fatalf("effective permission_mode = %q, want %q", got, allowed)
		}
	}

	// Managed agy-gw must also reject auto and plan.
	if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, fmt.Sprintf(`{"revision":%d,"provider":"launcher.agy-gw"}`, rev)); w.Code != http.StatusOK {
		t.Fatalf("save managed agy-gw on inbox.agent: %d %s", w.Code, w.Body.String())
	}
	rev++
	for _, forbidden := range []string{proto.ModePlan, "auto"} {
		body := fmt.Sprintf(`{"revision":%d,"permission_mode":%q}`, rev, forbidden)
		if w := modelRequest(s, http.MethodPatch, models.PurposeAgent, body); w.Code != http.StatusBadRequest {
			t.Fatalf("save managed agy-gw inbox.agent permission_mode=%q = %d %s, want 400", forbidden, w.Code, w.Body.String())
		}
	}

	// Even if a pre-existing stored inbox.agent record contains PermissionMode="auto", inboxPermissionMode and
	// startInboxAgent normalize it to "default" for agy and managed agy-gw.
	if err := st.PutSetting(ctx, models.ModelRecordKey(models.PurposeAgent), models.ModelRecord{
		Revision: int64(rev),
		Binding:  ModelBinding{Provider: "launcher.agy", PermissionMode: "auto"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, used := range []string{"agy", "agy-gw"} {
		gotMode, err := s.inboxPermissionMode(ctx, "server", used)
		if err != nil || gotMode != proto.ModeDefault {
			t.Fatalf("inboxPermissionMode(%q) with stored auto = (%q, %v), want (default, nil)", used, gotMode, err)
		}
	}
	it := &InboxItem{ID: "event-agy-auto", Title: "Fixture", Agent: &InboxAgent{State: AgentRunning, ProcessingTurn: "agy-auto"}}
	s.inbox.mu.Lock()
	s.inbox.items = map[string]*InboxItem{it.ID: it}
	s.inbox.mu.Unlock()
	before := len(f.sends)
	if _, _, err := s.startInboxAgent(ctx, InboxAgentConfig{Enabled: true}, it, "AGY auto clamp fixture"); err != nil {
		t.Fatalf("startInboxAgent failed: %v", err)
	}
	f.mu.Lock()
	params := f.sends[before]
	f.mu.Unlock()
	if params["launcher"] != "agy" || params["inbox_permission_mode"] != proto.ModeDefault || params["permission_mode"] != proto.ModeDefault {
		t.Fatalf("startInboxAgent sent unexpected params: %+v", params)
	}
}

func TestWorkSendWaitAllowsAgyColdStartWindow(t *testing.T) {
	s, f, _ := modelService(t)
	f.sessions["server"] = []proto.Session{
		{SessionID: "agy-11111111-2222-3333-4444-555555555555", Agent: "agy", Status: proto.StatusIdle},
		{SessionID: "claude-1111", Agent: "claude", Status: proto.StatusIdle},
	}
	if got := s.workSendWait("server", "agy-11111111-2222-3333-4444-555555555555"); got != 2*time.Minute {
		t.Fatalf("workSendWait(listed agy) = %s, want 2m", got)
	}
	if got := s.workSendWait("server", "agy-unlisted-session"); got != 2*time.Minute {
		t.Fatalf("workSendWait(unlisted agy prefix) = %s, want 2m", got)
	}
	if got := s.workSendWait("server", "claude-1111"); got != 30*time.Second {
		t.Fatalf("workSendWait(claude) = %s, want 30s", got)
	}
}
