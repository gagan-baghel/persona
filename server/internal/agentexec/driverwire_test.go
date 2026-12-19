package agentexec_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/builtin"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDriverDescriptorAcceptsEffort(t *testing.T) {
	cases := []struct {
		family string
		effort string
		want   bool
	}{
		{"claude", "", true},
		{"claude", "high", true},
		{"claude", "auto", true},
		{"claude", "ultra", false}, // Claude's list stops at max
		{"codex", "ultra", true},
		{"codex", "auto", true},
		{"codex", "bogus", false},
		{"agy", "high", true},
		{"agy", "auto", false}, // agy's ACP vocabulary has no auto
		{"traex", "ultra", true},
		{"traex", "auto", false},
		{"cursor", "ultra", true}, // no descriptor: the builtin fallback keeps codex words
		{"cursor", "auto", false},
		{"not-a-family", "high", true}, // fallback: unknown keeps the claude-compatible default
		{"not-a-family", "auto", true},
	}
	for _, tc := range cases {
		if got := builtin.EffortSupported(tc.family, tc.effort); got != tc.want {
			t.Errorf("EffortSupported(%q,%q) = %v, want %v", tc.family, tc.effort, got, tc.want)
		}
	}
}

func TestDriverDescriptorToWireProjectsEveryBlock(t *testing.T) {
	for _, d := range builtin.Descriptors() {
		w := d.ToWire()
		if w.Family != proto.DriverFamily(d.Identity.Family) {
			t.Errorf("%s: wire family %q", d.Identity.Family, w.Family)
		}
		if w.DisplayName != d.Presentation.DisplayName {
			t.Errorf("%s: display name %q", d.Identity.Family, w.DisplayName)
		}
		if w.Uses == nil || w.Behaviors == nil || w.Runtime == nil || w.Dispatch == nil || w.Takeover == nil {
			t.Fatalf("%s: a capability block is nil: %+v", d.Identity.Family, w)
		}
		if w.Icon == nil || w.Icon.Key != d.Presentation.Icon.Key {
			t.Errorf("%s: icon not projected: %+v", d.Identity.Family, w.Icon)
		}
		// The wire DTO must marshal and the family stay a closed enum on decode.
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatalf("%s: marshal: %v", d.Identity.Family, err)
		}
		var back proto.DriverDescriptorWire
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatalf("%s: unmarshal: %v", d.Identity.Family, err)
		}
		if back.Family != w.Family || back.DisplayName != w.DisplayName {
			t.Errorf("%s: round trip changed identity: %+v / %+v", d.Identity.Family, back, w)
		}
	}
}

func TestWireForFamilyLeavesUnknownNil(t *testing.T) {
	if w := builtin.WireForFamily("claude"); w == nil || w.Family != proto.DriverFamilyClaude {
		t.Fatalf("claude wire = %+v", w)
	}
	if w := builtin.WireForFamily("totally-unknown-driver"); w != nil {
		t.Fatalf("unknown family must project nil, got %+v", w)
	}
	// An alias resolves to the canonical descriptor.
	if w := builtin.WireForFamily("trae-cli"); w == nil || w.Family != proto.DriverFamilyTraex {
		t.Fatalf("trae-cli alias wire = %+v", w)
	}
}
