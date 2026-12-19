package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLarkAgentModelValidationAndProviderUse(t *testing.T) {
	s, _, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "lark-custom"}})
	for _, body := range []string{
		`{"provider":"launcher.lark-custom"}`,
		`{"revision":0,"provider":"launcher.missing"}`,
		`{"revision":0,"effort":"unsupported"}`,
		`{"revision":0,"effort":"off"}`,
		`{"revision":0,"effort":"none"}`,
	} {
		if w := modelRequest(s, http.MethodPut, PurposeLarkAgent, body); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "lark-custom"}}, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex-custom"}})
	if w := modelRequest(s, http.MethodPut, PurposeLarkAgent, `{"revision":0,"provider":"launcher.codex-custom","model":"selected","effort":"high"}`); w.Code != http.StatusOK {
		t.Fatalf("Codex effort rejected: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPut, PurposeLarkAgent, `{"revision":1,"provider":"launcher.lark-custom","model":"selected"}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	uses, err := s.ProviderModelUses(context.Background(), "launcher.lark-custom")
	if err != nil || len(uses) != 1 {
		t.Fatalf("override provider not protected: %v %v", uses, err)
	}
	if w := request(s, http.MethodDelete, "/api/v1/launchers/lark-custom", ""); w.Code == http.StatusOK {
		t.Fatalf("provider in use deleted: %s", w.Body.String())
	}
	for _, id := range []string{"inbox.judge", "translate", "schedule"} {
		p := purposeOf(t, s, id)
		w := modelRequest(s, http.MethodPut, id, fmt.Sprintf(`{"revision":%d,"model":"other"}`, p.Revision))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s became writable: %d %s", id, w.Code, w.Body.String())
		}
	}
}

func TestLarkAgentModelConfigCompatibilityAndInheritance(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	l := s.RequestCtxLang(ctx)
	f.mu.Lock()
	f.hello.Models.AI.API = "messages"
	f.hello.Models.AI.BaseURL = "https://api.example.invalid"
	f.hello.Models.AI.Model = "legacy-model"
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
			{Name: "traex", Source: "zshrc", Agent: "traex"},
			{Name: "pi", Source: "zshrc", Agent: "pi"},
			{Name: "cursor", Source: "zshrc", Agent: "cursor"},
			{Name: "omp", Source: "zshrc", Agent: "omp"},
			{Name: "codex-app", Source: proto.SourceCodexApp, Agent: "codex"},
			{Name: "claude-desktop", Source: proto.SourceClaudeDesktop, Agent: "claude"},
			{Name: "agy-shell", Source: "zshrc", Agent: "agy", DisplayName: "Plain AGY"},
			{Name: "agy", Source: "agy", Agent: "agy", DisplayName: "Antigravity", Assistant: true},
		},
	}
	f.mu.Unlock()
	putLaunchers(t, s, apiProviderL1(t, s, "msgs", "messages"), apiProviderL1(t, s, "resp", "responses"))

	p := purposeOf(t, s, PurposeLarkAgent)
	for _, want := range []string{"launcher.claude", "launcher.codex", "launcher.msgs", "launcher.agy"} {
		if !slices.Contains(p.ProviderIDs, want) {
			t.Fatalf("lark.agent missing compatible provider %s: %v", want, p.ProviderIDs)
		}
	}
	for _, forbid := range []string{"launcher.traex", "launcher.pi", "launcher.cursor", "launcher.omp", "launcher.codex-app", "launcher.claude-desktop", "launcher.agy-shell", "launcher.resp", "legacy.ai"} {
		if slices.Contains(p.ProviderIDs, forbid) {
			t.Fatalf("lark.agent offered incompatible provider %s: %v", forbid, p.ProviderIDs)
		}
	}

	wantErr := i18n.T(l, "assistant-models.err_lark_agent_launcher")
	// Direct saves without a model must reject traex, pi, cursor, plain agy, omp, and non-Messages APIs.
	for _, bad := range []string{"launcher.traex", "launcher.pi", "launcher.cursor", "launcher.omp", "launcher.agy-shell", "launcher.resp", "legacy.ai"} {
		w := modelRequest(s, http.MethodPatch, PurposeLarkAgent, fmt.Sprintf(`{"revision":0,"provider":%q}`, bad))
		if w.Code != http.StatusBadRequest || errorOfL1(t, w.Body.Bytes()) != wantErr {
			t.Fatalf("save %s on lark.agent = %d %s; want 400 %q", bad, w.Code, w.Body.String(), wantErr)
		}
	}

	// Online modelCheck must also reject a wrapper whose probed agent is traex.
	f.mu.Lock()
	f.zshrc["server"] = append(f.zshrc["server"], proto.Launcher{Name: "mystery-wrap", Source: "zshrc"})
	f.mu.Unlock()
	s.InvalidateLauncherListCache("server")
	s.ZshrcLaunchers(ctx, true)
	f.answerNode(assistantwire.DeviceLaunchersModelCheck, func(string, json.RawMessage) (any, error) {
		return map[string]any{"agent": "traex"}, nil
	})
	if w := modelRequest(s, http.MethodPatch, PurposeLarkAgent, `{"revision":0,"provider":"launcher.mystery-wrap","model":"m1"}`); w.Code != http.StatusBadRequest || errorOfL1(t, w.Body.Bytes()) != wantErr {
		t.Fatalf("modelCheck traex on lark.agent = %d %s; want 400 %q", w.Code, w.Body.String(), wantErr)
	}
	f.answerNode(assistantwire.DeviceLaunchersModelCheck, nil)

	// Inheriting traex or pi from the conversation defaults surfaces clear incompatibility status (never "未验证").
	for _, tc := range []struct {
		provider string
		label    string
	}{
		{"launcher.traex", "traex"},
		{"launcher.pi", "pi"},
	} {
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: tc.provider})
		got := purposeOf(t, s, PurposeLarkAgent)
		wantStatus := Mc(l, "status_lark_agent_incompatible", i18n.Args{"launcher": tc.label})
		if got.Effective.Provider != tc.provider || got.Status != wantStatus || got.Status == ModelUnverified || !got.ProviderIncompatible {
			t.Fatalf("inherited %s on lark.agent: effective=%+v status=%q incompatible=%v, want %q / true", tc.provider, got.Effective, got.Status, got.ProviderIncompatible, wantStatus)
		}
	}
	// Companion agy (Assistant=true) is compatible with lark.agent and clears the status.
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.agy"})
	if got := purposeOf(t, s, PurposeLarkAgent); got.Status != ModelUnverified || got.ProviderIncompatible {
		t.Fatalf("lark.agent inheriting companion agy status = %q incompatible=%v, want %q / false", got.Status, got.ProviderIncompatible, ModelUnverified)
	}
}
