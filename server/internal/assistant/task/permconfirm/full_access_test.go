package permconfirm_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/task/permconfirm"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A Claude Code launcher hosted by herdr that reaches the hub with a listed permission set (a hub-side launcher
// entry for the computer) still takes Full access: Claude Code's modes are fixed and its start ignores a list, so the
// confirmation check must not narrow them. A runtime agent's list still narrows it.
func TestSupportsConfirmedModeHerdrClaudeIgnoresListedModes(t *testing.T) {
	listed := proto.PermissionModeSetOf(proto.ModeDefault, "acceptEdits", proto.ModePlan)
	launch := assistantwire.ResolvedLaunchWire{LegacyLauncher: "claude", Runtime: "claude", Host: proto.EngineHerdr}
	claude := models.StartAgent{Agent: "claude", Snapshot: "claude", Source: "zshrc", PermissionModes: listed}
	for _, mode := range []string{proto.ModeDefault, "acceptEdits", "auto", proto.ModeBypass} {
		if !permconfirm.SupportsConfirmedMode(proto.EngineHerdr, launch, claude, mode) {
			t.Errorf("herdr Claude Code with a listed set refused %s", mode)
		}
	}
	codex := models.StartAgent{Agent: "codex", Snapshot: "codex", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf(proto.ModeDefault)}
	if permconfirm.SupportsConfirmedMode(proto.EngineHerdr, assistantwire.ResolvedLaunchWire{LegacyLauncher: "codex", Host: proto.EngineHerdr}, codex, proto.ModeBypass) {
		t.Error("a Codex launcher whose list lacks bypassPermissions was offered Full access")
	}

	var p assistantwire.TaskPermissionPreview
	permconfirm.EvaluateResolvedPermission(&p, "mac", proto.EngineHerdr, launch, claude, false, false, proto.ModeBypass, "full", "", "", "", "",
		nil, func() string { return proto.ModeDefault }, func() bool { return false })
	if p.Reason != "" || p.Effective != proto.ModeBypass {
		t.Fatalf("herdr Claude Code Full access preview = %+v, want effective %s and no reason", p, proto.ModeBypass)
	}
}

// task_plan's refusal names the capabilities the target takes, and refuses only an unsupported preview.
func TestRefuseUnstartableNamesAcceptedCapabilities(t *testing.T) {
	for _, reason := range []string{"", "unverified", "readonly", "blocked_dependency"} {
		if err := permconfirm.RefuseUnstartable(assistantwire.TaskPermissionPreview{Reason: reason}); err != nil {
			t.Fatalf("reason %q refused: %v", reason, err)
		}
	}
	p := assistantwire.TaskPermissionPreview{Reason: "unsupported", Requested: proto.ModeDefault, Machine: "box", Launcher: "codex",
		Agent: "codex", AllowedModes: []string{proto.ModeBypass}}
	err := permconfirm.RefuseUnstartable(p)
	if err == nil || !strings.Contains(err.Error(), "full (bypassPermissions)") || !strings.Contains(err.Error(), "capability=workspace") ||
		!strings.Contains(err.Error(), "box") {
		t.Fatalf("refusal = %v, want the machine, the asked capability and the accepted ones", err)
	}
	p.AllowedModes = []string{proto.ModeDefault, "acceptEdits", proto.ModeBypass}
	if err := permconfirm.RefuseUnstartable(p); err == nil || !strings.Contains(err.Error(), "workspace (default, acceptEdits), full (bypassPermissions)") {
		t.Fatalf("refusal = %v, want modes grouped by capability", err)
	}
	p.AllowedModes = nil
	if err := permconfirm.RefuseUnstartable(p); err == nil || !strings.Contains(err.Error(), "any permission mode") {
		t.Fatalf("refusal with no modes = %v", err)
	}
	if err := permconfirm.RefuseUnstartablePlan(2, false, func(int) assistantwire.TaskPermissionPreview { return p }); err != nil {
		t.Fatalf("a plan that starts by itself was refused: %v", err)
	}
	if err := permconfirm.RefuseUnstartablePlan(2, true, func(i int) assistantwire.TaskPermissionPreview {
		if i == 0 {
			return assistantwire.TaskPermissionPreview{}
		}
		return p
	}); err == nil || !strings.HasPrefix(err.Error(), "task 2: ") {
		t.Fatalf("card plan refusal = %v, want task 2 named", err)
	}
}
