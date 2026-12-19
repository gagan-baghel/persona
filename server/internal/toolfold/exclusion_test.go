package toolfold

import (
	"testing"
)

// TestToolFoldingEnabledDefaultOn pins the default-on behavior: an unset switch means folding on for existing
// installations; only an explicit false is the byte-identical rollback; explicit true stays on.
func TestToolFoldingEnabledDefaultOn(t *testing.T) {
	var nilPtr *bool
	if !ToolFoldingEnabled(nilPtr) {
		t.Fatal("unset assistant.tool_folding must default to on")
	}
	on, off := true, false
	if !ToolFoldingEnabled(&on) {
		t.Error("explicit true must be on")
	}
	if ToolFoldingEnabled(&off) {
		t.Error("explicit false must be the clean rollback (off)")
	}
}

// TestParseSensitivity pins the manifest field vocabulary and its default.
func TestParseSensitivity(t *testing.T) {
	cases := []struct {
		raw  string
		want Sensitivity
		ok   bool
	}{
		{"", SensitivityNormal, true},
		{"normal", SensitivityNormal, true},
		{"outward", SensitivityOutward, true},
		{"high", SensitivityHigh, true},
		{"HIGH", Sensitivity{}, false},
		{"critical", Sensitivity{}, false},
		{"", SensitivityNormal, true},
	}
	for _, tc := range cases {
		got, ok := ParseSensitivity(tc.raw)
		if ok != tc.ok {
			t.Errorf("ParseSensitivity(%q) ok=%v, want %v", tc.raw, ok, tc.ok)
			continue
		}
		if ok && got != tc.want {
			t.Errorf("ParseSensitivity(%q) = %s, want %s", tc.raw, got, tc.want)
		}
	}
}

// highDecl marks one synthetic extension credential tool high, mirroring a manifest declaration.
func highDecl(name string) Sensitivity {
	if name == "ext_vault_read" {
		return SensitivityHigh
	}
	return SensitivityNormal
}

// TestBaselineDeniedSceneMatrix is the list/search/call policy matrix in the pure library:
// Ordinary/Space/Agent (and the design's AgentLeader/Aside) deny built-in and declared
// high-sensitivity tools by default; Main/Leader keep high-sensitivity tools
// folded-and-discoverable; Normal/Outward are never baseline-denied; the fold mode is the fallback;
// an explicit allowlist grant overrides the scene default.
func TestBaselineDeniedSceneMatrix(t *testing.T) {
	sensitiveBuiltin := "secret_run"
	sensitiveDeclared := "ext_vault_read"
	normal := "todo_list"

	denyScenes := []Scene{SceneOrdinary, SceneSpace, SceneAgent, SceneAgentLeader, SceneAside}
	keepScenes := []Scene{SceneMain, SceneLeader, SceneBackground, SceneGuest}

	for _, scene := range denyScenes {
		if !BaselineDenied(scene, SensitiveModeExclude, sensitiveBuiltin, nil, nil) {
			t.Errorf("%s: built-in high-sensitivity tool must be baseline-denied in exclude mode", scene.Name())
		}
		if !BaselineDenied(scene, "", sensitiveBuiltin, nil, nil) { // empty mode resolves to the default exclude
			t.Errorf("%s: empty mode must resolve to exclude", scene.Name())
		}
		if !BaselineDenied(scene, SensitiveModeExclude, sensitiveDeclared, highDecl, nil) {
			t.Errorf("%s: manifest-declared high-sensitivity tool must be baseline-denied", scene.Name())
		}
		// fold mode: high-sensitivity tools stay in the folded snapshot, discoverable and callable.
		if BaselineDenied(scene, SensitiveModeFold, sensitiveBuiltin, nil, nil) {
			t.Errorf("%s: fold mode must not baseline-exclude high-sensitivity tools", scene.Name())
		}
		// An explicit owner allowlist grant overrides the scene default (the tool stays folded, never core).
		if BaselineDenied(scene, SensitiveModeExclude, sensitiveBuiltin, nil, []string{sensitiveBuiltin}) {
			t.Errorf("%s: explicit allowlist grant must override the high-sensitivity baseline", scene.Name())
		}
		if BaselineDenied(scene, SensitiveModeExclude, sensitiveDeclared, highDecl, []string{sensitiveDeclared}) {
			t.Errorf("%s: allowlist grant must override a declared high-sensitivity baseline", scene.Name())
		}
		// A different allowlisted name does not grant this high-sensitivity tool (intersection semantics).
		if !BaselineDenied(scene, SensitiveModeExclude, sensitiveBuiltin, nil, []string{"other_tool"}) {
			t.Errorf("%s: an unrelated allowlist entry must not override a high-sensitivity tool", scene.Name())
		}
		// Non-high classes are never baseline-denied.
		if BaselineDenied(scene, SensitiveModeExclude, normal, nil, nil) {
			t.Errorf("%s: normal tool must never be baseline-denied", scene.Name())
		}
	}
	for _, scene := range keepScenes {
		if BaselineDenied(scene, SensitiveModeExclude, sensitiveBuiltin, nil, nil) {
			t.Errorf("%s: high-sensitivity tools must remain folded-but-discoverable (not excluded)", scene.Name())
		}
		if BaselineDenied(scene, SensitiveModeExclude, sensitiveDeclared, highDecl, nil) {
			t.Errorf("%s: declared high-sensitivity tool must remain discoverable in this scene", scene.Name())
		}
	}
}

// TestBaselineDeniedBuiltinCannotBeDowngradedByDeclaration pins the stronger-class rule at the baseline layer.
func TestBaselineDeniedBuiltinCannotBeDowngradedByDeclaration(t *testing.T) {
	downgrade := func(string) Sensitivity { return SensitivityNormal }
	if !BaselineDenied(SceneOrdinary, SensitiveModeExclude, "computer_run", downgrade, nil) {
		t.Fatal("a manifest declaration must not downgrade a built-in high-sensitivity name out of the baseline")
	}
}
