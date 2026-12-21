package artifactrules

import (
	"net/http"
	"strings"
	"time"
)

// OwnerCookie is the host-only owner cookie name on HTTPS publishing origins.
const OwnerCookie = "__Host-persona_owner"

// DevOwnerCookie is the plain-HTTP loopback publishing-origin owner cookie name in development.
const DevOwnerCookie = "persona_owner_dev"

// OwnerCookieName returns the owner cookie name for an origin: the plain-HTTP development name for http:// origins,
// the host-only __Host- name otherwise.
func OwnerCookieName(origin string) string {
	if strings.HasPrefix(origin, "http://") {
		return DevOwnerCookie
	}
	return OwnerCookie
}

// OnlyOwnerCookie keeps exactly the owner cookie for the publishing origin and drops every other cookie, so a
// page's own cookies never reach the hub.
func OnlyOwnerCookie(hdr http.Header, origin string) {
	name := OwnerCookieName(origin)
	r := &http.Request{Header: http.Header{"Cookie": hdr.Values("Cookie")}}
	var kept []string
	for _, c := range r.CookiesNamed(name) {
		kept = append(kept, (&http.Cookie{Name: c.Name, Value: c.Value}).String())
	}
	hdr.Del("Cookie")
	if len(kept) > 0 {
		hdr.Set("Cookie", strings.Join(kept, "; "))
	}
}

// OwnerSID is the owner cookie's session id, when the request carries exactly one well-formed one.
func OwnerSID(r *http.Request, origin string) string {
	cookies := r.CookiesNamed(OwnerCookieName(origin))
	if len(cookies) != 1 || !WellFormedToken(cookies[0].Value) {
		return ""
	}
	return cookies[0].Value
}

// SetOwnerCookie writes or clears the owner cookie for the origin. A non-positive maxAge deletes it.
func SetOwnerCookie(w http.ResponseWriter, origin, sid string, maxAge time.Duration) {
	c := &http.Cookie{
		Name:     OwnerCookieName(origin),
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		Secure:   !strings.HasPrefix(origin, "http://"),
		SameSite: http.SameSiteLaxMode,
	}
	if maxAge > 0 {
		c.MaxAge = int(maxAge / time.Second)
		c.Expires = time.Now().Add(maxAge).UTC()
	} else {
		c.MaxAge = -1
		c.Value = ""
	}
	http.SetCookie(w, c)
}
