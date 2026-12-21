package prefscope_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/prefscope"
)

func TestEnabledRequiresExplicitOptIn(t *testing.T) {
	if prefscope.DefaultEnabled {
		t.Fatal("DefaultEnabled = true, want false")
	}
	off := false
	on := true
	for _, test := range []struct {
		name       string
		configured *bool
		want       bool
	}{
		{name: "missing", configured: nil, want: false},
		{name: "false", configured: &off, want: false},
		{name: "true", configured: &on, want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := prefscope.Enabled(test.configured); got != test.want {
				t.Fatalf("Enabled() = %t, want %t", got, test.want)
			}
		})
	}
	if prefscope.Key != "assistant.pref_scope" {
		t.Fatalf("Key = %q, want assistant.pref_scope", prefscope.Key)
	}
}
