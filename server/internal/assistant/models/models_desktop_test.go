package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// chooseDesktopForAgents saves Agents on the desktop app's launcher as Settings does.
func chooseDesktopForAgents(t *testing.T, s *Component, extra string) *http.Response {
	t.Helper()
	p := purposeOf(t, s, "agent.new")
	r := modelRequest(s, "PATCH", "agent.new", fmt.Sprintf(`{"revision":%d,"provider":"launcher.claude-desktop"%s}`, p.Revision, extra))
	return r.Result()
}

// Settings › Model configuration offers the desktop app to Agents only, named for people and with the computers that
// have it, and Agents saved on it runs on it. The Codex App is not offered anywhere; nor are the main chat, the API
// uses, and the Inbox AI twin's and Lark /agent's own choices.
func TestDesktopAppIsAgentsProviderOnly(t *testing.T) {
	s, f := desktopHubM7(t)
	l := s.RequestCtxLang(context.Background())
	agents := purposeOf(t, s, "agent.new")
	if !slices.Contains(agents.ProviderIDs, "launcher.claude-desktop") {
		t.Fatalf("Agents does not offer the desktop app: %v", agents.ProviderIDs)
	}
	for _, id := range []string{"assistant", PurposeMain, PurposeSupervise, kb.PurposeMeetingRoom, PurposeAgent, PurposeLarkAgent, "kb", "inbox.triage"} {
		if p := purposeOf(t, s, id); slices.Contains(p.ProviderIDs, "launcher.claude-desktop") {
			t.Fatalf("%s offers the desktop app: %v", id, p.ProviderIDs)
		}
	}
	for _, p := range []string{"agent.new", "assistant", PurposeAgent} {
		if slices.ContainsFunc(purposeOf(t, s, p).ProviderIDs, func(id string) bool { return id == "launcher.codex-app" }) {
			t.Fatalf("%s offers the Codex App", p)
		}
	}
	var catalog struct {
		Providers []ModelProvider `json:"providers"`
	}
	if r := modelRequest(s, "GET", "", ""); r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &catalog) != nil {
		t.Fatalf("catalog: %d %s", r.Code, r.Body.String())
	}
	i := slices.IndexFunc(catalog.Providers, func(p ModelProvider) bool { return p.ID == "launcher.claude-desktop" })
	if i < 0 {
		t.Fatalf("no desktop provider: %+v", catalog.Providers)
	}
	if p := catalog.Providers[i]; p.Name != Mc(l, "provider_claude_desktop") || p.Kind != "launcher" || p.Agent != "claude" ||
		p.Source != proto.SourceClaudeDesktop || !slices.Equal(p.Machines, []string{"mac"}) {
		t.Fatalf("desktop provider: %+v", p)
	}

	// A node has no command for the app's launcher to check a model with: the save does not ask it.
	f.answerNode(assistantwire.DeviceLaunchersModelCheck, func(_ string, raw json.RawMessage) (any, error) {
		var args struct{ Name string }
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		if args.Name == ClaudeDesktopLauncher {
			return nil, errors.New("launcher claude-desktop not found")
		}
		return map[string]any{"agent": launcherAgent(args.Name)}, nil
	})
	if r := chooseDesktopForAgents(t, s, `,"model":"opus","effort":"high"`); r.StatusCode != http.StatusOK {
		t.Fatalf("save: %d", r.StatusCode)
	}
	agents = purposeOf(t, s, "agent.new")
	if agents.Effective.Provider != "launcher.claude-desktop" || agents.Effective.Model != "opus" || agents.Effective.Effort != "high" ||
		agents.Status != ModelUnverified {
		t.Fatalf("Agents after the save: %+v (%s)", agents.Effective, agents.Status)
	}
	// The app runs no read-only plan start: the permission mode Plan is refused for it.
	if r := chooseDesktopForAgents(t, s, `,"permission_mode":"plan"`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("plan saved: %d", r.StatusCode)
	}
}

// The Inbox AI twin follows Agents but runs headless: on the desktop app's launcher it runs on Claude Code, and its row
// says why; set apart it keeps its own choice. Lark /agent's model follows the Conversation defaults instead (#25834).
func TestHeadlessAgentsUsesDoNotFollowTheDesktopApp(t *testing.T) {
	s, _ := desktopHubM7(t)
	l := s.RequestCtxLang(context.Background())
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.claude-desktop", Model: "opus"})
	p := purposeOf(t, s, PurposeAgent)
	if p.Effective.Provider != "launcher.claude" || p.Effective.Model != "" || p.InheritedFrom != Mc(l, "source_desktop_fallback") ||
		p.Status == Mc(l, "status_provider_incompatible") {
		t.Fatalf("inbox.agent: %+v from %q (%s)", p.Effective, p.InheritedFrom, p.Status)
	}
	if b, err := s.ResolveModel(context.Background(), PurposeAgent); err != nil || b.Provider != "launcher.claude" {
		t.Fatalf("inbox.agent resolves to %+v %v", b, err)
	}
	setModel(t, s, PurposeAgent, assistantwire.ModelBinding{Provider: "launcher.claude", Model: "sonnet"})
	if p := purposeOf(t, s, PurposeAgent); p.Effective.Model != "sonnet" || p.InheritedFrom != "" {
		t.Fatalf("set apart: %+v from %q", p.Effective, p.InheritedFrom)
	}
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.other"})
	if p := purposeOf(t, s, PurposeLarkAgent); p.Effective.Provider != "launcher.claude" || p.InheritedFrom != PurposeName(l, "assistant") {
		t.Fatalf("Lark /agent after Agents moved: %+v from %q", p.Effective, p.InheritedFrom)
	}
}

// Settings' model list for the desktop app comes from a computer that has it.
func TestDesktopAppModelListInSettings(t *testing.T) {
	s, f := desktopHubM7(t)
	f.mu.Lock()
	f.agentModels = map[string][]proto.AgentModel{"claude-desktop": {{ID: "opus", Name: "Opus"}}}
	f.mu.Unlock()
	r := request(s, "GET", "/api/v1/model-config/providers/launcher.claude-desktop/models", "")
	var out struct {
		proto.LauncherModels
		Machine string `json:"machine"`
	}
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &out) != nil {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if out.Machine != "mac" || len(out.Models) != 1 || out.Models[0].ID != "opus" {
		t.Fatalf("list: %+v", out)
	}
}
