package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type pinLeadHost struct {
	*roleLaunchTestHost
	leads  map[string]bool
	order  []string
	titles map[string]string
}

func (h pinLeadHost) IsDirectionLead(_ context.Context, sid string) bool { return h.leads[sid] }
func (h pinLeadHost) DirectionLeads(context.Context) []string            { return h.order }
func (h pinLeadHost) SwitchAllConversation(_ context.Context, _, sid string) (string, assistantwire.ModelConversationRole, string) {
	return h.titles[sid], assistantwire.ModelConversationRoleSupervisor, "assistant"
}

func TestDirectionPinListResolvesTitleAndFallsBackToShortID(t *testing.T) {
	c, h := newRoleLaunchComponent(t)
	namedID := "agy-11112222-3333-4444-5555-666677778888"
	blankID := "agy-a1b2c3d4-0000-4000-8000-000000000001"
	missingID := "agy-e6e69999-0000-4000-8000-000000000002"
	c.host = pinLeadHost{
		roleLaunchTestHost: h,
		leads:              map[string]bool{namedID: true, blankID: true, missingID: true},
		order:              []string{namedID, blankID, missingID},
		titles:             map[string]string{namedID: "  Platform supervisor  ", blankID: "   "},
	}
	got, err := c.directionPinList(t.Context())
	if err != nil {
		t.Fatalf("directionPinList: %v", err)
	}
	want := []string{"Platform supervisor", "agy-a1b2", "agy-e6e6"}
	if len(got.Leads) != len(want) {
		t.Fatalf("leads = %+v, want %d", got.Leads, len(want))
	}
	for i, w := range want {
		if got.Leads[i].Title != w {
			t.Fatalf("leads[%d].Title = %q, want %q", i, got.Leads[i].Title, w)
		}
	}
}

func TestResolveLaunchFollowsTheDirectionPin(t *testing.T) {
	c, h := newRoleLaunchComponent(t)
	putRoleLaunchProfile(t, h, map[string]ModelTier{"dev": {Launcher: "claude", Model: "preset-model"}})
	c.host = pinLeadHost{roleLaunchTestHost: h, leads: map[string]bool{"lead-1": true}}
	if err := h.MemStore().PutSetting(t.Context(), DirectionPinsKey, map[string]assistantwire.ModelDirectionPin{
		"lead-1": {Provider: "launcher.codex", Model: "pinned-model", Effort: "high"},
		"gone":   {Provider: "launcher.codex", Model: "pinned-model"},
	}); err != nil {
		t.Fatal(err)
	}
	start := func(dir string, draft assistantwire.LaunchDraftInput) assistantwire.ResolvedLaunchWire {
		t.Helper()
		draft.Machine = "box"
		resolved, _, err := c.ResolveLaunch(t.Context(), LaunchResolveReq{Draft: draft, DraftFn: launchadapt.DraftFromAgentStart, DirectionID: dir})
		if err != nil {
			t.Fatalf("start for %q: %v", dir, err)
		}
		return resolved
	}
	before := start("", assistantwire.LaunchDraftInput{})
	if got := start("lead-1", assistantwire.LaunchDraftInput{}); got.LegacyLauncher != "codex" || got.EffectiveModel() != "pinned-model" || got.WireEffort != "high" {
		t.Fatalf("pinned start = %+v", got)
	}
	// No pin, or one left over by a conversation that is no longer a lead: the start is exactly the unpinned one.
	for _, dir := range []string{"other", "gone"} {
		if got := start(dir, assistantwire.LaunchDraftInput{}); got.LegacyLauncher != before.LegacyLauncher || got.EffectiveModel() != before.EffectiveModel() || got.Preset != before.Preset {
			t.Fatalf("start for %q = %+v, want %+v", dir, got, before)
		}
	}
	// A start that chose its own launcher keeps it.
	if got := start("lead-1", assistantwire.LaunchDraftInput{Launcher: "claude"}); got.LegacyLauncher != "claude" {
		t.Fatalf("explicit launcher = %+v", got)
	}
}

