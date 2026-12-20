// Package secretref parses the scheme of a secret-provider reference ("op://vault/item/field" -> "op"). The extension
// registry, the manager and the computer-use node fill path share this one rule so a reference is accepted or refused
// identically at every layer. The package owns no state and depends only on the standard library and a leaf library.
//
//persona:layer library
package secretref

import (
	"slices"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// MaxReference is the longest reference a setting may hold.
const MaxReference = 1024

// SchemePattern matches a provider scheme.
var SchemePattern = lazyre.New(`^[a-z][a-z0-9+.-]{0,15}$`)

// ReservedSchemes are the schemes no secret provider may claim: addresses and the web itself.
var ReservedSchemes = []string{"http", "https", "file", "data", "persona", "about", "javascript"}

// Scheme is the scheme of a reference ("op" for op://vault/item/field); false for text that cannot be one (no
// scheme, a reserved one such as https, nothing after ://, too long, a control character).
func Scheme(ref string) (string, bool) {
	i := strings.Index(ref, "://")
	if i <= 0 || i+3 == len(ref) || len(ref) > MaxReference || strings.ContainsFunc(ref, unicode.IsControl) {
		return "", false
	}
	scheme := ref[:i]
	if !SchemePattern.MatchString(scheme) || slices.Contains(ReservedSchemes, scheme) {
		return "", false
	}
	return scheme, true
}
