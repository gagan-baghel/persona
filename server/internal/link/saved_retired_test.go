package link

import (
	"regexp"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// TestSavedTextInAnEarlierWordingStillReadsBack: persona-link stores its errors and sends them to its peer in the
// default language, and reads them back by that text (savedCatalog). Every earlier wording of a key it reads back
// (_retired.json, #29207) must still be recognised and shown in English and Japanese exactly as the current wording is,
// so text an older version stored or sent keeps translating after the wording changed.
func TestSavedTextInAnEarlierWordingStillReadsBack(t *testing.T) {
	keys := map[string]bool{}
	for _, label := range savedCatalog().exact {
		keys[label.key] = true
	}
	for _, f := range savedCatalog().forms {
		keys[f.key] = true
	}
	placeholder := regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)
	read := 0
	for key, texts := range i18n.Retired(i18n.Default) {
		if !keys[key] {
			continue
		}
		for _, text := range texts {
			args := i18n.Args{}
			filled := placeholder.ReplaceAllStringFunc(text, func(m string) string {
				name := m[1 : len(m)-1]
				value := "sample-" + name // plain text no catalog entry knows, so it stays as it is in every language
				args[name] = value
				return value
			})
			if text == defaultText(key) {
				t.Errorf("%s: the retired wording %q is its current text", key, text)
			}
			for _, l := range []i18n.Lang{i18n.En, i18n.Ja} {
				want := i18n.T(l, key)
				if len(args) > 0 {
					want = i18n.T(l, key, args)
				}
				if got := StatusErrorText(l, filled); got != want {
					t.Errorf("%s in %s: earlier wording %q reads %q, want %q", key, l, filled, got, want)
				}
			}
			read++
		}
	}
	if read < 21 {
		t.Errorf("read back %d earlier wordings of saved keys, want the 21 of #29207 at least", read)
	}
}
