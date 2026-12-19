package toolfold

import "testing"

// TestSensitivityClosedSet pins the class values and their ordering/string forms.
func TestSensitivityClosedSet(t *testing.T) {
	if SensitivityNormal.Level() != 0 || SensitivityOutward.Level() != 1 || SensitivityHigh.Level() != 2 {
		t.Fatal("sensitivity levels must order normal < outward < high")
	}
	for _, s := range []Sensitivity{SensitivityNormal, SensitivityOutward, SensitivityHigh} {
		if !s.Valid() || s.String() == "" {
			t.Fatalf("class %v invalid", s)
		}
	}
	// The zero value is the default Normal class (SensitivityNormal is iota 0), as the design specifies.
	var zero Sensitivity
	if zero != SensitivityNormal || !zero.Valid() || zero.String() != "normal" {
		t.Fatalf("zero Sensitivity = %s valid=%v, want Normal", zero.String(), zero.Valid())
	}
}

// TestSensitivityOfDeclarationPrecedence checks the exact built-in table plus the manifest callback composition.
func TestSensitivityOfDeclarationPrecedence(t *testing.T) {
	// No callback: built-in table only.
	if got := SensitivityOf("secret_run", nil); got != SensitivityHigh {
		t.Fatalf("secret_run without declaration = %s, want high", got)
	}
	if got := SensitivityOf("mail_send", nil); got != SensitivityNormal {
		t.Fatalf("mail_send without declaration = %s, want normal (outward is declared by manifests later)", got)
	}
	// A manifest declaration can raise an extension tool to high.
	declared := func(name string) Sensitivity {
		if name == "ext_vault_read" {
			return SensitivityHigh
		}
		if name == "ext_mail_send" {
			return SensitivityOutward
		}
		return SensitivityNormal
	}
	if got := SensitivityOf("ext_vault_read", declared); got != SensitivityHigh {
		t.Fatalf("declared high = %s", got)
	}
	if got := SensitivityOf("ext_mail_send", declared); got != SensitivityOutward {
		t.Fatalf("declared outward = %s", got)
	}
	// A declaration can never downgrade a built-in high-sensitivity name.
	down := func(string) Sensitivity { return SensitivityNormal }
	if got := SensitivityOf("computer_run", down); got != SensitivityHigh {
		t.Fatalf("built-in high-sensitivity tool downgraded by declaration: %s", got)
	}
	// An invalid callback value is ignored.
	bad := func(string) Sensitivity { return Sensitivity{} }
	if got := SensitivityOf("ext_x", bad); got != SensitivityNormal {
		t.Fatalf("invalid declaration must be ignored, got %s", got)
	}
}

// TestDefaultExcludedMatrix pins the #23568 design's scene x sensitivity matrix.
func TestDefaultExcludedMatrix(t *testing.T) {
	excludedScenes := []Scene{SceneOrdinary, SceneSpace, SceneAgent, SceneAgentLeader, SceneAside}
	keptScenes := []Scene{SceneMain, SceneLeader, SceneBackground, SceneGuest}
	for _, scene := range AllScenes() {
		if DefaultExcluded(scene, SensitivityNormal) {
			t.Errorf("%s: normal must never be excluded by default", scene.Name())
		}
		if DefaultExcluded(scene, SensitivityOutward) {
			t.Errorf("%s: outward must never be excluded by default", scene.Name())
		}
	}
	for _, scene := range excludedScenes {
		if !DefaultExcluded(scene, SensitivityHigh) {
			t.Errorf("%s: high-sensitivity tools must be excluded by default", scene.Name())
		}
	}
	for _, scene := range keptScenes {
		if DefaultExcluded(scene, SensitivityHigh) {
			t.Errorf("%s: high-sensitivity tools are folded-but-discoverable, not excluded by default", scene.Name())
		}
	}
}

// TestNormalizeSensitiveMode pins the settings enum validation the assistant setter delegates to.
func TestNormalizeSensitiveMode(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", SensitiveModeExclude, true},
		{"exclude", SensitiveModeExclude, true},
		{"fold", SensitiveModeFold, true},
		{"EXCLUDE", "", false},
		{"off", "", false},
		{"anything", "", false},
	}
	for _, tc := range cases {
		got, ok := NormalizeSensitiveMode(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Errorf("NormalizeSensitiveMode(%q) = (%q,%v), want (%q,%v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}