// TaskStartLauncher, what placement's fallback judges a queued task by, is the launcher ResolveLaunch starts it with:
// own launcher, own tier, a direction pin, the space's default, the balanced pool, then agent.new.
func TestTaskStartLauncherIsTheLauncherResolveLaunchStarts(t *testing.T) {
	c, h := newRoleLaunchComponent(t, proto.Launcher{Name: "pinned", Agent: "codex", Source: "zshrc"}, proto.Launcher{Name: "spaced", Agent: "claude", Source: "zshrc"})
	h.settings.collaborationRoles = false
	ctx := t.Context()
	if err := c.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.claude"}); err != nil {
		t.Fatal(err)
	}
	pool := ModelTier{Launcher: "codex", Model: "m1", Balanced: true, CandidatePolicy: CandidatePolicyPace,
		Candidates: []TierCandidate{{Launcher: "codex", Model: "m1"}, {Launcher: "codex", Model: "m2"}}}
	putRoleLaunchProfile(t, h, map[string]ModelTier{"dev": pool, "review": {Launcher: "claude", Model: "r1"}})
	c.host = pinLeadHost{roleLaunchTestHost: h, leads: map[string]bool{"lead-1": true}}
	if err := h.MemStore().PutSetting(ctx, DirectionPinsKey, map[string]assistantwire.ModelDirectionPin{"lead-1": {Provider: "launcher.pinned"}}); err != nil {
		t.Fatal(err)
	}
	spaced := &assistantwire.LaunchDefaultsInput{Launcher: "spaced"}
	effortOnly := &assistantwire.LaunchDefaultsInput{Effort: "high"}
	for _, tc := range []struct {
		name  string
		draft assistantwire.LaunchDraftInput
		dir   string
		space *assistantwire.LaunchDefaultsInput
		want  string
	}{
		{"own launcher", assistantwire.LaunchDraftInput{Launcher: "codex"}, "lead-1", spaced, "codex"},
		{"own tier", assistantwire.LaunchDraftInput{Preset: "review"}, "lead-1", spaced, "claude"},
		{"direction pin before the space", assistantwire.LaunchDraftInput{}, "lead-1", spaced, "pinned"},
		{"space launcher", assistantwire.LaunchDraftInput{}, "", spaced, "spaced"},
		{"space effort only: balanced pool", assistantwire.LaunchDraftInput{}, "", effortOnly, "codex"},
		{"unpinned direction: balanced pool", assistantwire.LaunchDraftInput{}, "other", nil, "codex"},
		{"nothing: balanced pool", assistantwire.LaunchDraftInput{}, "", nil, "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := tc.draft
			draft.Workdir = "/code/app"
			req := LaunchResolveReq{Draft: draft, DraftFn: launchadapt.DraftFromTaskPlan, DirectionID: tc.dir, SpaceDefaults: tc.space, TaskDispatch: true}
			got, err := c.TaskStartLauncher(ctx, req, "box")
			if err != nil || got != tc.want {
				t.Fatalf("TaskStartLauncher = %q, %v; want %q", got, err, tc.want)
			}
			req.Draft.Machine = "box"
			resolved, _, err := c.ResolveLaunch(ctx, req)
			if err != nil || resolved.LegacyLauncher != got {
				t.Fatalf("ResolveLaunch started %q (%v); TaskStartLauncher judged %q", resolved.LegacyLauncher, err, got)
			}
		})
	}
	putRoleLaunchProfile(t, h, map[string]ModelTier{"dev": {Launcher: "codex", Model: "m1"}})
	if got, err := c.TaskStartLauncher(ctx, LaunchResolveReq{Draft: assistantwire.LaunchDraftInput{Workdir: "/code/app"}}, "box"); err != nil || got != "claude" {
		t.Fatalf("no balanced pool: TaskStartLauncher = %q, %v; want the agent.new launcher claude", got, err)
	}
}
