package extension

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// codeIntelLanguage is a Language Server Protocol language id as a manifest may name it (go, typescript, cpp, c++).
var codeIntelLanguage = lazyre.New(`^[a-z0-9][a-z0-9_+.-]{0,31}$`)

// checkCodeIntelligence holds a code_intelligence item to the point's rules: an id like a text_lookup's, a name of 1 to
// 80 characters, capabilities named once each from the closed set, and language ids each once.
func checkCodeIntelligence(a CodeIntelligenceItem) error {
	id := a.ID.String()
	if !textLookupID.MatchString(id) {
		return fmt.Errorf("code_intelligence id %q: a-z0-9_- up to 64", id)
	}
	if a.Name != "" && (strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 80) {
		return fmt.Errorf("code_intelligence %s: a name of 1 to 80 characters", id)
	}
	if len(a.Capabilities) == 0 {
		return fmt.Errorf("code_intelligence %s: capabilities, at least one", id)
	}
	seen := map[wire.CodeIntelCapability]bool{}
	for _, c := range a.Capabilities {
		if !c.Valid() {
			return fmt.Errorf("code_intelligence %s: capability %q: one of %v", id, c, wire.CodeIntelCapabilities)
		}
		if seen[c] {
			return fmt.Errorf("code_intelligence %s: capability %q twice", id, c)
		}
		seen[c] = true
	}
	if a.Languages != nil && (len(a.Languages) == 0 || len(a.Languages) > 64) {
		return fmt.Errorf("code_intelligence %s: languages, 1 to 64 when given", id)
	}
	langs := map[string]bool{}
	for _, l := range a.Languages {
		if !codeIntelLanguage.MatchString(l) {
			return fmt.Errorf("code_intelligence %s: language %q: a-z0-9_+.- up to 32", id, l)
		}
		if langs[l] {
			return fmt.Errorf("code_intelligence %s: language %q twice", id, l)
		}
		langs[l] = true
	}
	return nil
}
