package models

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type logicalUnlockHost struct {
	*launcherInventoryHost
	store          platformtest.MemStore
	logicalRows    []db.LogicalConversation
	logicalByKey   map[[2]string]*db.LogicalConversation
	sessions       map[[2]string]proto.Session
	launcherList   []proto.Launcher
	launcherModels map[string]proto.LauncherModels
	updatedPicks   map[string]*ModelPick
}

func newLogicalUnlockHost() *logicalUnlockHost {
	inv := newLauncherInventoryHost()
	inv.device = assistantwire.Device{ID: "server", Name: "Server", Online: true, Reachable: true}
	return &logicalUnlockHost{
		launcherInventoryHost: inv,
		logicalByKey:          map[[2]string]*db.LogicalConversation{},
		sessions:              map[[2]string]proto.Session{},
		launcherModels:        map[string]proto.LauncherModels{},
		updatedPicks:          map[string]*ModelPick{},
	}
}

func (h *logicalUnlockHost) Store() platform.Store         { return &h.store }
func (h *logicalUnlockHost) StoreInstalled() bool          { return true }
func (h *logicalUnlockHost) HistoryTimeout() time.Duration { return time.Second }
func (h *logicalUnlockHost) AdmissionLauncherGroups(context.Context) ([]LauncherGroup, bool) {
	return nil, false
}
func (h *logicalUnlockHost) ConversationMachine(_ context.Context, _, machine string) string {
	if machine != "" {
		return machine
	}
	return "server"
}
func (h *logicalUnlockHost) LogicalExecutionMachine(_ context.Context, machine, _ string) string {
	return machine
}
func (h *logicalUnlockHost) LogicalIndex() ([]db.LogicalConversation, map[[2]string]*db.LogicalConversation, error) {
	return h.logicalRows, h.logicalByKey, nil
}
func (h *logicalUnlockHost) LogicalPickConversation(_ context.Context, machine, session string) (*db.LogicalConversation, error) {
	c := h.logicalByKey[[2]string{machine, session}]
	if c == nil || c.Deleted {
		return nil, nil
	}
	a, ok := c.Active()
	if !ok || a.Ordinal == 1 {
		return nil, nil
	}
	return c, nil
}
func (h *logicalUnlockHost) LogicalUpdatePick(_ context.Context, session string, change func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	for _, c := range h.logicalRows {
		if c.SessionID != session {
			continue
		}
		a, ok := c.Active()
		if !ok || a.Ordinal == 1 {
			return false, nil
		}
		route := c.Route(a.ID)
		old := ModelPick{MachineID: c.MachineID, Launcher: a.Launcher, Model: a.Model, Effort: a.Effort, Runtime: route.Runtime, Channel: route.Channel}
		next, changed := change(old, true)
		if changed {
			h.updatedPicks[session] = next
		}
		return true, nil
	}
	return false, nil
}
func (h *logicalUnlockHost) LogicalAdapterPick(context.Context, string, proto.Session, string) error {
	return nil
}
func (h *logicalUnlockHost) Session(_ context.Context, machine, sid string) (proto.Session, bool) {
	s, ok := h.sessions[[2]string{machine, sid}]
	return s, ok
}
func (h *logicalUnlockHost) Publish(context.Context) {}
func (h *logicalUnlockHost) Call(_ context.Context, _ string, method string, params any, out any) error {
	switch method {
	case assistantwire.DeviceLaunchersList:
		raw, _ := json.Marshal(map[string]any{"launchers": h.launcherList})
		if out != nil {
			return json.Unmarshal(raw, out)
		}
		return nil
	case assistantwire.DeviceLaunchersModels:
		p, _ := params.(map[string]any)
		name, _ := p["name"].(string)
		res := h.launcherModels[name]
		raw, _ := json.Marshal(res)
		if out != nil {
			return json.Unmarshal(raw, out)
		}
		return nil
	default:
		return nil
	}
}
func (h *logicalUnlockHost) Logf(string, ...any) {}
func (h *logicalUnlockHost) PhysicalDeviceLayer() DeviceLayer {
	return nil
}
func (h *logicalUnlockHost) SavedLauncher(context.Context) (string, bool)          { return "", false }
func (h *logicalUnlockHost) SavedEffectiveLauncher(context.Context) (string, bool) { return "", false }
func (h *logicalUnlockHost) AssistantDefaultLauncher(context.Context) string       { return "claude" }
func (h *logicalUnlockHost) LauncherNow(context.Context) string                    { return "claude" }
func (h *logicalUnlockHost) SameMachine(a, b string) bool                          { return a == b }
func (h *logicalUnlockHost) AppCall(context.Context, string, string, any, any) error {
	return nil
}

