package agentexec_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
)

func TestWorkAgentForFamily(t *testing.T) {
	cases := []struct {
		family  agentexec.Family
		herdr   agentexec.Family
		program string
		ok      bool
	}{
		{agentexec.FamilyPi, agentexec.FamilyPi, "pi", true},
		{agentexec.FamilyCursor, agentexec.FamilyCursor, agentexec.CursorProgram, true},
		{agentexec.FamilyAgy, agentexec.FamilyAgy, "agy", true},
		{agentexec.FamilyClaude, "", "", false},
		{agentexec.FamilyCodex, "", "", false},
		{agentexec.FamilyTraex, "", "", false},
		{agentexec.FamilyOmp, "", "", false},
		{agentexec.Family("grok"), "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		t.Run(string(tc.family), func(t *testing.T) {
			got, ok := agentexec.WorkAgentForFamily(tc.family)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if got.Herdr != tc.herdr || got.Program != tc.program {
				t.Fatalf("got %+v, want herdr=%q program=%q", got, tc.herdr, tc.program)
			}
		})
	}
}

func TestSupportsEngineSwitch(t *testing.T) {
	for _, f := range []agentexec.Family{agentexec.FamilyClaude, agentexec.FamilyCodex, agentexec.FamilyAgy} {
		if !agentexec.SupportsEngineSwitch(f) {
			t.Errorf("%q should support engine switch", f)
		}
	}
	for _, f := range []agentexec.Family{agentexec.FamilyPi, agentexec.FamilyCursor, agentexec.FamilyTraex, agentexec.FamilyOmp, agentexec.Family("grok"), ""} {
		if agentexec.SupportsEngineSwitch(f) {
			t.Errorf("%q should not support engine switch", f)
		}
	}
}
