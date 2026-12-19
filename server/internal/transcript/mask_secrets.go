package transcript

import "strings"

// MaskSecrets is s with what looks like a credential masked, and nothing else changed: the patterns SanitizeShareText
// removes (private-key blocks, a URL's user info and sensitive query values, Bearer and -u/--user values, assignments to
// a secret-looking name, known token shapes), without its Unicode normalization or its size limit, and a URL with
// nothing to mask left exactly as written. The node masks the lines it reports to its manager with it
// (node/ownerlines.go, #22405), where the owner's words should stay as they wrote them. Best effort: prose about a
// secret is not a secret, and a secret in a shape it does not know stays.
func MaskSecrets(s string) string {
	return redactCredentials(strings.ToValidUTF8(s, "\uFFFD"), false)
}
