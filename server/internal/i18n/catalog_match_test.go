package i18n

import (
	"strings"
	"testing"
)

// A text is matched to the catalog string it is worded as, in each language, and only when it is all of it.
func TestCatalogMatcherReadsWholeStrings(t *testing.T) {
	m := NewCatalogMatcher(func(key string) bool { return strings.HasPrefix(key, "assistant-reports.verdict_take_to_agent") })
	for _, l := range Langs {
		text := T(l, "assistant-reports.verdict_take_to_agent", Args{"option": "Ship it behind a flag first\nthen widen it"})
		if got := m.Key(text); got != "assistant-reports.verdict_take_to_agent" {
			t.Errorf("%s: %q matched %q", l, text, got)
		}
		for _, other := range []string{text + " And the tests.", "Also: " + text, strings.SplitN(text, "\n", 2)[0], ""} {
			if got := m.Key(other); got != "" {
				t.Errorf("%s: %q matched %q, want none", l, other, got)
			}
		}
	}
}
