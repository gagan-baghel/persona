package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestNativeDefaultOriginDoesNotRepeatDefault(t *testing.T) {
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		standIn := Mc(l, "provider_claude_default")
		if got := nativeDefaultOrigin(l, "launcher.claude", standIn); got != standIn {
			t.Errorf("%s: plain claude origin = %q, want %q", l, got, standIn)
		}
		// A launcher with its own name still says the value is that launcher's default.
		want := Mc(l, "origin_native_default", i18n.Args{"provider": "Work Claude"})
		if got := nativeDefaultOrigin(l, "launcher.work", "Work Claude"); got != want {
			t.Errorf("%s: named launcher origin = %q, want %q", l, got, want)
		}
		// A configured claude launcher with a name of its own keeps the wrapped form.
		want = Mc(l, "origin_native_default", i18n.Args{"provider": "claude"})
		if got := nativeDefaultOrigin(l, "launcher.claude", "claude"); got != want {
			t.Errorf("%s: configured claude origin = %q, want %q", l, got, want)
		}
	}
}
