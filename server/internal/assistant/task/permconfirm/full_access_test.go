package permconfirm_test

import (
	"errors"
	"slices"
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
	if err := permconfirm.RefuseUnstartable(p); err == nil || !strings.Contains(err.Error(), "default or any other mode capability=workspace allows") {
		t.Fatalf("refusal with no modes = %v", err)
	}
	reviewed := 0
	review := func() (assistantwire.PlanPermissionReview, error) {
		reviewed++
		return assistantwire.PlanPermissionReview{Permissions: []assistantwire.TaskPermissionPreview{p, p}}, nil
	}
	named := func(caps ...string) func(int) string { return func(i int) string { return caps[i] } }
	if err := permconfirm.RefuseUnstartablePlan(false, 2, named("full", "full"), review); err != nil {
		t.Fatalf("a plan that starts by itself was refused: %v", err)
	}
	if err := permconfirm.RefuseUnstartablePlan(true, 2, named("", ""), review); err != nil || reviewed != 0 {
		t.Fatalf("a plan naming no capability was refused (%v) or reviewed %d times", err, reviewed)
	}
	if err := permconfirm.RefuseUnstartablePlan(true, 2, named("", "workspace"), review); err == nil || !strings.HasPrefix(err.Error(), "task 2: ") {
		t.Fatalf("card plan refusal = %v, want task 2, the one that named a capability", err)
	}
	if err := permconfirm.RefuseUnstartablePlan(true, 1, named("full"), func() (assistantwire.PlanPermissionReview, error) {
		return assistantwire.PlanPermissionReview{}, errors.New("review failed")
	}); err != nil {
		t.Fatalf("a failed review refused the plan: %v", err)
	}
}

// The Start card places a task that names no computer, but names a capability, only on one whose launcher can start
// it; nothing is narrowed for a task that names no capability, when no computer is refused, or when every one is.
func TestStartableCandidatesDropsComputersThatCannotStartTheTask(t *testing.T) {
	devices := []assistantwire.Device{{ID: "mac"}, {ID: "box"}, {ID: "spare"}}
	refuse := func(ids ...string) func(string) assistantwire.TaskPermissionPreview {
		return func(id string) assistantwire.TaskPermissionPreview {
			if slices.Contains(ids, id) {
				return assistantwire.TaskPermissionPreview{Reason: "unsupported"}
			}
			return assistantwire.TaskPermissionPreview{Reason: "unverified"}
		}
	}
	got := permconfirm.StartableCandidates("full", &assistantwire.PlacementConstraints{OS: "darwin"}, devices, refuse("mac"))
	if got == nil || got.OS != "darwin" || !slices.Equal(got.CandidateMachines, []string{"box", "spare"}) {
		t.Fatalf("narrowed = %+v, want box and spare with the task's own constraints kept", got)
	}
	got = permconfirm.StartableCandidates("workspace", &assistantwire.PlacementConstraints{CandidateMachines: []string{"mac", "spare"}}, devices, refuse("mac"))
	if !slices.Equal(got.CandidateMachines, []string{"spare"}) {
		t.Fatalf("narrowed own candidates = %v, want spare", got.CandidateMachines)
	}
	if got := permconfirm.StartableCandidates("", nil, devices, refuse("mac")); got != nil {
		t.Fatalf("a task naming no capability was narrowed to %+v", got)
	}
	if got := permconfirm.StartableCandidates("full", nil, devices, refuse()); got != nil {
		t.Fatalf("nothing refused, yet narrowed to %+v", got)
	}
	if got := permconfirm.StartableCandidates("full", nil, devices, refuse("mac", "box", "spare")); got != nil {
		t.Fatalf("every computer refused, yet narrowed to %+v", got)
	}
}
