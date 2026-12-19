package capabilityadapt

import "testing"

func TestResolvedLevelIsTheSingleTruth(t *testing.T) {
	cases := []struct {
		name       string
		capability string
		legacyMode string
		wantLevel  string
	}{
		{"canonical readonly wins over legacy bypass", "readonly", "bypassPermissions", levelReadonly},
		{"canonical workspace wins over legacy plan", "workspace", "plan", levelWorkspace},
		{"canonical full", "full", "default", levelFull},
		{"empty capability falls back to plan legacy", "", "plan", levelWorkspace},
		{"empty capability falls back to default legacy", "", "default", levelWorkspace},
		{"empty capability falls back to bypass legacy", "", "bypassPermissions", levelFull},
		{"unknown capability falls back to legacy", "read-only", "plan", levelWorkspace},
		{"nothing resolved tells no level", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvedLevel(tc.capability, tc.legacyMode)
			if got.Level != tc.wantLevel {
				t.Fatalf("ResolvedLevel(%q, %q).Level = %q, want %q", tc.capability, tc.legacyMode, got.Level, tc.wantLevel)
			}
		})
	}
}

// TestResolvedReadonlyDecidesPlanExitBeforeACard pins the read-only equivalence: a readonly truth persisted by any
// dispatch entry feeds the same Rule the task_plan path used to be the only one to reach.
func TestResolvedReadonlyDeniesPlanExit(t *testing.T) {
	level := ResolvedLevel("readonly", "bypassPermissions").Level
	r := Rule(level, kindPlan, "ExitPlanMode", false, false)
	if r.Verdict != verdictDeny || r.Reason != reasonReadonlyPlanExit {
		t.Fatalf("readonly plan rule = %+v, want deny/%s", r, reasonReadonlyPlanExit)
	}
}
