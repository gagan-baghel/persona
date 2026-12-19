package extwire

import (
	"net/url"
	"strconv"
	"strings"
)

const OAuthCallbackPath = "/api/v1/auth/oauth/callback"
const HeaderOAuthOrigin = "X-Persona-OAuth-Origin"

// OAuthOrigin accepts only a bare HTTPS origin or explicit-port HTTP loopback origin.
// Transport trust belongs to the hub; this function validates only the supplied authority.
func OAuthOrigin(raw string) (string, bool) {
	if raw == "" || len(raw) > 2048 || hasControlSpaceOrBackslash(raw) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	if u.Scheme == "http" {
		origin, ok := LoopbackOriginFromHost(u.Host)
		if !ok || origin != raw {
			return "", false
		}
		// The legacy helper permits an omitted port; fixed local redirects require one.
		if u.Port() == "" {
			return "", false
		}
		return origin, true
	}
	if u.Scheme != "https" || u.Hostname() == "" || strings.ContainsAny(u.Host, "%@\\") {
		return "", false
	}
	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return "", false
		}
	}
	return raw, true
}
