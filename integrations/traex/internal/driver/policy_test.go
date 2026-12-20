package driver

import (
	"testing"

	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"
)

func TestPolicyForModePlanIsReadOnly(t *testing.T) {
	for _, mode := range []string{"plan", "read-only", "readonly"} {
		spec := policyForMode(mode)
		if spec.sandbox == nil || spec.sandbox.Type != "readOnly" {
			t.Fatalf("%s: sandbox = %+v, want readOnly", mode, spec.sandbox)
		}
		if spec.approval != "never" {
			t.Fatalf("%s: approval = %q, want never", mode, spec.approval)
		}
		if spec.sandbox.NetworkAccess == nil || !*spec.sandbox.NetworkAccess {
			t.Fatalf("%s: readOnly should keep network access true", mode)
		}
	}
}

func TestPolicyForModeAllModes(t *testing.T) {
	cases := []struct {
		mode       string
		approval   string
		sandboxTyp string
	}{
		{"auto", "on-request", "workspaceWrite"},
		{"bypassPermissions", "never", "dangerFullAccess"},
		{"bypass", "never", "dangerFullAccess"},
		{"default", "untrusted", "workspaceWrite"},
		{"acceptEdits", "untrusted", "workspaceWrite"},
		{"", "untrusted", "workspaceWrite"},
		{"unknown-future-mode", "untrusted", "workspaceWrite"},
	}
	for _, tc := range cases {
		spec := policyForMode(tc.mode)
		if spec.approval != tc.approval {
			t.Errorf("mode %q approval = %q want %q", tc.mode, spec.approval, tc.approval)
		}
		if spec.sandbox == nil || spec.sandbox.Type != tc.sandboxTyp {
			t.Errorf("mode %q sandbox = %+v want %q", tc.mode, spec.sandbox, tc.sandboxTyp)
		}
	}
}

func TestPolicySandboxWireShape(t *testing.T) {
	// The wire type must be the camelCase app-server vocabulary pinned by the
	// SDK params tests, not the kebab rollout spelling.
	spec := policyForMode("plan")
	if spec.sandbox == nil {
		t.Fatal("plan must carry a sandbox policy")
	}
	if spec.sandbox.Type != "readOnly" {
		t.Fatalf("sandbox type = %q, want readOnly", spec.sandbox.Type)
	}
}

// TestRound2ModeStringNormalizesAliases pins the P1-4 root cause: the closed
// permission-mode parser must never receive a legacy alias, because it stores
// "" and the next mode-less turn silently falls back to workspace-write.
func TestRound2ModeStringNormalizesAliases(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"readonly", "plan"},
		{"read-only", "plan"},
		{"Readonly", "plan"},
		{" READ-ONLY ", "plan"},
		{"READONLY", "plan"},
		{"bypass", "bypassPermissions"},
		{"Bypass", "bypassPermissions"},
		// Canonical camelCase tokens pass through verbatim (case-sensitive).
		{"plan", "plan"},
		{"auto", "auto"},
		{"default", "default"},
		{"acceptEdits", "acceptEdits"},
		{"bypassPermissions", "bypassPermissions"},
		// Unknown tokens normalize to the closed zero value rather than an
		// unrecognized free-form string.
		{"not-a-real-mode", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := modeString(tc.in); got != tc.want {
			t.Errorf("modeString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestRound2PersistedAliasKeepsReadOnlyOnNextTurn reproduces the P1-4 failure
// chain at the state layer: a readonly start/modes call persists the canonical
// token, and a later mode-less turn resolves its policy from that token.
func TestRound2PersistedAliasKeepsReadOnlyOnNextTurn(t *testing.T) {
	d, _ := newHandlerTestDriver(t)
	sid := "round2-mode-alias"
	st := d.stateFor(sid)

	// handleStart/handleModes persist through modeString.
	d.mu.Lock()
	st.Mode = modeString("readonly")
	d.mu.Unlock()

	// The first turn itself used the raw alias for policyForMode; the second
	// turn has no mode field and reads st.Mode (see handleSend).
	first := policyForMode("readonly")
	second := policyForMode(st.Mode)
	for label, spec := range map[string]policySpec{"first": first, "later": second} {
		if spec.approval != "never" {
			t.Errorf("%s turn approval = %q, want never", label, spec.approval)
		}
		if spec.sandbox == nil || spec.sandbox.Type != "readOnly" {
			t.Errorf("%s turn sandbox = %+v, want readOnly", label, spec.sandbox)
		}
	}

	// The snapshot row must expose the canonical plan token, not an empty
	// string that clients would render as the default mode.
	if got := runtimesdk.DriverPermissionMode(st.Mode); got != runtimesdk.DriverPermissionModePlan {
		t.Fatalf("persisted mode = %q, want plan", st.Mode)
	}
}

// TestRound3PolicyForModeNormalizesCaseAliases pins the Round-3 P1:
// policyForMode must normalize before its switch, so every case/alias spelling
// yields the readOnly sandbox on the FIRST turn (handleStart passes the raw
// wire mode straight into policyForMode), not only after persistence.
func TestRound3PolicyForModeNormalizesCaseAliases(t *testing.T) {
	for _, mode := range []string{
		"READONLY", "Readonly", "readOnly", "ReadOnly",
		"readonly", "read-only", "READ-ONLY", " ReadOnly ",
	} {
		spec := policyForMode(mode)
		if spec.approval != "never" {
			t.Errorf("policyForMode(%q) approval = %q, want never", mode, spec.approval)
		}
		if spec.sandbox == nil || spec.sandbox.Type != "readOnly" {
			t.Errorf("policyForMode(%q) sandbox = %+v, want readOnly (first turn must not fall back to workspaceWrite)", mode, spec.sandbox)
		}
	}

	// The normalized canonical token and the bypass alias stay consistent.
	if spec := policyForMode("BYPASS"); spec.sandbox == nil || spec.sandbox.Type != "dangerFullAccess" {
		t.Errorf("policyForMode(BYPASS) = %+v, want dangerFullAccess", spec.sandbox)
	}
}
