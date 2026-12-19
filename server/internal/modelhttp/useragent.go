// Package modelhttp identifies Persona's own requests to model gateways.
package modelhttp

import (
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
)

const defaultUserAgent = "Persona/dev"

var userAgent atomic.Pointer[string]

func hasHeaderControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// SetVersion is called at process startup with the version injected into the binary.
func SetVersion(v string) {
	v = strings.TrimSpace(v)
	if v == "" || hasHeaderControl(v) {
		return
	}
	ua := "Persona/" + v
	userAgent.Store(&ua)
}

// UserAgent returns the identity sent to model gateways.
func UserAgent() string {
	if p := userAgent.Load(); p != nil {
		return *p
	}
	return defaultUserAgent
}

// SetDefaultUserAgent preserves a caller-supplied header, including an empty value.
func SetDefaultUserAgent(h http.Header) {
	if h == nil {
		return
	}
	// Forwarded headers may use non-canonical names. net/http recognizes only the
	// canonical key when deciding whether to add its own User-Agent.
	var matched []string
	for name := range h {
		if name != "User-Agent" && strings.EqualFold(name, "User-Agent") {
			matched = append(matched, name)
		}
	}
	slices.Sort(matched)
	for _, name := range matched {
		if _, ok := h["User-Agent"]; !ok {
			h["User-Agent"] = h[name]
		}
		delete(h, name)
	}
	if _, ok := h["User-Agent"]; !ok {
		h.Set("User-Agent", UserAgent())
	}
}
