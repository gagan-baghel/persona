package instprep

import (
	"encoding/json"
	"testing"
)

func TestExtensionInstructionsModeValidation(t *testing.T) {
	for _, valid := range []string{"", "inline", "indexed"} {
		if !ValidExtensionInstructionsMode(valid) {
			t.Fatalf("ValidExtensionInstructionsMode(%q) = false, want true", valid)
		}
	}
	for _, bad := range []string{"on", "off", "true", "auto", "INDEXED"} {
		if ValidExtensionInstructionsMode(bad) {
			t.Fatalf("ValidExtensionInstructionsMode(%q) = true, want false", bad)
		}
	}
	if got := NormalizeExtensionInstructionsMode(""); got != ExtensionInstructionsModeInline {
		t.Fatalf("Normalize(\"\") = %q, want inline", got)
	}
	if got := NormalizeExtensionInstructionsMode("inline"); got != ExtensionInstructionsModeInline {
		t.Fatalf("Normalize(\"inline\") = %q, want inline", got)
	}
	if got := NormalizeExtensionInstructionsMode("indexed"); got != ExtensionInstructionsModeIndexed {
		t.Fatalf("Normalize(\"indexed\") = %q, want indexed", got)
	}

	var out string
	empty := ""
	if err := ValidateExtensionInstructionsModeHTTP(&empty, &out); err != nil || out != "inline" {
		t.Fatalf("ValidateHTTP(\"\") = (%q, %v), want (inline, nil)", out, err)
	}
	indexed := "indexed"
	if err := ValidateExtensionInstructionsModeHTTP(&indexed, &out); err != nil || out != "indexed" {
		t.Fatalf("ValidateHTTP(\"indexed\") = (%q, %v), want (indexed, nil)", out, err)
	}
	bad := "bogus"
	if err := ValidateExtensionInstructionsModeHTTP(&bad, &out); err == nil {
		t.Fatalf("ValidateHTTP(\"bogus\") succeeded, want error")
	}

	if got, err := ParseExtensionInstructionsModeSetting(json.RawMessage(`"indexed"`)); err != nil || got != "indexed" {
		t.Fatalf("ParseSetting(\"indexed\") = (%q, %v), want (indexed, nil)", got, err)
	}
	if got, err := ParseExtensionInstructionsModeSetting(json.RawMessage(`""`)); err != nil || got != "inline" {
		t.Fatalf("ParseSetting(\"\") = (%q, %v), want (inline, nil)", got, err)
	}
	if _, err := ParseExtensionInstructionsModeSetting(json.RawMessage(`123`)); err == nil {
		t.Fatalf("ParseSetting(123) succeeded, want error")
	}
}
