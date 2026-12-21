package dispatchcap

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherMatrix(t *testing.T) {
	all := []string{"default", "acceptEdits", "plan", "auto", "bypassPermissions"}
	cursor := []string{"default", "acceptEdits", "plan", "bypassPermissions"}
	for _, tc := range []struct {
		agent                       string
		modes                       []string
		effort, refuse, fixed, plan bool
	}{
		{"claude", all, true, false, true, true},
		{"codex", all, true, false, false, true},
		{"cursor", cursor, true, false, false, false},
		{"agy", all, true, false, false, false},
		{"pi", nil, false, false, false, false},
		{"omp", nil, false, true, false, false},
		{"traex", nil, true, true, false, false},
		{"", all, true, false, true, false},
		{"future", all, true, false, false, false},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			if got := PermissionModes(tc.agent, 0); !slices.Equal(got, tc.modes) || StartTakesModes(tc.agent) != (len(tc.modes) > 0) || StartTakesEffort(tc.agent) != tc.effort || PlanRuntimeSupported(tc.agent) != tc.plan {
				t.Fatalf("unexpected launch capabilities for %q, modes %v", tc.agent, got)
			}
			for _, mode := range append(slices.Clone(all), "", "unknown") {
				want := mode == "" || slices.Contains(tc.modes, mode)
				if PermissionModeSupported(tc.agent, 0, mode) != want {
					t.Errorf("mode %q, want %v", mode, want)
				}
			}
			listed := proto.PermissionModeSetOf("plan")
			if !PermissionModeSupported(tc.agent, listed, "plan") || PermissionModeSupported(tc.agent, listed, "default") != tc.fixed {
				t.Error("wrong advertised mode precedence")
			}
			if (StartModesRefused("test", tc.agent, "default", "") != nil) != tc.refuse || (StartModesRefused("test", tc.agent, "", "high") != nil) != (tc.refuse && !tc.effort) {
				t.Error("wrong explicit option refusal")
			}
		})
	}
}

func TestPurposeMatrix(t *testing.T) {
	for _, tc := range []struct {
		purpose, agent, mode string
		want                 bool
	}{
		{PurposeAgent, "agy", "plan", false},
		{PurposeAgent, "agy", "auto", false},
		{PurposeAgent, "agy", "acceptEdits", true},
		{PurposeAgent, "codex", "plan", false},
		{PurposeAgent, "traex", "default", true},
		{PurposeAgent, "traex", "plan", false},
		{PurposeMain, "traex", "plan", true},
		{"task.review", "traex", "auto", true},
		{"agent.new", "traex", "default", false},
	} {
		if PermissionModeSupportedForPurpose(tc.purpose, tc.agent, 0, tc.mode) != tc.want {
			t.Errorf("unexpected permission decision for %+v", tc)
		}
	}
	for _, agent := range []string{"codex", "traex", "claude", "agy", "cursor"} {
		if got := EffortLevels("launcher", agent, true, false); slices.Contains(got, "minimal") != (agent == "codex" || agent == "traex") {
			t.Errorf("%s launcher levels %v", agent, got)
		}
		for _, messages := range []bool{true, false} {
			got := EffortLevels("api", agent, true, messages)
			if slices.Contains(got, "minimal") != (agent == "codex" && !messages) || !slices.Contains(got, "off") || !slices.Contains(got, "none") {
				t.Errorf("%s messages=%v levels %v", agent, messages, got)
			}
		}
	}
}

func TestSpawnModeWithinCeiling(t *testing.T) {
	for _, tc := range []struct{ ceiling, session, assignment, want string }{
		{"workspace", "default", "bypassPermissions", "default"},
		{"workspace", "bypassPermissions", "", "default"},
		{"workspace", "", "bypassPermissions", "default"},
		{"readonly", "bypassPermissions", "", "plan"},
		{"full", "plan", "bypassPermissions", "plan"},
		{"full", "", "", "plan"},
		{"full", "", "bypassPermissions", "bypassPermissions"},
		{"unknown", "default", "", "plan"},
	} {
		if got := SpawnMode(tc.ceiling, tc.session, tc.assignment); got != tc.want {
			t.Errorf("%+v got %q", tc, got)
		}
	}
}

func TestLauncherPurposes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		allowed func(string) bool
		agents  []string
	}{
		{"native inbox", NativeInbox, []string{"", "claude", "codex", "traex"}},
		{"native review", NativeReview, []string{"", "claude", "codex"}},
		{"headless", HeadlessAgent, []string{"", "claude", "codex", "agy", "omp"}},
		{"backend required", NeedsAssistantBackend, []string{"agy", "omp"}},
		{"companion", CompanionAgent, []string{"agy"}},
		{"native chat", func(a string) bool { return LarkAgentAllowed(a, false, false) }, []string{"claude", "codex"}},
		{"advertised chat", func(a string) bool { return LarkAgentAllowed(a, false, true) }, []string{"claude", "codex", "agy", "omp", "future"}},
		{"runtime chat", func(a string) bool { return LarkAgentAllowed(a, true, true) }, []string{"", "claude", "codex", "agy", "omp", "cursor", "pi", "future"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, agent := range []string{"", "claude", "codex", "agy", "omp", "traex", "cursor", "pi", "future"} {
				if tc.allowed(agent) != slices.Contains(tc.agents, agent) {
					t.Errorf("unexpected eligibility for %q", agent)
				}
			}
		})
	}
}
