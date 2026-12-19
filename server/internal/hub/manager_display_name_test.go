package hub

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// TestManagerDisplayName is the G19 assistant-name fix: the built-in manager's untouched seeded default
// (defaultBuiltinMgrName, the Chinese word for "assistant" stored by installs) is projected in the request
// language unless the owner explicitly renamed it; every owner-chosen name passes through unchanged.
func TestManagerDisplayName(t *testing.T) {
	seededDefault := defaultBuiltinMgrName // the seeded literal shared with signin_identity.go

	cases := []struct {
		name              string
		lang              i18n.Lang
		builtin           bool
		stored            string
		explicitlyRenamed bool
		want              string
	}{
		{"untouched builtin default in English", i18n.En, true, seededDefault, false, "Assistant"},
		{"untouched builtin default in Chinese", i18n.ZhHans, true, seededDefault, false, "助手"},
		{"untouched builtin default in Japanese", i18n.Ja, true, seededDefault, false, "アシスタント"},
		{"owner custom name kept in English", i18n.En, true, "My Assistant", true, "My Assistant"},
		{"owner custom Chinese name kept in English UI", i18n.En, true, "小助", true, "小助"},
		// Finding 5 regression: an owner explicitly chooses the same literal as the seed. The rename marker must
		// make that choice win in every language instead of being re-localized.
		{"owner explicitly renamed to the seed literal, English UI", i18n.En, true, seededDefault, true, seededDefault},
		{"owner explicitly renamed to the seed literal, Japanese UI", i18n.Ja, true, seededDefault, true, seededDefault},
		{"owner chose the English word, kept in Chinese UI", i18n.ZhHans, true, "Assistant", true, "Assistant"},
		{"owner chose the Japanese word, kept in English UI", i18n.En, true, "アシスタント", true, "アシスタント"},
		{"non-builtin manager with the Chinese word is its own name", i18n.En, false, seededDefault, false, seededDefault},
		{"non-builtin manager custom name", i18n.Ja, false, "Second brain", false, "Second brain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := managerDisplayName(tc.lang, tc.builtin, tc.stored, tc.explicitlyRenamed); got != tc.want {
				t.Fatalf("managerDisplayName(%s, builtin=%v, %q, renamed=%v) = %q, want %q",
					tc.lang, tc.builtin, tc.stored, tc.explicitlyRenamed, got, tc.want)
			}
		})
	}
}
