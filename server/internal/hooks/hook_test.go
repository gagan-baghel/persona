package hooks

import "testing"

func TestStopSignature(t *testing.T) {
	a, b := StopSignature("All done."), StopSignature("  All done.\n")
	if a == "" || a != b {
		t.Fatalf("whitespace changed the signature: %q %q", a, b)
	}
	if StopSignature("All done!") == a || StopSignature("") != "" || StopSignature(" \n") != "" {
		t.Fatal("signatures")
	}
}
