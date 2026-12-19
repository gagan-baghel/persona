//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestModelProfileAndTierPermissionMode(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "omp", Agent: "omp", Source: "zshrc"}, {Name: "codex", Agent: "codex", Source: "zshrc"}}}
	f.mu.Unlock()
	putLaunchers(t, s, apiProvider(t, s, "direct", "messages"))

	// Reject permission_mode on API purpose in profile and on omp tier.
	badAPI := models.ModelProfile{ID: "bad-api", Name: "Bad API", Purposes: map[string]ModelBinding{
		"kb": {Provider: "launcher.direct", PermissionMode: "acceptEdits"},
	}}
	if err := models.CheckModelProfile(&badAPI, s.models().StoredLaunchers(ctx)); err == nil {
		t.Fatal("API purpose in profile accepted permission_mode")
	}
	badOmp := models.ModelProfile{ID: "bad-omp", Name: "Bad OMP", Tiers: map[string]models.ModelTier{
		"fast": {Launcher: "omp", PermissionMode: "acceptEdits"},
	}}
	if err := models.CheckModelProfile(&badOmp, s.models().StoredLaunchers(ctx)); err == nil {
		t.Fatal("omp tier accepted permission_mode")
	}

	// Save, switch, and rollback a profile carrying permission_mode on purposes and tiers.
	storeProfiles(t, st, models.ModelProfile{
		ID:   "safe",
		Name: "Safe",
		Purposes: map[string]ModelBinding{
			"assistant": {Provider: "launcher.claude", PermissionMode: "acceptEdits"},
			"agent.new": {Provider: "launcher.codex", PermissionMode: "plan"},
		},
		Tiers: map[string]models.ModelTier{
			"review": {Launcher: "claude", Model: "sonnet", PermissionMode: "plan", Description: "Read and review"},
		},
	})
	if _, err := s.models().ApplyModelProfile(ctx, "safe", models.ProfileActor{Kind: "hub"}); err != nil {
		t.Fatalf("apply safe profile: %v", err)
	}
	if b, err := s.models().ResolveModel(ctx, "assistant"); err != nil || b.PermissionMode != "acceptEdits" {
		t.Fatalf("assistant binding after switch: %+v %v", b, err)
	}
	if b, err := s.models().ResolveModel(ctx, "agent.new"); err != nil || b.PermissionMode != "plan" {
		t.Fatalf("agent.new binding after switch: %+v %v", b, err)
	}
	snap := s.modelProfileContext(ctx)
	if snap == nil || len(snap.Tiers) != 1 || snap.Tiers[0].PermissionMode != "plan" {
		t.Fatalf("snapshot tiers missing permission_mode: %+v", snap)
	}
	rendered := prompts.RenderSnapshot(prompts.Snapshot{ModelProfile: snap, Now: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), Zone: "UTC"})
	if !strings.Contains(rendered, "review = claude · sonnet · plan（Read and review）") {
		t.Fatalf("snapshot did not render tier permission_mode:\n%s", rendered)
	}

	// Rollback restores prior empty permission_mode.
	if _, err := s.models().RollbackModelProfile(ctx, models.ProfileActor{Kind: "hub"}); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if b, err := s.models().ResolveModel(ctx, "assistant"); err != nil || b.PermissionMode != "" {
		t.Fatalf("assistant binding after rollback: %+v %v", b, err)
	}

}

