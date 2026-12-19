package toolfold

import "testing"

// TestResolveSceneTable pins the pure scene derivation the assistant adapter uses (supervisor review item 1):
// guest wins; non-assistant sessions are Agent unless they hold the leader plan/review pair; assistant sessions
// map the tool-set/aside/role/space facts in the design's precedence order.
func TestResolveSceneTable(t *testing.T) {
	agentNames := []string{"report_to_supervisor", "todo_decisions", "todo_decision_add", "todo_bind_thread"}
	agentLeaderNames := append(slicesClone(agentNames), "task_plan", "task_review")
	cases := []struct {
		name                    string
		guest, assistant, aside bool
		toolSet, role, space    string
		names                   []string
		want                    Scene
	}{
		{"guest flag", true, true, false, "", "main", "", nil, SceneGuest},
		{"guest resolved by the adapter (node flag or manager record)", true, true, false, "", "main", "", nil, SceneGuest},
		{"plain agent", false, false, false, "", "", "", agentNames, SceneAgent},
		{"agent with leader pair", false, false, false, "", "", "", agentLeaderNames, SceneAgentLeader},
		{"agent with only plan", false, false, false, "", "", "", append(slicesClone(agentNames), "task_plan"), SceneAgent},
		{"supervise tool set", false, true, false, "supervise", "main", "", nil, SceneBackground},
		{"aside tool set", false, true, false, "aside", "ordinary", "", nil, SceneAside},
		{"aside listing fact", false, true, true, "", "ordinary", "", nil, SceneAside},
		{"leader role", false, true, false, "", "leader", "", nil, SceneLeader},
		{"background role", false, true, false, "", "background", "", nil, SceneBackground},
		{"main role", false, true, false, "", "main", "", nil, SceneMain},
		{"space caller", false, true, false, "", "ordinary", "space-1", nil, SceneSpace},
		{"ordinary default", false, true, false, "", "ordinary", "", nil, SceneOrdinary},
		{"unknown role falls through to ordinary", false, true, false, "", "weird", "", nil, SceneOrdinary},
		{"space wins over ordinary role", false, true, false, "", "ordinary", "sp", nil, SceneSpace},
		{"supervise wins over main role", false, true, false, "supervise", "main", "", nil, SceneBackground},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveScene(tc.guest, tc.assistant, tc.aside, tc.toolSet, tc.role, tc.space, tc.names)
			if got != tc.want {
				t.Fatalf("ResolveScene = %q, want %q", got.Name(), tc.want.Name())
			}
		})
	}
}

func slicesClone(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}
