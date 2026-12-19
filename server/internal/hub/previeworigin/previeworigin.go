// Package previeworigin holds the Hub-free rules for the isolated wildcard-subdomain preview
// origin: target-path validation, frame-ancestor CSP normalization, outbound credential and
// cookie stripping, response framing, WebSocket/HTML request predicates, the master-token hash
// and the self-contained session-token envelope.
//
// The Hub root package keeps the HTTP handlers, key derivation, device/session state, routing
// and the shared Host/Origin canonicalizers used by the rest of config validation, and calls
// these rules. Keeping the rules here makes the security boundary independently testable and
// shrinks the Hub root package.
//
//persona:layer library
package previeworigin

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
)

const (
	// AuthPath is the one-time-code redemption endpoint on a preview origin.
	AuthPath = "/__persona_preview_auth"
	// CookieName is the host-only preview session cookie (__Host- forces Secure, no Domain).
	CookieName = "__Host-persona_preview"

	// sessionTokenPrefix marks the versioned self-contained session token.
	sessionTokenPrefix = "v1."
	// maxSessionTokenLength bounds the encoded cookie value before decoding.
	maxSessionTokenLength = 4096
)

// webShellCookie names are the Hub Web Shell cookies that must never reach a proxied dev server.
// They mirror the root hub constants; the end-to-end preview tests guard parity.
const (
	webShellHostCookie = "__Host-persona_web_shell"
	webShellCookie     = "persona_web_shell"
)

// MasterHash returns the non-reversible identifier bound to a master hub token when a preview
// session is granted without a device credential.
func MasterHash(token string) string {
	sum := sha256.Sum256([]byte("persona-preview-master:" + token))
	return hex.EncodeToString(sum[:16])
}

// CSPFrameAncestors builds the Content-Security-Policy frame-ancestors directive for the allowed
// canonical hub origins. With no allowed ancestors it forbids framing entirely.
func CSPFrameAncestors(ancestors []string) string {
	if len(ancestors) == 0 {
		return "frame-ancestors 'none'"
	}
	return "frame-ancestors " + strings.Join(ancestors, " ")
}

// CleanPath validates a requested target path for preview/grant.
// It preserves query strings and fragments while preventing open redirects, loops, and /api/ targets.
func CleanPath(raw string) (string, error) {
	if raw == "" {
		return "/", nil
	}
	if strings.ContainsAny(raw, "\r\n\x00\\") {
		return "", errors.New("path contains invalid characters")
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", errors.New("path must start with a single '/'")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "", errors.New("path must be a relative path on the preview origin")
	}
	clean := path.Clean("/" + u.Path)
	if clean == AuthPath || strings.HasPrefix(clean, AuthPath+"/") {
		return "", errors.New("path cannot target the preview auth endpoint")
	}
	if clean == "/api" || strings.HasPrefix(clean, "/api/") {
		return "", errors.New("path cannot target /api/")
	}
	return raw, nil
}

// IsWebSocketUpgrade reports whether the request carries a WebSocket upgrade.
func IsWebSocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				return true
			}
		}
	}
	return false
}

// strippedCookies are Persona cookies (lowercased) that must never reach a proxied dev server.
var strippedCookies = func() map[string]bool {
	out := map[string]bool{
		strings.ToLower(CookieName):         true,
		strings.ToLower(webShellHostCookie): true,
		strings.ToLower(webShellCookie):     true,
	}
	for _, secure := range []bool{false, true} {
		for _, name := range compat.AdminCookieNames(secure) {
			out[strings.ToLower(name)] = true
		}
	}
	return out
}()

// StripOutboundCredentials removes Authorization, Proxy-Authorization, internal Persona headers,
// and hub/preview cookies before forwarding to the dev server, while keeping all dev-server
// cookies verbatim.
func StripOutboundCredentials(hdr http.Header) {
	hdr.Del("Authorization")
	hdr.Del("Proxy-Authorization")
	for k := range hdr {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-persona-") || strings.HasPrefix(lk, strings.ToLower(compat.HeaderName("X-Persona-"))) {
			hdr.Del(k)
		}
	}
	cookieVals := hdr.Values("Cookie")
	if len(cookieVals) == 0 {
		return
	}
	var kept []string
	for _, line := range cookieVals {
		for _, part := range strings.Split(line, ";") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			name, _, _ := strings.Cut(trimmed, "=")
			if strippedCookies[strings.ToLower(strings.TrimSpace(name))] {
				continue
			}
			kept = append(kept, trimmed)
		}
	}
	if len(kept) == 0 {
		hdr.Del("Cookie")
	} else {
		hdr.Set("Cookie", strings.Join(kept, "; "))
	}
}

// ApplyResponseHeaders enforces the hub framing policy and prevents the dev server from
// overwriting the hub's preview session cookie, while keeping all other headers untouched.
func ApplyResponseHeaders(hdr http.Header, frameAncestors string) {
	hdr.Del("X-Frame-Options")
	if csps := hdr.Values("Content-Security-Policy"); len(csps) > 0 {
		hdr.Del("Content-Security-Policy")
		for _, v := range csps {
			if stripped := StripCSPFrameAncestors(v); stripped != "" {
				hdr.Add("Content-Security-Policy", stripped)
			}
		}
	}
	hdr.Add("Content-Security-Policy", frameAncestors)

	if setCookies := hdr.Values("Set-Cookie"); len(setCookies) > 0 {
		hdr.Del("Set-Cookie")
		for _, sc := range setCookies {
			name, _, _ := strings.Cut(sc, "=")
			if strings.EqualFold(strings.TrimSpace(name), CookieName) {
				continue
			}
			hdr.Add("Set-Cookie", sc)
		}
	}
}

// StripCSPFrameAncestors removes every frame-ancestors directive from a Content-Security-Policy
// value while preserving the other directives verbatim.
func StripCSPFrameAncestors(policy string) string {
	var kept []string
	for _, directive := range strings.Split(policy, ";") {
		trimmed := strings.TrimSpace(directive)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) > 0 && strings.EqualFold(fields[0], "frame-ancestors") {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
}

// WantsHTML reports whether the request is a top-level/iframe navigation or otherwise accepts
// HTML, so the hub can answer with the fallback HTML page rather than a JSON error.
func WantsHTML(r *http.Request) bool {
	if r.Method != http.MethodGet || IsWebSocketUpgrade(r) {
		return false
	}
	dest := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")))
	if dest == "iframe" || dest == "document" {
		return true
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "text/html") || strings.Contains(accept, "application/xhtml+xml")
}

// SealToken encrypts plaintext with key using AES-256-GCM and binds it to label via AAD,
// returning the versioned "v1.<base64>" token (nonce prefix followed by ciphertext+tag).
func SealToken(key []byte, label string, plain []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	aad := []byte("persona-preview-v1:" + label)
	sealed := gcm.Seal(nonce, nonce, plain, aad)
	return sessionTokenPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// OpenToken verifies and decrypts a SealToken token bound to label. It enforces the version
// prefix, encoded length and minimum ciphertext size before authenticating.
func OpenToken(key []byte, label, token string) ([]byte, bool) {
	encoded, ok := strings.CutPrefix(token, sessionTokenPrefix)
	if !ok || encoded == "" || len(encoded) > maxSessionTokenLength || label == "" {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return nil, false
	}
	aad := []byte("persona-preview-v1:" + label)
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], aad)
	if err != nil {
		return nil, false
	}
	return plain, true
}