func enableTestShellLaunchers(t *testing.T, h *logicalUnlockHost, launchers []proto.Launcher) {
	t.Helper()
	ctx := t.Context()
	if err := h.store.PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"server": launchers,
	}); err != nil {
		t.Fatal(err)
	}
	enabled := make([]discoveredOptInEntry, 0, len(launchers))
	for _, l := range launchers {
		enabled = append(enabled, discoveredOptInEntry{
			Machine:  "server",
			Source:   l.Source,
			Launcher: l.Name,
			Enabled:  true,
		})
	}
	if err := h.store.PutSetting(ctx, discoveredOptInKey, discoveredOptInStore{
		Version:     discoveredOptInVersion,
		Initialized: true,
		Enabled:     enabled,
	}); err != nil {
		t.Fatal(err)
	}
}

func switchedLogicalConversation(machine, sid, launcher, engine, runtime, channel, model, effort string) *db.LogicalConversation {
	var seg1, seg2 logwire.Segment
	seg1.ID, seg1.Ordinal, seg1.State = "seg-1", 1, "retired"
	seg1.MachineID, seg1.SessionID, seg1.Engine, seg1.Launcher = machine, sid, "claude", "shell-old"
	seg2.ID, seg2.Ordinal, seg2.State = "seg-2", 2, "active"
	seg2.MachineID, seg2.SessionID, seg2.Engine, seg2.Launcher = machine, "seg-2-sid", engine, launcher
	seg2.Model, seg2.Effort = model, effort
	return &db.LogicalConversation{
		MachineID: machine,
		SessionID: sid,
		Epoch:     2,
		Segments:  []logwire.Segment{seg1, seg2},
		Routes: map[string]db.SegmentRoute{
			"seg-2": {Runtime: runtime, Channel: channel},
		},
	}
}

func TestLogicalModelPickReadersPreserveRuntimeAndChannel(t *testing.T) {
	h := newLogicalUnlockHost()
	conv := switchedLogicalConversation("server", "lead-1", "agy", "agy|runtime:agy", "agy", "native:agy", "gemini-4-neon", "xhigh")
	h.logicalRows = []db.LogicalConversation{*conv}
	h.logicalByKey[[2]string{"server", "lead-1"}] = conv

	c := New(h)

	set, ok := c.ModelPicksSet()
	if !ok {
		t.Fatal("ModelPicksSet ok = false")
	}
	gotSet, exists := set["lead-1"]
	if !exists {
		t.Fatal("ModelPicksSet missing epoch>=2 conversation")
	}
	if gotSet.Launcher != "agy" || gotSet.Runtime != "agy" || gotSet.Channel != "native:agy" || gotSet.Model != "gemini-4-neon" || gotSet.Effort != "xhigh" {
		t.Fatalf("ModelPicksSet[lead-1] = %+v, want runtime=agy channel=native:agy model=gemini-4-neon effort=xhigh", gotSet)
	}

	gotRead, found, err := c.ReadModelPick(t.Context(), "server", "lead-1")
	if err != nil || !found {
		t.Fatalf("ReadModelPick = (%+v, %v, %v)", gotRead, found, err)
	}
	if gotRead.Launcher != "agy" || gotRead.Runtime != "agy" || gotRead.Channel != "native:agy" || gotRead.Model != "gemini-4-neon" || gotRead.Effort != "xhigh" {
		t.Fatalf("ReadModelPick = %+v, want runtime=agy channel=native:agy model=gemini-4-neon effort=xhigh", gotRead)
	}
}

