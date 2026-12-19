package i18n

import (
	"strings"
	"testing"
)

// TestRetiredWordingStillTranslates: a retired wording names a key the catalog still has, differs from its current text,
// and still reads back as that key, so a record or an older computer that carries it is still shown in the reader's
// language (docs/protocol/i18n.md, "_retired.json").
func TestRetiredWordingStillTranslates(t *testing.T) {
	read := 0
	for _, l := range Langs {
		cat := catalogs()[l]
		for key, texts := range retired(l) {
			now, ok := cat[key]
			if !ok {
				t.Errorf("%s/_retired.json: %s is not in the catalog", l, key)
				continue
			}
			for _, text := range texts {
				if text == now {
					t.Errorf("%s/_retired.json: %s is its current text", l, key)
				}
				if strings.Contains(text, "{") || !(strings.HasPrefix(key, "devices-deploy.") || strings.HasPrefix(key, "hub-machine.deploy_")) {
					continue
				}
				for _, to := range Langs {
					if got, want := DeploymentText(to, text), T(to, key); got != want {
						t.Errorf("%s %s retired wording reads %q in %s, want %q", l, key, got, to, want)
					}
				}
				read++
			}
		}
	}
	if read == 0 {
		t.Error("no retired deployment wording without placeholders was read back")
	}
}
