package publicshare

import "testing"

func TestFirstShareEligible(t *testing.T) {
	if !FirstShareEligible("dev-1", "full", "web") {
		t.Fatal("ordinary full web credential should be first-share eligible")
	}
	for _, tc := range []struct {
		id, role, kind string
	}{
		{"", "full", "web"},
		{"dev-1", "read-only", "web"},
		{"dev-1", "full", "master"},
		{"dev-1", "full", "manager"},
		{"dev-1", "full", "extension"},
		{"dev-1", "full", "pair"},
	} {
		if FirstShareEligible(tc.id, tc.role, tc.kind) {
			t.Fatalf("FirstShareEligible(%q,%q,%q) = true, want false", tc.id, tc.role, tc.kind)
		}
	}
}
