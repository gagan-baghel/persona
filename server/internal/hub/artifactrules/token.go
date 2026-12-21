package artifactrules

import (
	"encoding/base64"
)

// WellFormedToken reports whether tok is the canonical 32-byte raw-URL base64 token shape (43 characters).
func WellFormedToken(tok string) bool {
	if len(tok) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	return err == nil && len(raw) == 32 && base64.RawURLEncoding.EncodeToString(raw) == tok
}
