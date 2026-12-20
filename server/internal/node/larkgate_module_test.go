package node

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/larkgateport"
)

// needsLarkGate skips tests of Feishu/Lark-specific lark-cli gate rules when the build leaves out the lark module
// (-tags persona_without_lark or -tags persona_core_only).
func needsLarkGate(t testing.TB) {
	t.Helper()
	if larkgateport.Get(moduleswitch.Set{}) == nil {
		t.Skip("built without the lark module (internal/node/larkgateport)")
	}
}

// needsLarkGateForCommand skips only subtests whose command exercises lark-cli when the lark module is absent, so
// generic CommandGate and dynamic-command cases continue to run in persona_without_lark and persona_core_only builds.
func needsLarkGateForCommand(t testing.TB, command string) {
	t.Helper()
	if larkgateport.Get(moduleswitch.Set{}) != nil {
		return
	}
	for _, needle := range []string{"lark-cli", `lark\-cli`, "lark-c?i", "lark-{cli", "lark''-cli", `lark""-cli`, `lark-c\li`} {
		if strings.Contains(command, needle) {
			t.Skip("built without the lark module (internal/node/larkgateport)")
		}
	}
}

func larkCLIActor(args []string) string {
	if r := larkGateRules(); r != nil {
		return r.ActorLabel(args)
	}
	return ""
}

// TestOpenAPIIMHTTPWriteRequiresConfirmationWithoutLark keeps the OpenAPI IM write boundary in core.
// This test runs in every build tag matrix, so it also covers builds that exclude the lark module entirely.

// TestLarkGateDisabledDegradesCleanly verifies that with the lark module switched off (or omitted by build tags),
// generic proto.CommandGate rules and boundaries keep working identically while lark-cli calls fail closed.