func TestProjectSwitchSpecResolvesMachineAliasesAndSanitizesCrossEngineEffort(t *testing.T) {
	h := newLogicalUnlockHost()
	h.launcherList = []proto.Launcher{
		{Name: "shell-opus", Source: "zshrc", Agent: "claude"},
		{Name: "shell-codex", Source: "zshrc", Agent: "codex"},
	}
	c := New(h)
	ctx := t.Context()
	enableTestShellLaunchers(t, h, h.launcherList)
	// Seed separate non-assistant and assistant cached rows to verify ExecDecl preserves the assistant purpose.
	c.CacheLauncherModelRows(ctx, "server", "shell-opus", []proto.AgentModel{
		{ID: "opus", Resolved: "claude-opus-non-assistant"},
	})
	c.CacheLauncherModelRows(WithLauncherPurpose(ctx, "assistant"), "server", "shell-opus", []proto.AgentModel{
		{ID: "opus", Resolved: "claude-opus-5-5"},
		{ID: "claude-opus-5-5", Name: "Opus 5.5"},
	})

	launcher, spec, err := c.ProjectSwitchSpec(ctx, "server", "shell-opus", proto.ExecutionSpec{
		Model:  "opus",
		Effort: "minimal",
	})
	if err != nil {
		t.Fatalf("ProjectSwitchSpec(claude, minimal): %v", err)
	}
	if launcher != "shell-opus" || spec.Runtime != "claude" || spec.Channel != "shell:shell-opus" || spec.Model != "claude-opus-5-5" || spec.Effort != "low" {
		t.Fatalf("ProjectSwitchSpec(claude, minimal) = (%q, %+v), want claude-opus-5-5 + clamped effort=low", launcher, spec)
	}

	_, specUltra, err := c.ProjectSwitchSpec(ctx, "server", "shell-opus", proto.ExecutionSpec{
		Model:  "opus",
		Effort: "ultra",
	})
	if err != nil {
		t.Fatalf("ProjectSwitchSpec(claude, ultra): %v", err)
	}
	if specUltra.Effort != "max" {
		t.Fatalf("ProjectSwitchSpec(claude, ultra) effort = %q, want max", specUltra.Effort)
	}

	_, specNone, err := c.ProjectSwitchSpec(ctx, "server", "shell-codex", proto.ExecutionSpec{
		Effort: "none",
	})
	if err != nil {
		t.Fatalf("ProjectSwitchSpec(codex, none): %v", err)
	}
	if specNone.Effort != "" {
		t.Fatalf("ProjectSwitchSpec(codex, none) effort = %q, want empty", specNone.Effort)
	}

	// Unknown effort values are not silently rewritten so invalid inputs still fail downstream validation.
	if got := SanitizeSwitchEffort("claude", "not-a-level"); got != "not-a-level" {
		t.Fatalf("SanitizeSwitchEffort(claude, not-a-level) = %q, want unchanged", got)
	}
}

