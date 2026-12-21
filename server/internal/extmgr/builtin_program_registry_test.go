package extmgr

// Test-only wiring for the built-in program -> module ownership seam.
//
// The production composition root (internal/modules/all) registers ego/cua ownership from a build-tag-free file and
// marks computer-use present only in builds that link the module. extmgr's white-box test binary does not link that
// root (and must not import it: Core depends on the neutral seam, not on the composition package), so tests of the
// generic filtering and gating mechanism explicitly register the canonical FULL-build state through
// registerFullComputerUseSeam. This replaces the former package init() that silently ran for every test and masked
// the trimmed-build registration gap; the real per-tag wiring is asserted in internal/modules/all's tag-gated tests.

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/proto"
)

const testComputerUseModule = "computer-use"

// registerFullComputerUseSeam records the ego/cua ownership and the computer-use provider presence exactly as a
// default (full) composition root does. Registration is idempotent; call it from test harness constructors or tests
// that build a manager without the shared harness.
func registerFullComputerUseSeam() {
	builtinext.RegisterBuiltinProgramModule(egoExtensionID, testComputerUseModule)
	builtinext.RegisterBuiltinProgramModule(cuaExtensionID, testComputerUseModule)
	builtinext.RegisterBuiltinProgramModulePresent(testComputerUseModule)
}

// The pure switch/build decision is the part of programModuleOn that depends on the three facts; table-test it so
// the trimmed case (owned but not present) is covered without mutating the process-global registry.
func TestProgramModuleEnabledDecision(t *testing.T) {
	for _, tc := range []struct {
		name       string
		owned      bool
		present    bool
		switchedOn bool
		want       bool
	}{
		{"no owner is core-provided and on", false, false, false, true},
		{"owned and present and on", true, true, true, true},
		{"owned and present but switched off", true, true, false, false},
		{"owned but trimmed out of the build is off even with the default switch", true, false, true, false},
		{"owned and trimmed and switched off stays off", true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := programModuleEnabled(tc.owned, tc.present, tc.switchedOn); got != tc.want {
				t.Fatalf("programModuleEnabled(%v,%v,%v) = %v, want %v",
					tc.owned, tc.present, tc.switchedOn, got, tc.want)
			}
		})
	}
}

// The builtin_handoffs marker separates a modern authoritative empty program list from an old node's omitted field.
func TestModernBuiltinProgramInfoMarker(t *testing.T) {
	if modernBuiltinProgramInfo(proto.NodeInfo{}) {
		t.Fatal("an info without builtin_handoffs must be read as the legacy generation")
	}
	if !modernBuiltinProgramInfo(proto.NodeInfo{BuiltinHandoffs: []string{"imessage"}}) {
		t.Fatal("an info advertising builtin_handoffs must be read as a modern node")
	}
}
