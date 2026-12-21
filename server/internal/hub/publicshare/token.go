package publicshare

import "encoding/base64"

// WellFormedShareToken validates an agent-share capability token: exactly 64
// RawURL base64 characters decoding to 48 bytes with a canonical re-encoding
// (no padding or non-canonical bits). It returns the decoded 48-byte handle.
func WellFormedShareToken(token string) ([]byte, bool) {
	if len(token) != 64 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 48 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return nil, false
	}
	return raw, true
}
