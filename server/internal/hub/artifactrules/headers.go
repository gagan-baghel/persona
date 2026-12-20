package artifactrules

import (
	"encoding/json"
	"net/http"
)

// StateHeader is the custom request header every page-storage request carries.
const StateHeader = "X-Persona-State"

// StateHeaders sets the uniform no-store, no-sniff, framing and strict CSP headers on page-storage responses.
func StateHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("X-Robots-Tag", "noindex, noarchive, nofollow")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("Content-Type", "application/json; charset=utf-8")
}

// WriteStateJSON writes a page-storage JSON response with the uniform headers; HEAD requests get no body.
func WriteStateJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	StateHeaders(w)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// stateErrorKeys maps the page storage error codes to their i18n message keys (docs/server/web-publishing.md
// "Page storage"). Their words never name a hub.
var stateErrorKeys = map[string]string{
	"OWNER_REQUIRED":  "artifacts.state_owner_required",
	"STATE_LOCKED":    "artifacts.state_locked",
	"CONFLICT":        "artifacts.state_conflict",
	"QUOTA_EXCEEDED":  "artifacts.state_quota_exceeded",
	"VALUE_TOO_LARGE": "artifacts.state_value_too_large",
	"INVALID_KEY":     "artifacts.state_invalid_key",
	"INVALID_VALUE":   "artifacts.state_invalid_value",
	"RATE_LIMITED":    "artifacts.state_rate_limited",
	"NOT_FOUND":       "artifacts.state_not_found",
	"UNAVAILABLE":     "artifacts.state_unavailable",
	"FORBIDDEN":       "artifacts.state_forbidden",
	// The guest-append scope (#27556): a set or edit of an entry, and an append to a page that does not take them.
	"APPEND_ONLY":           "artifacts.state_append_only",
	"GUEST_APPEND_DISABLED": "artifacts.state_guest_append_disabled",
}

// StateErrorKey returns the i18n key for a page-storage error code, or "" for an unknown code.
func StateErrorKey(code string) string {
	return stateErrorKeys[code]
}

// AuthHeaders sets the security headers on the owner sign-in/claim HTML redirect responses.
func AuthHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Robots-Tag", "noindex, noarchive, nofollow")
}
