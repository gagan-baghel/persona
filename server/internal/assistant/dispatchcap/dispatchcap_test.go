package dispatchcap

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestWorkspaceReceipt(t *testing.T) {
	r := &assistantwire.ResolvedLaunchWire{Capability: "workspace", LegacyMode: "acceptEdits"}
	if got := EchoTask(r, ""); got != Echo("workspace", "acceptEdits") {
		t.Fatal(got)
	}
	if got := EchoTask(r, "plan"); got != Echo("workspace", "plan") {
		t.Fatal(got)
	}
}

func TestEcho(t *testing.T) {
	cases := []struct {
		name             string
		capability, mode string
		want             string
	}{
		{"both", "readonly", "plan", " [capability=readonly, permission_mode=plan]"},
		{"capability only", "workspace", "", " [capability=workspace]"},
		{"mode only", "", "default", " [permission_mode=default]"},
		{"neither", "", "", ""},
		{"trims", "  full ", " bypassPermissions ", " [capability=full, permission_mode=bypassPermissions]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Echo(tc.capability, tc.mode); got != tc.want {
				t.Fatalf("Echo(%q,%q) = %q, want %q", tc.capability, tc.mode, got, tc.want)
			}
		})
	}
}

func TestCallerNamedMode(t *testing.T) {
	for _, mode := range []string{"plan", "default", "acceptEdits", "auto", "dontAsk", "bypassPermissions"} {
		if !CallerNamedMode(mode) {
			t.Errorf("CallerNamedMode(%q) = false, want true", mode)
		}
	}
	for _, mode := range []string{"", "  ", "readonly", "workspace", "bypass", "PLAN", "unknown"} {
		if CallerNamedMode(mode) {
			t.Errorf("CallerNamedMode(%q) = true, want false", mode)
		}
	}
}

func TestFailClosedReadonly(t *testing.T) {
	if !FailClosedReadonly(true) {
		t.Error("prompt-only/unsupported readonly must fail closed")
	}
	if FailClosedReadonly(false) {
		t.Error("strong-enforced readonly must proceed")
	}
}

func TestExplicitCallerPermission(t *testing.T) {
	blank := "   "
	named := "plan"
	for _, p := range []*string{nil, &blank} {
		if ExplicitCallerPermission(p) {
			t.Errorf("ExplicitCallerPermission(%v) = true, want false", p)
		}
	}
	if !ExplicitCallerPermission(&named) {
		t.Error("ExplicitCallerPermission(&\"plan\") = false, want true")
	}
}

func TestEchoLaunchPermission(t *testing.T) {
	cases := []struct {
		name             string
		params           map[string]any
		capability, mode string
		want             string
	}{
		{"params mode wins", map[string]any{"permission_mode": "acceptEdits"}, "readonly", "plan", " [capability=readonly, permission_mode=acceptEdits]"},
		{"missing params falls back", map[string]any{}, "readonly", "plan", " [capability=readonly, permission_mode=plan]"},
		{"wrong type falls back", map[string]any{"permission_mode": 7}, "full", "default", " [capability=full, permission_mode=default]"},
		{"nil params", nil, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EchoLaunchPermission(tc.params, tc.capability, tc.mode); got != tc.want {
				t.Fatalf("EchoLaunchPermission = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkspaceSettlement(t *testing.T) {
	r := assistantwire.ResolvedLaunchWire{Capability: "workspace", Runtime: "claude", LegacyMode: "acceptEdits"}
	for _, source := range []string{"explicit", "preset", "space_default"} {
		r.Sources.Capability = source
		request, want := "", ""
		if source == "explicit" {
			request, want = "workspace", "acceptEdits"
		}
		if got := TaskWorkspaceMode(request, r, nil, false); got != want {
			t.Errorf("%s: %q", source, got)
		}
		if got := TaskWorkspaceMode(request, r, nil, true); got != "" {
			t.Errorf("overrode read-only with %s", got)
		}
	}
}

func TestOnlyNativePermissionClaims(t *testing.T) {
	for _, ix := range []proto.Interaction{
		{Kind: proto.IxPlan}, {Kind: proto.IxPermission, Agent: "codex"}, {Kind: proto.IxPermission, OutwardWrite: true}, {Kind: proto.IxPermission, GatedCommand: &proto.GatedCommandSummary{}}, {Kind: proto.IxPermission, MCPServerName: "external"},
	} {
		ix.ToolName, ix.LoopPathsVerified, ix.WorkspaceWriteVerified = "Bash", true, true
		if loop, write := NativeClaims(ix); loop || write {
			t.Fatalf("trusted external claim: %+v", ix)
		}
	}
}
