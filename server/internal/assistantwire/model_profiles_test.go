package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDelegationModeCanonicalAndSerialized(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", true},
		{"prefer", "", true},
		{" prefer ", "", true},
		{"always", DelegationModeAlways, true},
		{" always ", DelegationModeAlways, true},
		{"sometimes", "", false},
	} {
		got, ok := CanonicalDelegationMode(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("CanonicalDelegationMode(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if got := (ModelTier{}).Delegation(); got != DelegationModePrefer {
		t.Errorf("default delegation = %q, want prefer", got)
	}
	if got := (ModelTier{DelegationMode: DelegationModeAlways}).Delegation(); got != DelegationModeAlways {
		t.Errorf("always delegation = %q", got)
	}
	raw, err := json.Marshal(ModelTier{Launcher: "claude"})
	if err != nil || strings.Contains(string(raw), "delegation_mode") || strings.Contains(string(raw), "readonly") {
		t.Fatalf("default tier serialization changed: %s (%v)", raw, err)
	}
	raw, err = json.Marshal(ModelTier{Launcher: "claude", DelegationMode: DelegationModeAlways, Readonly: true})
	if err != nil || !strings.Contains(string(raw), `"delegation_mode":"always"`) || !strings.Contains(string(raw), `"readonly":true`) {
		t.Fatalf("opt-in role contract serialization: %s (%v)", raw, err)
	}
	tier := ModelTier{Launcher: "claude", DelegationMode: DelegationModePrefer, Readonly: true}
	tier.Normalize()
	if tier.DelegationMode != "" || !tier.Readonly {
		t.Fatalf("normalized role contract = %+v", tier)
	}
}

func TestOnKeepsTheRoleContract(t *testing.T) {
	role := ModelTier{Launcher: "claude", Model: "m0", DelegationMode: DelegationModeAlways, Readonly: true,
		DisplayName: "Guarded", Description: "Reads only"}
	on := role.On(TierCandidate{Launcher: "codex", Model: "m1"})
	if !on.Readonly || on.DelegationMode != DelegationModeAlways || on.DisplayName != "Guarded" || on.Launcher != "codex" {
		t.Fatalf("candidate pick dropped the role contract: %+v", on)
	}
	if role.Equal(ModelTier{Launcher: "claude", Model: "m0"}) {
		t.Fatal("Equal ignored the role contract")
	}
}
