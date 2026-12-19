package driver

import (
	"strings"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"
)

// policySpec is the canonical Persona mode -> Codex-family app-server policy
// mapping. It mirrors server/internal/node/codex_capability.go so the TRAE
// driver enforces the same sandbox/approval semantics as the core Codex node.
type policySpec struct {
	approval string
	sandbox  *appserver.SandboxPolicy
}

// boolPtr is a local helper for the optional networkAccess wire field.
func boolPtr(v bool) *bool { return &v }

// policyForMode resolves a Persona permission mode (or its legacy aliases and
// case spellings) to the thread/turn approval policy and sandbox policy. The
// mode is normalized through modeString at this boundary so the first
// handleStart/startTurn call and every later mode-less turn resolve identically
// (a raw "READONLY"/"readOnly" must not fall through to workspace-write on the
// first turn). The zero value and the legacy default/acceptEdits modes keep the
// historical untrusted workspace-write semantics; plan is strictly read-only and
// bypassPermissions is full access.
func policyForMode(mode string) policySpec {
	switch modeString(mode) {
	case string(runtimesdk.DriverPermissionModePlan):
		// Read-only turns must carry the readOnly sandbox on BOTH thread/start
		// and turn/start. Approval is never needed because writes are denied by
		// the sandbox itself; approvalPolicy "on-request" alone would still
		// permit writes and must not be used for plan.
		return policySpec{
			approval: "never",
			sandbox:  &appserver.SandboxPolicy{Type: "readOnly", NetworkAccess: boolPtr(true)},
		}
	case string(runtimesdk.DriverPermissionModeAuto):
		return policySpec{
			approval: "on-request",
			sandbox:  &appserver.SandboxPolicy{Type: "workspaceWrite", NetworkAccess: boolPtr(false)},
		}
	case string(runtimesdk.DriverPermissionModeBypass):
		return policySpec{
			approval: "never",
			sandbox:  &appserver.SandboxPolicy{Type: "dangerFullAccess"},
		}
	default:
		// default / acceptEdits / "" preserve the legacy network-open
		// workspace-write behaviour.
		return policySpec{
			approval: "untrusted",
			sandbox:  &appserver.SandboxPolicy{Type: "workspaceWrite", NetworkAccess: boolPtr(true)},
		}
	}
}

// modeString normalizes a wire permission mode to its canonical Persona
// value. Legacy kebab/alias spellings that policyForMode accepts must map to
// the same closed canonical token, otherwise the closed parser stores "" and
// later mode-less turns silently fall back to workspace-write.
func modeString(mode string) string {
	// Only legacy spellings need rewriting; canonical camelCase tokens must
	// reach the closed parser verbatim (it is case-sensitive).
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "readonly", "read-only":
		return string(runtimesdk.DriverPermissionModePlan)
	case "bypass":
		return string(runtimesdk.DriverPermissionModeBypass)
	}
	return string(runtimesdk.ParseDriverPermissionMode(mode))
}
