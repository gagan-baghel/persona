package httpauth

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
)

var (
	errWriteContentType = errors.New("writes must be application/json")
	errWriteFetchSite   = errors.New("cross-site request")
	errWriteOrigin      = errors.New("cross-origin request")
)

// isBrowserExtensionOrigin reports whether origin is a strict browser extension origin
// (chrome-extension://<id>, moz-extension://<id>, or safari-web-extension://<id>).
// Web pages cannot forge these schemes in the browser-controlled Origin header.
func isBrowserExtensionOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "chrome-extension", "moz-extension", "safari-web-extension":
	default:
		return false
	}
	for _, r := range u.Host {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// WriteCheck validates browser writes at ingress. Only admin upload routes allow binary bodies.
func WriteCheck(r *http.Request, upload bool) (string, error) {
	return checkWrite(r, upload, false, false)
}

// ForwardedWriteCheck is only for authenticated mesh requests checked at member ingress.
func ForwardedWriteCheck(r *http.Request) (string, error) {
	return checkWrite(r, false, true, false)
}

// BrowserLoginWriteCheck permits extension origins only on the QR handshake, never on approval.
func BrowserLoginWriteCheck(r *http.Request, forwarded bool) (string, error) {
	p := path.Clean(r.URL.Path)
	handshake := p == "/api/v1/auth/browser-login/start" ||
		p == "/api/v1/auth/browser-login/poll" ||
		p == "/api/v1/auth/browser-login/confirm"
	return checkWrite(r, false, forwarded, handshake && isBrowserExtensionOrigin(r.Header.Get("Origin")))
}

func checkWrite(r *http.Request, upload, forwarded, extension bool) (string, error) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "application/json") && !(upload && strings.HasPrefix(ct, "application/octet-stream")) {
		return "csrf", errWriteContentType
	}
	if extension {
		return "", nil
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return "csrf", errWriteFetchSite
	}
	if origin := r.Header.Get("Origin"); !forwarded && origin != "" && !strings.EqualFold(originHost(origin), r.Host) {
		return "csrf", errWriteOrigin
	}
	return "", nil
}

func originHost(origin string) string {
	if _, authority, ok := strings.Cut(origin, "://"); ok {
		return authority
	}
	return origin
}

// BrowserWriteReason categorizes a refusal without disclosing request data.
func BrowserWriteReason(err error) string {
	switch err {
	case errWriteContentType:
		return "content_type"
	case errWriteFetchSite:
		return "fetch_site"
	case errWriteOrigin:
		return "origin_mismatch"
	default:
		return "csrf"
	}
}

// Headers are untrusted and can contain secrets. Emit only their relationship to Host.
func BrowserRefusal(r *http.Request, reason string) string {
	relation := func(raw, value string) string {
		if raw == "" {
			return "absent"
		}
		if value != "" && strings.EqualFold(value, r.Host) {
			return "match"
		}
		return "different"
	}
	rawOrigin, forwarded := r.Header.Get("Origin"), r.Header.Get("X-Forwarded-Host")
	return fmt.Sprintf("browser sign-in refused reason=%s host_present=%t origin=%s forwarded_host=%s",
		reason, r.Host != "", relation(rawOrigin, originHost(rawOrigin)), relation(forwarded, forwarded))
}
