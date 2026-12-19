package hub

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/compat"
)

// errDuplicateCookie reports that a request carried more than one cookie with the active name
// (for example, a parent-domain cookie tossed alongside a host-only cookie).
var errDuplicateCookie = errors.New("duplicate cookie")

// compatibleAdminCookie returns the highest-precedence admin session cookie present on r.
// Presence of a higher-precedence cookie wins (including an invalid or empty value), so
// compatibility never turns a failed current credential into a legacy fallback and a tossed
// legacy cookie cannot displace an active __Host- session. More than one entry for the
// matched name fails closed with errDuplicateCookie.
func compatibleAdminCookie(r *http.Request) (*http.Cookie, error) {
	for _, name := range compat.AdminCookieNames(r.TLS != nil) {
		cookies := r.CookiesNamed(name)
		switch len(cookies) {
		case 0:
			continue
		case 1:
			return cookies[0], nil
		default:
			return nil, errDuplicateCookie
		}
	}
	return nil, http.ErrNoCookie
}
