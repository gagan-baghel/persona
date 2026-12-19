package models

import (
	"testing"
)

func TestLauncherSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Team Relay":     "team-relay",
		"我的中转 站":         "",
		"智谱 GLM":         "glm",
		"gw.example.com": "gw-example-com",
		"1min relay":     "p-1min-relay",
		"  My -- Relay!": "my-relay",
		"My_Gateway":     "my_gateway",
		// Cut to 40 bytes, and the - the cut leaves at the end goes too.
		"abcdefghij abcdefghij abcdefghij abcdef xyz": "abcdefghij-abcdefghij-abcdefghij-abcdef",
	} {
		got := launcherSlug(in)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if got != "" && (!managedLauncherName.MatchString(got) || len(got) > 42) {
			t.Errorf("%q: %q breaks the name rule", in, got)
		}
	}
}