func TestPermissionModeLaunchPropagationAndPrecedence(t *testing.T) {
	ctx := context.Background()

	// 1. AgentStartParams (New Agent): explicit > tier > agent.new > CLI default; omp drops inherited mode.
	t.Run("AgentStartParams precedence and capability filtering", func(t *testing.T) {
		s, f := newQuietServiceOn(t, &memStore{})
		f.launcherList = []proto.Launcher{
			{Name: "claude", Agent: "claude"},
			{Name: "codex", Agent: "codex"},
			{Name: "agy", Agent: "agy"},
			{Name: "omp", Agent: "omp"},
		}
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
		putTierProfiles(t, s, "performance", nil, map[string]models.ModelTier{
			"guarded":  {Launcher: "claude", PermissionMode: "plan"},
			"agy-auto": {Launcher: "agy", PermissionMode: "auto"},
		})

		// Inherits agent.new permission_mode
		got, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{}})
		if err != nil || got["permission_mode"] != "acceptEdits" {
			t.Fatalf("agent.new default: %v err=%v", got, err)
		}
		// Tier overrides agent.new
		got, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{"tier": "guarded"}})
		if err != nil || got["permission_mode"] != "plan" {
			t.Fatalf("tier override: %v err=%v", got, err)
		}
		// Explicit caller overrides tier
		got, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{"tier": "guarded", "permission_mode": "default"}})
		if err != nil || got["permission_mode"] != "default" {
			t.Fatalf("explicit override: %v err=%v", got, err)
		}
		// AGY tier propagates permission_mode
		got, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{"tier": "agy-auto"}})
		if err != nil || got["permission_mode"] != "auto" || got["agent_type"] != "agy" {
			t.Fatalf("agy tier: %v err=%v", got, err)
		}
		// Switching to omp drops inherited mode without error
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.omp"})
		got, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{}})
		if err != nil || got["permission_mode"] != nil {
			t.Fatalf("omp inherited mode: %v err=%v", got, err)
		}
	})

	// 2. agent_start: explicit > tier > agent.new > allowAll
	t.Run("agent_start precedence across Claude, Codex and AGY", func(t *testing.T) {
		runStart := func(t *testing.T, binding ModelBinding, tiers map[string]models.ModelTier, input map[string]any) map[string]any {
			t.Helper()
			s, f := newQuietServiceOn(t, &memStore{})
			f.launcherList = []proto.Launcher{
				{Name: "claude", Agent: "claude"},
				{Name: "codex", Agent: "codex"},
				{Name: "agy", Agent: "agy"},
			}
			setModel(t, s, "agent.new", binding)
			for name, tier := range tiers {
				saveTier(t, s, name, tier)
			}
			input["machine"], input["cwd"], input["prompt"] = "box", "/code/app", "Run check"
			args, _ := json.Marshal(input)
			if _, err := s.runTool(ctx, "server", "conv1", "agent_start", args); err != nil {
				t.Fatalf("agent_start failed: %v", err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.starts) != 1 {
				t.Fatalf("starts = %v", f.starts)
			}
			return f.starts[0]
		}

		// Purpose binding applies to Claude, Codex, AGY
		if start := runStart(t, ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"}, nil, map[string]any{}); start["permission_mode"] != "acceptEdits" {
			t.Fatalf("claude agent.new permission_mode: %v", start)
		}
		if start := runStart(t, ModelBinding{Provider: "launcher.codex", PermissionMode: "bypassPermissions"}, nil, map[string]any{}); start["permission_mode"] != "bypassPermissions" {
			t.Fatalf("codex agent.new permission_mode: %v", start)
		}
		if start := runStart(t, ModelBinding{Provider: "launcher.agy", PermissionMode: "auto"}, nil, map[string]any{}); start["permission_mode"] != "auto" {
			t.Fatalf("agy agent.new permission_mode: %v", start)
		}
		// AGY with no mode anywhere runs in Allow all as Claude Code does: its worker would otherwise stop at agy's own
		// approval prompt in the pane. A mode the call names stays.
		if start := runStart(t, ModelBinding{Provider: "launcher.agy"}, nil, map[string]any{}); start["permission_mode"] != "bypassPermissions" {
			t.Fatalf("agy default permission_mode: %v", start)
		}
		if start := runStart(t, ModelBinding{Provider: "launcher.agy"}, nil, map[string]any{"permission_mode": "acceptEdits"}); start["permission_mode"] != "acceptEdits" {
			t.Fatalf("agy explicit permission_mode: %v", start)
		}
		// Tier overrides agent.new
		if start := runStart(t,
			ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"},
			map[string]models.ModelTier{"careful": {Launcher: "claude", PermissionMode: "plan"}},
			map[string]any{"tier": "careful"},
		); start["permission_mode"] != "plan" {
			t.Fatalf("tier override: %v", start)
		}
		// Explicit overrides tier
		if start := runStart(t,
			ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"},
			map[string]models.ModelTier{"careful": {Launcher: "claude", PermissionMode: "plan"}},
			map[string]any{"tier": "careful", "permission_mode": "default"},
		); start["permission_mode"] != "default" {
			t.Fatalf("explicit override: %v", start)
		}
	})

	// 3. task_plan & startTaskAgent: writable honors precedence; readonly Codex NEVER weakened.
	t.Run("task dispatch honors precedence and protects readonly", func(t *testing.T) {
		s, f := noModesService(t, "codex")
		f.launcherList = []proto.Launcher{
			{Name: "claude", Agent: "claude"},
			{Name: "codex", Agent: "codex"},
			{Name: "agy", Agent: "agy"},
		}
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
		putTierProfiles(t, s, "performance", nil, map[string]models.ModelTier{
			"codex-bypass": {Launcher: "codex", PermissionMode: "bypassPermissions"},
			"agy-auto":     {Launcher: "agy", PermissionMode: "auto"},
		})

		// Writable task on Claude inherits agent.new permission_mode
		wTask := readonlyTestTask("")
		wTask.Readonly = false
		if _, _, err := s.startTaskAgent(ctx, &wTask, false); err != nil {
			t.Fatal(err)
		}
		if got := f.starts[len(f.starts)-1]["permission_mode"]; got != "acceptEdits" {
			t.Fatalf("writable claude task got %v, want acceptEdits", got)
		}

		// Writable task on AGY tier propagates auto
		agyTask := readonlyTestTask("")
		agyTask.Readonly, agyTask.Tier = false, "agy-auto"
		if _, _, err := s.startTaskAgent(ctx, &agyTask, false); err != nil {
			t.Fatal(err)
		}
		if got := f.starts[len(f.starts)-1]["permission_mode"]; got != "auto" {
			t.Fatalf("writable agy task got %v, want auto", got)
		}

		// Read-only task on Codex tier with bypassPermissions MUST remain plan!
		roCodex := readonlyTestTask("")
		roCodex.Readonly, roCodex.Tier = true, "codex-bypass"
		if _, _, err := s.startTaskAgent(ctx, &roCodex, false); err != nil {
			t.Fatal(err)
		}
		if got := f.starts[len(f.starts)-1]["permission_mode"]; got != "plan" || roCodex.Permission != "plan" {
			t.Fatalf("readonly codex task weakened: launch=%v task=%+v", got, roCodex)
		}
	})

	// 4. Headless assistant, supervisor, lark.agent, inbox.agent (safety boundary!), and scheduled task
	t.Run("headless purposes and safety boundaries", func(t *testing.T) {
		s, f, _ := modelService(t)
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude", PermissionMode: "auto"})
		setModel(t, s, models.PurposeAgent, ModelBinding{Provider: "launcher.claude", PermissionMode: "bypassPermissions"})

		// Main chat inherits assistant permission_mode
		sess, err := s.startOn(ctx, "server", StartParams{Text: "hi"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if sess.PermissionMode != "acceptEdits" || f.sends[len(f.sends)-1]["permission_mode"] != "acceptEdits" {
			t.Fatalf("assistant start mode: sess=%q send=%v", sess.PermissionMode, f.sends[len(f.sends)-1])
		}

		// Background supervisor inherits assistant permission_mode
		sess, err = s.startOn(ctx, "server", StartParams{Text: "review", Purpose: models.PurposeSupervise}, false)
		if err != nil {
			t.Fatal(err)
		}
		if sess.PermissionMode != "acceptEdits" || f.sends[len(f.sends)-1]["permission_mode"] != "acceptEdits" {
			t.Fatalf("supervisor start mode: sess=%q send=%v", sess.PermissionMode, f.sends[len(f.sends)-1])
		}

		// Explicit caller mode beats purpose binding
		sess, err = s.startOn(ctx, "server", StartParams{Text: "hi", PermissionMode: "plan"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if sess.PermissionMode != "plan" || f.sends[len(f.sends)-1]["permission_mode"] != "plan" {
			t.Fatalf("explicit startOn mode: sess=%q send=%v", sess.PermissionMode, f.sends[len(f.sends)-1])
		}

		// Lark /agent inherits agent.new permission_mode
		sess, err = s.startOn(ctx, "server", StartParams{Text: "slash", Purpose: models.PurposeLarkAgent}, false)
		if err != nil {
			t.Fatal(err)
		}
		if ep := purposeOf(t, s, models.PurposeLarkAgent).EffectivePermission; sess.PermissionMode != "auto" || f.sends[len(f.sends)-1]["permission_mode"] != "auto" || ep == nil || ep.Mode != "auto" || ep.SourcePurposeID != "agent.new" {
			t.Fatalf("lark.agent start mode: sess=%q send=%v row=%+v", sess.PermissionMode, f.sends[len(f.sends)-1], ep)
		}

		// OriginInbox uses only the AI twin's own saved override, never an inherited Agents mode.
		sess, err = s.startOn(ctx, "server", StartParams{Text: "triage", Purpose: models.PurposeAgent, Origin: OriginInbox}, false)
		if err != nil {
			t.Fatal(err)
		}
		if sess.PermissionMode != proto.ModeBypass || f.sends[len(f.sends)-1]["permission_mode"] != proto.ModeBypass {
			t.Fatalf("OriginInbox lost its own saved mode: sess=%q send=%v", sess.PermissionMode, f.sends[len(f.sends)-1])
		}

		// Guest conversation MUST never inherit or receive a non-empty permission_mode
		sess, err = s.startOn(ctx, "server", StartParams{Text: "room", Purpose: purposeMeetingRoom, GuestTools: []string{"foo"}}, false)
		if err != nil {
			t.Fatal(err)
		}
		if gotMode, _ := f.sends[len(f.sends)-1]["permission_mode"].(string); sess.PermissionMode != "" || gotMode != "" {
			t.Fatalf("guest session received permission_mode: sess=%q send=%v", sess.PermissionMode, f.sends[len(f.sends)-1])
		}

		// Scheduled task inherits assistant permission_mode unless task explicitly sets PermissionMode
		ex, err := s.schedule().TaskExecution(ctx, schedule.Task{ID: "t1"}, false, ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
		if err != nil || ex.PermissionMode != "acceptEdits" {
			t.Fatalf("scheduled task inherited mode: %+v err=%v", ex, err)
		}
		exExplicit, err := s.schedule().TaskExecution(ctx, schedule.Task{ID: "t1", PermissionMode: "plan"}, false, ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
		if err != nil || exExplicit.PermissionMode != "plan" {
			t.Fatalf("scheduled task explicit mode: %+v err=%v", exExplicit, err)
		}

		// sendOnPick with empty pick.Model must NOT inject assistant purpose's permission_mode into an existing conversation.
		if err := s.models().SetModelPick(ctx, "conv-pick", &models.ModelPick{MachineID: "server", Launcher: "claude"}); err != nil {
			t.Fatal(err)
		}
		pickParams := map[string]any{"session_id": "conv-pick", "text": "follow up"}
		if err := s.sendModel(ctx, "server", "conv-pick", pickParams, i18n.En); err != nil {
			t.Fatalf("sendModel on saved pick: %v", err)
		}
		if _, has := pickParams["permission_mode"]; has {
			t.Fatalf("sendOnPick injected permission_mode into existing chat: %v", pickParams)
		}
		pickExplicit := map[string]any{"session_id": "conv-pick", "text": "follow up", "permission_mode": "plan"}
		if err := s.sendModel(ctx, "server", "conv-pick", pickExplicit, i18n.En); err != nil {
			t.Fatalf("sendModel on saved pick with explicit mode: %v", err)
		}
		if pickExplicit["permission_mode"] != "plan" {
			t.Fatalf("sendOnPick clobbered explicit permission_mode: %v", pickExplicit)
		}
		_ = i18n.En
	})
}

func TestHeadlessStartDropsUnsupportedPerMachinePermissionMode(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["mac"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"mac": {
			{Name: "claude", Source: "zshrc"},
			{Name: "grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "plan", "bypassPermissions")},
			{Name: "agy", Agent: "agy", Source: "agy", Assistant: true, BuiltinCompanion: true, InboxPolicy: true, PermissionModes: proto.PermissionModeSetOf("default", "acceptEdits", "bypassPermissions")},
		},
		"server": {
			{Name: "claude", Source: "zshrc"},
			{Name: "grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
			{Name: "agy", Agent: "agy", Source: "agy", Assistant: true, BuiltinCompanion: true, InboxPolicy: true, PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
		},
	}
	f.mu.Unlock()
	// agent.new is machine-agnostic so "plan" is valid via mac's advertised capabilities.
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.grok", PermissionMode: "plan"})

	// Lark /agent runs on the Conversation defaults' Claude but keeps Agents' plan, not the assistant's bypass (#25834).
	for _, c := range []struct{ launcher, mode string }{{"claude", "plan"}, {"grok", ""}} {
		if _, err := s.startOn(ctx, "server", StartParams{Text: "handle lark", Purpose: models.PurposeLarkAgent}, false); err != nil {
			t.Fatalf("lark.agent startOn server on %s: %v", c.launcher, err)
		}
		last := f.sends[len(f.sends)-1]
		if mode, exists := last["permission_mode"]; last["launcher"] != c.launcher || exists != (c.mode != "") || exists && mode != c.mode {
			t.Fatalf("lark.agent on %s, where only claude takes plan: %v", c.launcher, last)
		}
		setModel(t, s, models.PurposeLarkAgent, ModelBinding{Provider: "launcher.grok"}) // then on grok, which drops it
	}

	// Supported inherited mode on server is preserved.
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.grok", PermissionMode: "bypassPermissions"})
	if _, err := s.startOn(ctx, "server", StartParams{Text: "handle lark 2", Purpose: models.PurposeLarkAgent}, false); err != nil {
		t.Fatalf("lark.agent supported startOn server: %v", err)
	}
	if got := f.sends[len(f.sends)-1]["permission_mode"]; got != "bypassPermissions" {
		t.Fatalf("headless start dropped supported per-machine mode: got %v, want bypassPermissions", got)
	}

	// Explicit caller override is preserved.
	if _, err := s.startOn(ctx, "server", StartParams{Text: "explicit", Purpose: models.PurposeLarkAgent, PermissionMode: "plan"}, false); err != nil {
		t.Fatalf("lark.agent explicit startOn server: %v", err)
	}
	if got := f.sends[len(f.sends)-1]["permission_mode"]; got != "plan" {
		t.Fatalf("headless start dropped explicit caller permission_mode: got %v, want plan", got)
	}

	// Non-inbox Paseo runtime is refused fail-fast for origin:inbox with CodeLauncherIncompatible.
	setModel(t, s, models.PurposeAgent, ModelBinding{Provider: "launcher.grok", PermissionMode: "bypassPermissions"})
	before := len(f.sends)
	_, err := s.startOn(ctx, "server", StartParams{Text: "inbox paseo refused", Purpose: models.PurposeAgent, Origin: OriginInbox}, false)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeLauncherIncompatible || len(f.sends) != before {
		t.Fatalf("inbox.agent paseo startOn server: err=%v sends=%d->%d, want CodeLauncherIncompatible with 0 sends", err, before, len(f.sends))
	}

	// Inbox uses its own saved mode only when the resolved inbox-capable runtime supports it; otherwise it returns to safe default.
	setModel(t, s, models.PurposeAgent, ModelBinding{Provider: "launcher.agy", PermissionMode: "acceptEdits"})
	if _, err := s.startOn(ctx, "server", StartParams{Text: "inbox unsupported", Purpose: models.PurposeAgent, Origin: OriginInbox}, false); err != nil {
		t.Fatalf("inbox.agent unsupported startOn server: %v", err)
	}
	if got := f.sends[len(f.sends)-1]["permission_mode"]; got != proto.ModeDefault {
		t.Fatalf("inbox.agent forwarded unsupported saved mode: got %v, want default", got)
	}
	setModel(t, s, models.PurposeAgent, ModelBinding{Provider: "launcher.agy", PermissionMode: "bypassPermissions"})
	if _, err := s.startOn(ctx, "server", StartParams{Text: "inbox supported", Purpose: models.PurposeAgent, Origin: OriginInbox}, false); err != nil {
		t.Fatalf("inbox.agent supported startOn server: %v", err)
	}
	if got := f.sends[len(f.sends)-1]["permission_mode"]; got != "bypassPermissions" {
		t.Fatalf("inbox.agent dropped supported saved mode: got %v, want bypassPermissions", got)
	}
}

func TestAgentStartConfirmationShowsPermissionMode(t *testing.T) {
	f := healthHub()
	f.launcherList = []proto.Launcher{
		{Name: "claude", Agent: "claude"},
		{Name: "codex", Agent: "codex"},
	}
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) { v.MachineID, v.Main = "server", "main-0000-0000" })
	answerOutbound(t, s, "sleep-000-0000", "agent_start", " · bypassPermissions", false)
	out, _ := spaceTool(t, s, "sleep-000-0000", "agent_start", `{"machine":"server","cwd":"/home/me/src/app","prompt":"Check config","launcher":"codex","permission_mode":"bypassPermissions"}`)
	if !strings.Contains(out, "declined") || len(f.starts) != 0 {
		t.Fatalf("agent_start: %s, starts %v", out, f.starts)
	}
}

func TestAgyUnavailableAutoModeDegradesAndHidesOption(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	noAuto := proto.PermissionModeSetOf("default", "acceptEdits", "plan", "bypassPermissions")
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "agy", Agent: "agy", Source: "agy", Assistant: true, PermissionModes: noAuto},
		},
	}
	f.assistantAnswer = func(params map[string]any) map[string]any {
		return map[string]any{"session_id": "agy-degraded-conv", "permission_mode": proto.ModeBypass}
	}
	f.mu.Unlock()

	// Model configuration rejects auto once agy advertises permission_modes without auto, while accepting bypassPermissions.
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.agy","permission_mode":"auto"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("assistant on restricted agy accepted auto: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.agy","permission_mode":"bypassPermissions"}`); w.Code != http.StatusOK {
		t.Fatalf("assistant on restricted agy rejected bypassPermissions: %d %s", w.Code, w.Body.String())
	}

	// Older client explicitly requesting permission_mode=auto still succeeds with the degraded mode returned by the node.
	sess, err := s.startOn(ctx, "server", StartParams{Text: "hi", Launcher: "agy", PermissionMode: "auto"}, false)
	if err != nil {
		t.Fatalf("startOn explicit auto on agy: %v", err)
	}
	if sess.SessionID != "agy-degraded-conv" || sess.PermissionMode != proto.ModeBypass {
		t.Fatalf("degraded session = %+v, want session_id=agy-degraded-conv permission_mode=%q", sess, proto.ModeBypass)
	}

	// Implicit DefaultPermissionMode=auto is dropped for restricted agy and returns the settled mode.
	setSettings(t, s, func(v *Settings) { v.DefaultPermissionMode = "auto" })
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":1,"provider":"launcher.agy","permission_mode":null}`); w.Code != http.StatusOK {
		t.Fatalf("clear assistant permission_mode: %d %s", w.Code, w.Body.String())
	}
	sess, err = s.startOn(ctx, "server", StartParams{Text: "hi default", Launcher: "agy"}, false)
	if err != nil {
		t.Fatalf("startOn implicit auto default on agy: %v", err)
	}
	lastSend := f.sends[len(f.sends)-1]
	if _, forwarded := lastSend["permission_mode"]; forwarded {
		t.Fatalf("restricted agy forwarded unsupported implicit auto mode: %v", lastSend)
	}
	if sess.PermissionMode != proto.ModeBypass {
		t.Fatalf("implicit default degraded session = %+v, want permission_mode=%q", sess, proto.ModeBypass)
	}
}
