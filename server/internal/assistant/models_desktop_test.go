//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Claude's desktop app as the launcher of Model configuration › Agents (models_desktop.go).

// desktopHub: mac's Claude desktop app keeps Claude Code sessions, so its list names claude-desktop (and the Codex
// App's codex-app); l4 has Claude Code and a launcher of its own, and no desktop app.
func desktopHub(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.sessions["l4"], f.sessions["mac"] = nil, nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "l4", Name: "l4", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "mac", Name: "mac", Home: "/Users/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "claude", Source: "builtin", Agent: "claude"}},
		"l4":     {{Name: "other", Source: "zshrc"}},
		"mac": {
			{Name: "claude-desktop", Source: proto.SourceClaudeDesktop, Agent: "claude"},
			{Name: "codex-app", Source: "codex_app", Agent: "codex"},
		},
	}
	return newServiceOn(t, f, &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}), f
}

// A person's New Agent start follows the default into the app where the computer has it; on one without it, the
// form's default and the start are the launcher that computer runs instead, with no error. A start Persona makes
// itself never opens the app from the default; one the caller names still does.
func TestDesktopAppDefaultOnEachComputer(t *testing.T) {
	s, f := desktopHub(t)
	ctx := context.Background()
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude-desktop", Model: "opus", Effort: "high"})

	// New Agent's form: the default on each computer, as GET /machines/{mid}/launchers says it.
	defaultOn := func(machine string) map[string]any {
		t.Helper()
		r := request(s, "GET", "/api/v1/machines/"+machine+"/launchers", "")
		var out struct {
			Launchers []ConfiguredLauncher `json:"launchers"`
			Default   map[string]any       `json:"default"`
		}
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: %d %s", machine, r.Code, r.Body.String())
		}
		return out.Default
	}
	if d := defaultOn("mac"); d["provider"] != "claude-desktop" || d["model"] != "opus" || d["effort"] != "high" {
		t.Fatalf("mac's default: %v", d)
	}
	if d := defaultOn("l4"); d["provider"] != "claude" || d["model"] != "" || d["effort"] != "" {
		t.Fatalf("l4's default: %v", d)
	}
	// Hidden from the pickers, a default still runs (#4659): the form says so where the computer has it.
	if err := s.models().PutSetting(ctx, models.LaunchersHiddenKey, []string{"claude-desktop"}); err != nil {
		t.Fatal(err)
	}
	if d := defaultOn("mac"); d["provider"] != "claude-desktop" {
		t.Fatalf("mac's default, hidden: %v", d)
	}
	if d := defaultOn("l4"); d["provider"] != "claude" {
		t.Fatalf("l4's default, hidden: %v", d)
	}
	if err := s.models().PutSetting(ctx, models.LaunchersHiddenKey, []string{}); err != nil {
		t.Fatal(err)
	}

	// The start a person makes with no launcher picked.
	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "mac", Params: map[string]any{"cwd": "", "launcher": ""}})
	if err != nil || params["launcher"] != "claude-desktop" || params["model"] != "opus" || params["effort"] != "high" {
		t.Fatalf("mac: %v %v", params, err)
	}
	params, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"cwd": "/home/me/code", "launcher": ""}})
	if err != nil || params["launcher"] != "claude" || params["model"] != nil || params["effort"] != nil {
		t.Fatalf("l4: %v %v", params, err)
	}

	// agent_start on mac: Claude Code, and the answer says why; naming the launcher opens it in the app.
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"mac","cwd":"/Users/me/code","prompt":"Reply with pong"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[0]; st["launcher"] != "claude" || st["model"] != nil || !strings.Contains(out, "Note: ") || !strings.Contains(out, "claude-desktop") {
		t.Fatalf("agent_start: %v\n%s", st, out)
	}
	if _, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"mac","cwd":"/Users/me/code","prompt":"Reply with pong","launcher":"claude-desktop"}`)); err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[1]; st["launcher"] != "claude-desktop" {
		t.Fatalf("agent_start naming it: %v", st)
	}
	// A model the caller names goes with it to Claude Code.
	out, err = s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"mac","cwd":"/Users/me/code","prompt":"Reply with pong","model":"sonnet"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[2]; st["launcher"] != "claude" || st["model"] != "sonnet" || !strings.Contains(out, i18n.T(s.lang(ctx), "assistant-tasks.launcher_desktop_default_model",
		i18n.Args{"launcher": "claude-desktop", "machine": "mac", "to": "claude", "model": "sonnet"})) {
		t.Fatalf("agent_start with a model: %v\n%s", st, out)
	}
	// A message resuming an Agent started outside Persona goes on Claude Code, as before.
	params, err = s.AgentResumeParams(ctx, AgentResumeParams{MachineID: "mac", SessionID: "outside-1", Params: map[string]any{}})
	if err != nil || params["launcher"] != "claude" {
		t.Fatalf("resume: %v %v", params, err)
	}
}

// A computer whose list can't be read is not second-guessed for a person's New Agent start, which opens in the app as
// before; a start Persona makes there still never opens the app, though the last list the hub saw names it.
func TestDesktopAppDefaultOnAnUnreadableList(t *testing.T) {
	s, f := desktopHub(t)
	ctx := context.Background()
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude-desktop", Model: "opus"})
	f.mu.Lock()
	delete(f.zshrc, "mac")
	f.launcherList = nil // mac's live list can't be read
	f.mu.Unlock()
	s.models().ModelsConfigState().ZshrcMu.Lock()
	s.models().ModelsConfigState().Zshrc = map[string][]proto.Launcher{"mac": {{Name: models.ClaudeDesktopLauncher, Source: proto.SourceClaudeDesktop, Agent: "claude"}}}
	s.models().ModelsConfigState().ZshrcMu.Unlock()

	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "mac", Params: map[string]any{"cwd": "", "launcher": ""}})
	if err != nil || params["launcher"] != models.ClaudeDesktopLauncher {
		t.Fatalf("New Agent: %v %v", params, err)
	}
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"mac","cwd":"/Users/me/code","prompt":"Reply with pong"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[0]; st["launcher"] != "claude" || st["model"] != nil || !strings.Contains(out, "claude-desktop") {
		t.Fatalf("agent_start: %v\n%s", st, out)
	}
}