func TestResetLogicalPickUnlocksSameEngineDefaultAndPreservesCrossEngineBoundary(t *testing.T) {
	ctx := t.Context()

	t.Run("same engine default unlocks pinned legacy launcher", func(t *testing.T) {
		h := newLogicalUnlockHost()
		h.launcherList = []proto.Launcher{
			{Name: "shell-legacy", Source: "zshrc", Agent: "claude"},
			{Name: "shell-opus", Source: "zshrc", Agent: "claude"},
		}
		c := New(h)
		enableTestShellLaunchers(t, h, h.launcherList)
		if err := c.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{
			Provider: "launcher.shell-opus", Model: "claude-opus-5-5", Effort: "high",
		}); err != nil {
			t.Fatal(err)
		}

		got := c.ResetLogicalPick(ctx, "assistant", true, "server", "server", "shell-legacy", "claude", "claude", "shell:shell-legacy", func(l string) (string, error) {
			return "claude", nil
		})
		if got.Launcher != "shell-opus" || got.Runtime != "claude" || got.Channel != "shell:shell-opus" || got.Model != "" || got.Effort != "" {
			t.Fatalf("ResetLogicalPick = %+v, want launcher=shell-opus runtime=claude channel=shell:shell-opus model='' effort=''", got)
		}
	})

	t.Run("cross engine default keeps active engine launcher and route", func(t *testing.T) {
		h := newLogicalUnlockHost()
		h.launcherList = []proto.Launcher{
			{Name: "shell-legacy", Source: "zshrc", Agent: "claude"},
			{Name: "agy", Source: "agy", Agent: "agy", Assistant: true, SupervisionPolicy: true},
		}
		c := New(h)
		enableTestShellLaunchers(t, h, h.launcherList)
		if err := c.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{
			Provider: "launcher.agy", Model: "gemini-4-neon", Effort: "xhigh",
		}); err != nil {
			t.Fatal(err)
		}

		got := c.ResetLogicalPick(ctx, "assistant", true, "server", "server", "shell-legacy", "claude", "claude", "shell:shell-legacy", func(l string) (string, error) {
			if l == "agy" {
				return "agy|runtime:agy", nil
			}
			return "claude", nil
		})
		if got.Launcher != "shell-legacy" || got.Runtime != "claude" || got.Channel != "shell:shell-legacy" || got.Model != "" || got.Effort != "" {
			t.Fatalf("ResetLogicalPick cross-engine = %+v, want kept launcher=shell-legacy runtime=claude channel=shell:shell-legacy", got)
		}
	})

	t.Run("non-default side conversation keeps own launcher and route", func(t *testing.T) {
		h := newLogicalUnlockHost()
		c := New(h)
		if err := c.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{
			Provider: "launcher.shell-opus", Model: "claude-opus-5-5",
		}); err != nil {
			t.Fatal(err)
		}
		got := c.ResetLogicalPick(ctx, "assistant", false, "server", "server", "shell-legacy", "claude", "claude", "shell:shell-legacy", func(string) (string, error) {
			return "claude", nil
		})
		if got.Launcher != "shell-legacy" || got.Runtime != "claude" || got.Channel != "shell:shell-legacy" || got.Model != "" || got.Effort != "" {
			t.Fatalf("ResetLogicalPick side chat = %+v, want kept launcher/route with cleared model/effort", got)
		}
	})
}

func TestPickModelMachineScopedWireCheckAndProfileIsolation(t *testing.T) {
	ctx := t.Context()
	h := newLogicalUnlockHost()
	h.launcherList = []proto.Launcher{
		{Name: "shell-opus", Source: "zshrc", Agent: "claude"},
		{Name: "shell-legacy", Source: "zshrc", Agent: "claude"},
	}
	h.sessions[[2]string{"server", "lead-1"}] = proto.Session{
		SessionID: "lead-1", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "shell-legacy",
	}
	h.launcherModels["shell-opus"] = proto.LauncherModels{
		Agent: "claude",
		Models: []proto.AgentModel{
			{ID: "claude-opus-5-5", Name: "Opus 5.5"},
		},
	}
	c := New(h)
	enableTestShellLaunchers(t, h, h.launcherList)
	// Configure default assistant purpose on legacy launcher, then verify explicit conversation pick wins.
	if err := c.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{
		Provider: "launcher.shell-legacy", Model: "legacy-model", Effort: "low",
	}); err != nil {
		t.Fatal(err)
	}
	c.CacheLauncherModelRows(WithLauncherPurpose(ctx, "assistant"), "server", "shell-opus", []proto.AgentModel{
		{ID: "opus", Resolved: "claude-opus-5-5"},
		{ID: "claude-opus-5-5", Name: "Opus 5.5"},
	})

	pick, err := c.PickModel(ctx, "lead-1", "server", proto.ModelPick{
		Launcher: "shell-opus",
		Model:    "opus",
		Effort:   "high",
	}, i18n.En)
	if err != nil {
		t.Fatalf("PickModel(shell-opus, opus): %v", err)
	}
	if pick.Launcher != "shell-opus" || pick.Runtime != "claude" || pick.Channel != "shell:shell-opus" || pick.Model != "claude-opus-5-5" || pick.Effort != "high" {
		t.Fatalf("PickModel = %+v, want resolved claude-opus-5-5 on shell-opus", pick)
	}

	params := map[string]any{"text": "check"}
	if err := c.ApplyPickFor(ctx, "assistant", params, pick); err != nil {
		t.Fatalf("ApplyPickFor: %v", err)
	}
	if params["launcher"] != "shell-opus" || params["model"] != "claude-opus-5-5" || params["effort"] != "high" {
		t.Fatalf("ApplyPickFor params = %v, want explicit pick preserved over default legacy binding", params)
	}
}
