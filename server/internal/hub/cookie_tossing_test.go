package hub

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestAdminCookieTossingAndPrefixHardening(t *testing.T) {
	t.Run("https_login_writes_only_host_prefix_cookie", func(t *testing.T) {
		h, _, mux := adminTestHub(t)
		setAdmin(h, AdminConfig{Access: accessAny})
		local := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":5000", tls: true}
		code, st, w := local.do("POST", "/api/v1/admin/setup", `{"password":"a good password"}`)
		if code != http.StatusOK || st["logged_in"] != true {
			t.Fatalf("setup over TLS: %d %v", code, st)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("TLS setup must emit only one cookie, got %d: %+v", len(cookies), cookies)
		}
		ck := cookies[0]
		if ck.Name != "__Host-persona_admin" || ck.Path != "/" || ck.Domain != "" || !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.MaxAge <= 0 {
			t.Fatalf("unexpected TLS admin cookie: %+v", ck)
		}
	})

	t.Run("https_host_session_resists_tossed_legacy_and_rejects_duplicate_host_cookies", func(t *testing.T) {
		h, _, mux := adminTestHub(t)
		setAdmin(h, AdminConfig{Access: accessAny})
		local := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":5000", tls: true}
		code, _, w := local.do("POST", "/api/v1/admin/setup", `{"password":"a good password"}`)
		if code != http.StatusOK {
			t.Fatalf("setup over TLS: %d", code)
		}
		var validVal string
		for _, ck := range w.Result().Cookies() {
			if ck.Value != "" {
				validVal = ck.Value
				break
			}
		}
		if validVal == "" {
			t.Fatal("missing session cookie value")
		}

		doTLS := func(path string, cookieHeader string) (int, map[string]any) {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "https://app.example.test"+path, nil)
			req.RemoteAddr = "203.0.113.9:44321"
			req.TLS = &tls.ConnectionState{}
			if cookieHeader != "" {
				req.Header.Set("Cookie", cookieHeader)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			out := map[string]any{}
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			return rec.Code, out
		}

		legacyTLS := "persona_admin_tls"
		oldestTLS := compat.AdminCookieNames(true)[len(compat.AdminCookieNames(true))-1]

		// A valid __Host-persona_admin session must not be displaced by tossed parent-domain legacy cookies in either order.
		for _, hdr := range []string{
			"__Host-persona_admin=" + validVal,
			legacyTLS + "=tossed; __Host-persona_admin=" + validVal,
			"__Host-persona_admin=" + validVal + "; " + legacyTLS + "=tossed",
			legacyTLS + "=tossed1; " + legacyTLS + "=tossed2; __Host-persona_admin=" + validVal,
			oldestTLS + "=tossed; __Host-persona_admin=" + validVal,
		} {
			if st, body := doTLS("/api/v1/admin/overview", hdr); st != http.StatusOK {
				t.Fatalf("valid __Host- session displaced by %q: %d %v", hdr, st, body)
			}
			if st, body := doTLS("/api/v1/admin/state", hdr); st != http.StatusOK || body["logged_in"] != true {
				t.Fatalf("valid __Host- state displaced by %q: %d %v", hdr, st, body)
			}
		}

		// Tossed parent-domain cookies alone cannot authenticate.
		for _, hdr := range []string{
			legacyTLS + "=attacker-value",
			legacyTLS + "=attacker1; " + legacyTLS + "=attacker2",
			oldestTLS + "=attacker-value",
		} {
			if st, _ := doTLS("/api/v1/admin/overview", hdr); st != http.StatusUnauthorized {
				t.Fatalf("tossed cookie %q authenticated: %d", hdr, st)
			}
			if st, body := doTLS("/api/v1/admin/state", hdr); st != http.StatusOK || body["logged_in"] != false {
				t.Fatalf("tossed cookie %q reported logged_in: %d %v", hdr, st, body)
			}
		}

		// Duplicate __Host-persona_admin cookies in either order (same header or separate Cookie headers) must fail closed.
		for _, hdr := range []string{
			"__Host-persona_admin=attacker; __Host-persona_admin=" + validVal,
			"__Host-persona_admin=" + validVal + "; __Host-persona_admin=attacker",
			"__Host-persona_admin=" + validVal + "; __Host-persona_admin=" + validVal,
		} {
			if st, _ := doTLS("/api/v1/admin/overview", hdr); st != http.StatusUnauthorized {
				t.Fatalf("duplicate __Host- cookie %q must fail closed, got %d", hdr, st)
			}
			if st, body := doTLS("/api/v1/admin/state", hdr); st != http.StatusOK || body["logged_in"] != false {
				t.Fatalf("duplicate __Host- cookie %q state must be logged_in=false, got %d %v", hdr, st, body)
			}
		}
		multiReq := httptest.NewRequest(http.MethodGet, "https://app.example.test/api/v1/admin/overview", nil)
		multiReq.RemoteAddr = "203.0.113.9:44321"
		multiReq.TLS = &tls.ConnectionState{}
		multiReq.Header.Add("Cookie", "__Host-persona_admin="+validVal)
		multiReq.Header.Add("Cookie", "__Host-persona_admin=attacker")
		multiRec := httptest.NewRecorder()
		mux.ServeHTTP(multiRec, multiReq)
		if multiRec.Code != http.StatusUnauthorized {
			t.Fatalf("duplicate __Host- across multiple Cookie headers must fail closed, got %d", multiRec.Code)
		}

		// Read-only sessions admin auth uses currentAdminSession too: valid __Host- works with tossed legacy, duplicates fail closed.
		roValid := httptest.NewRequest(http.MethodGet, "https://app.example.test/api/v1/auth/readonly-sessions", nil)
		roValid.RemoteAddr = "203.0.113.9:44321"
		roValid.TLS = &tls.ConnectionState{}
		roValid.Header.Set("Cookie", legacyTLS+"=tossed; __Host-persona_admin="+validVal)
		roRec := httptest.NewRecorder()
		mux.ServeHTTP(roRec, roValid)
		if roRec.Code != http.StatusOK {
			t.Fatalf("readonly-sessions valid __Host- with tossed legacy: %d %s", roRec.Code, roRec.Body.String())
		}
		for _, dup := range []string{
			"__Host-persona_admin=attacker; __Host-persona_admin=" + validVal,
			"__Host-persona_admin=" + validVal + "; __Host-persona_admin=attacker",
		} {
			roDup := httptest.NewRequest(http.MethodGet, "https://app.example.test/api/v1/auth/readonly-sessions", nil)
			roDup.RemoteAddr = "203.0.113.9:44321"
			roDup.TLS = &tls.ConnectionState{}
			roDup.Header.Set("Cookie", dup)
			dupRec := httptest.NewRecorder()
			mux.ServeHTTP(dupRec, roDup)
			if dupRec.Code != http.StatusUnauthorized {
				t.Fatalf("readonly-sessions duplicate cookie %q must fail closed, got %d", dup, dupRec.Code)
			}
		}
	})

	t.Run("https_legacy_migration_and_duplicate_rejection_and_logout", func(t *testing.T) {
		h, store, mux := adminTestHub(t)
		setAdmin(h, AdminConfig{Access: accessAny})
		local := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":5000", tls: true}
		code, _, w := local.do("POST", "/api/v1/admin/setup", `{"password":"a good password"}`)
		if code != http.StatusOK {
			t.Fatalf("setup over TLS: %d", code)
		}
		validVal := w.Result().Cookies()[0].Value
		legacyTLS := "persona_admin_tls"
		oldestTLS := compat.AdminCookieNames(true)[len(compat.AdminCookieNames(true))-1]

		doTLS := func(method, path, body, cookieHeader string) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, "https://app.example.test"+path, strings.NewReader(body))
			req.RemoteAddr = "203.0.113.9:44321"
			req.TLS = &tls.ConnectionState{}
			if method != http.MethodGet {
				req.Header.Set("Content-Type", "application/json")
			}
			if cookieHeader != "" {
				req.Header.Set("Cookie", cookieHeader)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec
		}

		// Pre-upgrade logged-in admin (no __Host- cookie yet) stays logged in with legacy cookie(s).
		for _, hdr := range []string{
			legacyTLS + "=" + validVal,
			legacyTLS + "=" + validVal + "; " + oldestTLS + "=" + validVal,
			oldestTLS + "=" + validVal,
		} {
			if rec := doTLS(http.MethodGet, "/api/v1/admin/overview", "", hdr); rec.Code != http.StatusOK {
				t.Fatalf("pre-upgrade legacy admin session %q lost on upgrade: %d %s", hdr, rec.Code, rec.Body.String())
			}
		}

		// Duplicate legacy cookies in either order must fail closed (tampered), never falling back to an older alias.
		for _, hdr := range []string{
			legacyTLS + "=attacker; " + legacyTLS + "=" + validVal,
			legacyTLS + "=" + validVal + "; " + legacyTLS + "=attacker",
			legacyTLS + "=" + validVal + "; " + legacyTLS + "=attacker; " + oldestTLS + "=" + validVal,
			oldestTLS + "=attacker; " + oldestTLS + "=" + validVal,
			oldestTLS + "=" + validVal + "; " + oldestTLS + "=attacker",
		} {
			if rec := doTLS(http.MethodGet, "/api/v1/admin/overview", "", hdr); rec.Code != http.StatusUnauthorized {
				t.Fatalf("duplicate legacy cookie %q must fail closed, got %d", hdr, rec.Code)
			}
		}

		// Logout over TLS deletes the DB session and clears __Host-persona_admin (Path=/) plus legacy TLS names (Path=/api/v1/admin/).
		rec := doTLS(http.MethodPost, "/api/v1/admin/logout", `{}`, legacyTLS+"="+validVal)
		if rec.Code != http.StatusOK {
			t.Fatalf("TLS logout failed: %d %s", rec.Code, rec.Body.String())
		}
		if len(store.sessions) != 0 {
			t.Fatalf("TLS logout left %d session(s) in store", len(store.sessions))
		}
		cleared := map[string]*http.Cookie{}
		for _, ck := range rec.Result().Cookies() {
			cleared[ck.Name] = ck
		}
		for name, wantPath := range map[string]string{
			"__Host-persona_admin": "/",
			legacyTLS:              adminCookiePath,
			oldestTLS:              adminCookiePath,
		} {
			ck := cleared[name]
			if ck == nil || ck.MaxAge >= 0 || ck.Path != wantPath || !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Domain != "" {
				t.Fatalf("logout did not properly clear %s (want path %s): %+v", name, wantPath, ck)
			}
		}
	})

	t.Run("plain_http_writes_canonical_only_and_rejects_duplicates", func(t *testing.T) {
		_, _, mux := adminTestHub(t)
		lan := &adminClient{t: t, h: mux, remote: ip4(192, 168, 1, 20) + ":5000"}
		code, st, w := lan.do("POST", "/api/v1/admin/setup", `{"password":"a good password"}`)
		if code != http.StatusOK || st["logged_in"] != true {
			t.Fatalf("plain HTTP setup: %d %v", code, st)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("plain HTTP setup must emit only canonical cookie, got %d: %+v", len(cookies), cookies)
		}
		ck := cookies[0]
		if ck.Name != "persona_admin" || ck.Path != adminCookiePath || ck.Domain != "" || ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("unexpected plain HTTP admin cookie: %+v", ck)
		}
		validVal := ck.Value
		legacyPlain := compat.AdminCookieNames(false)[1]

		doPlain := func(method, path, body, cookieHeader string) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, "http://127.0.0.1:18660"+path, strings.NewReader(body))
			req.RemoteAddr = ip4(192, 168, 1, 20) + ":5000"
			if method != http.MethodGet {
				req.Header.Set("Content-Type", "application/json")
			}
			if cookieHeader != "" {
				req.Header.Set("Cookie", cookieHeader)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec
		}

		// Valid single plain HTTP cookie (and legacy-only fallback) keep working.
		for _, hdr := range []string{
			"persona_admin=" + validVal,
			"persona_admin=" + validVal + "; " + legacyPlain + "=stale1; " + legacyPlain + "=stale2",
			legacyPlain + "=" + validVal,
		} {
			if rec := doPlain(http.MethodGet, "/api/v1/admin/overview", "", hdr); rec.Code != http.StatusOK {
				t.Fatalf("plain HTTP valid cookie %q failed: %d", hdr, rec.Code)
			}
		}

		// Duplicate same-name cookies in either order fail closed on plain HTTP.
		for _, hdr := range []string{
			"persona_admin=attacker; persona_admin=" + validVal,
			"persona_admin=" + validVal + "; persona_admin=attacker",
			"persona_admin=" + validVal + "; persona_admin=" + validVal,
			legacyPlain + "=attacker; " + legacyPlain + "=" + validVal,
			legacyPlain + "=" + validVal + "; " + legacyPlain + "=attacker",
		} {
			if rec := doPlain(http.MethodGet, "/api/v1/admin/overview", "", hdr); rec.Code != http.StatusUnauthorized {
				t.Fatalf("plain HTTP duplicate cookie %q must fail closed, got %d", hdr, rec.Code)
			}
		}

		// Plain HTTP logout clears both canonical and legacy plain cookie names.
		rec := doPlain(http.MethodPost, "/api/v1/admin/logout", `{}`, "persona_admin="+validVal)
		if rec.Code != http.StatusOK {
			t.Fatalf("plain HTTP logout failed: %d", rec.Code)
		}
		cleared := map[string]*http.Cookie{}
		for _, c := range rec.Result().Cookies() {
			cleared[c.Name] = c
		}
		for _, name := range []string{"persona_admin", legacyPlain} {
			c := cleared[name]
			if c == nil || c.MaxAge >= 0 || c.Path != adminCookiePath || c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("plain HTTP logout did not clear %s: %+v", name, c)
			}
		}
	})
}

func TestWebShellCookieTossingAndPrefixHardening(t *testing.T) {
	builtinFS := fstest.MapFS{
		"index.html": {Data: []byte(`<html><base href="/" />BUILTIN</html>`)},
	}
	builtin := webFrom(t.TempDir(), builtinFS)

	makeShell := func(ext, id, marker string) *cachedWebShell {
		t.Helper()
		bundle := extwire.WebShellBundle{
			Extension:     ext,
			ExtensionName: ext,
			Version:       "1.0.0",
			Item:          extension.WebShellItem{ID: extension.WebShellID(id), Name: id, Dir: "web"},
			Files: map[string][]byte{
				"index.html": []byte(`<html><base href="/" />` + marker + `</html>`),
			},
		}
		bundle.Digest = extension.WebShellDigest(bundle.Files)
		sh, err := buildCachedWebShell("", "assistant", bundle, bundle.Item)
		if err != nil {
			t.Fatal(err)
		}
		return sh
	}

	focusShell := makeShell("focus-ui", "focus-4layer", "CUSTOM_FOCUS")
	otherShell := makeShell("other-ui", "other-shell", "CUSTOM_OTHER")

	h := webWithShells(builtin, func(_ context.Context, ext, id string) (*cachedWebShell, bool) {
		switch ext + "/" + id {
		case "focus-ui/focus-4layer":
			return focusShell, true
		case "other-ui/other-shell":
			return otherShell, true
		default:
			return nil, false
		}
	})

	serve := func(rawURL string, extraHeaders map[string]string, cookieHeader string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, rawURL, nil)
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		if cookieHeader != "" {
			req.Header.Set("Cookie", cookieHeader)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	t.Run("https_ignores_unprefixed_parent_domain_cookie_and_honors_host_cookie", func(t *testing.T) {
		httpsVariants := []struct {
			name    string
			url     string
			headers map[string]string
		}{
			{"direct_tls", "https://app.example.test/overview", nil},
			{"x_forwarded_proto", "http://app.example.test/overview", map[string]string{"X-Forwarded-Proto": "https"}},
			{"forwarded_proto", "http://app.example.test/overview", map[string]string{"Forwarded": "for=203.0.113.9;proto=https"}},
		}
		for _, v := range httpsVariants {
			t.Run(v.name, func(t *testing.T) {
				// Parent-domain tossed persona_web_shell alone MUST NOT switch a built-in UI user to another shell.
				for _, hdr := range []string{
					"persona_web_shell=other-ui/other-shell",
					"persona_web_shell=other-ui/other-shell; persona_web_shell=focus-ui/focus-4layer",
				} {
					w := serve(v.url, v.headers, hdr)
					if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "BUILTIN") || w.Header().Get(webShellHeader) != "" {
						t.Fatalf("HTTPS must ignore unprefixed cookie %q, got %d header=%q body=%q", hdr, w.Code, w.Header().Get(webShellHeader), w.Body.String())
					}
				}

				// Valid __Host-persona_web_shell activates the shell and resists tossed parent-domain persona_web_shell in either order.
				for _, hdr := range []string{
					"__Host-persona_web_shell=focus-ui/focus-4layer",
					"__Host-persona_web_shell=focus-ui%2Ffocus-4layer",
					"persona_web_shell=other-ui/other-shell; __Host-persona_web_shell=focus-ui/focus-4layer",
					"__Host-persona_web_shell=focus-ui/focus-4layer; persona_web_shell=other-ui/other-shell",
					"persona_web_shell=other-ui/other-shell; persona_web_shell=other-ui/other-shell; __Host-persona_web_shell=focus-ui/focus-4layer",
				} {
					w := serve(v.url, v.headers, hdr)
					if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "CUSTOM_FOCUS") || w.Header().Get(webShellHeader) != "focus-ui/focus-4layer" {
						t.Fatalf("HTTPS __Host- shell with %q failed: %d header=%q body=%q", hdr, w.Code, w.Header().Get(webShellHeader), w.Body.String())
					}
				}

				// Duplicate __Host-persona_web_shell in either order falls back to built-in UI.
				for _, hdr := range []string{
					"__Host-persona_web_shell=other-ui/other-shell; __Host-persona_web_shell=focus-ui/focus-4layer",
					"__Host-persona_web_shell=focus-ui/focus-4layer; __Host-persona_web_shell=other-ui/other-shell",
					"__Host-persona_web_shell=focus-ui/focus-4layer; __Host-persona_web_shell=focus-ui/focus-4layer",
				} {
					w := serve(v.url, v.headers, hdr)
					if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "BUILTIN") || w.Header().Get(webShellHeader) != "" {
						t.Fatalf("HTTPS duplicate __Host- cookie %q must fall back to builtin, got %d header=%q", hdr, w.Code, w.Header().Get(webShellHeader))
					}
				}
			})
		}
	})

	t.Run("https_escape_hatch_clears_host_and_legacy_cookies", func(t *testing.T) {
		w := serve("https://app.example.test/overview?shell=builtin", map[string]string{"X-Forwarded-Prefix": "/persona"}, "__Host-persona_web_shell=focus-ui/focus-4layer")
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/persona/overview" {
			t.Fatalf("unexpected redirect: %d %q", w.Code, w.Header().Get("Location"))
		}
		var sawHost, sawLegacyPrefixed, sawLegacyRoot bool
		for _, ck := range w.Result().Cookies() {
			if ck.MaxAge >= 0 || !ck.Secure || ck.Domain != "" || ck.SameSite != http.SameSiteLaxMode {
				t.Fatalf("unexpected escape hatch cookie attributes: %+v", ck)
			}
			switch {
			case ck.Name == "__Host-persona_web_shell" && ck.Path == "/":
				sawHost = true
			case ck.Name == webShellCookie && ck.Path == "/persona/":
				sawLegacyPrefixed = true
			case ck.Name == webShellCookie && ck.Path == "/":
				sawLegacyRoot = true
			}
		}
		if !sawHost || !sawLegacyPrefixed || !sawLegacyRoot {
			t.Fatalf("escape hatch did not clear __Host- (Path=/) and legacy cookies: host=%v legacyPrefixed=%v legacyRoot=%v cookies=%+v",
				sawHost, sawLegacyPrefixed, sawLegacyRoot, w.Result().Cookies())
		}
	})

	t.Run("plain_http_works_and_rejects_duplicate_cookies_in_either_order", func(t *testing.T) {
		// Single cookie works over plain HTTP (LAN / localhost).
		w := serve("http://127.0.0.1:18660/overview", nil, "persona_web_shell=focus-ui/focus-4layer")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "CUSTOM_FOCUS") || w.Header().Get(webShellHeader) != "focus-ui/focus-4layer" {
			t.Fatalf("plain HTTP single cookie failed: %d header=%q", w.Code, w.Header().Get(webShellHeader))
		}

		// Duplicate same-name cookies in either order (same header or separate Cookie headers) fall back to built-in UI.
		for _, hdr := range []string{
			"persona_web_shell=other-ui/other-shell; persona_web_shell=focus-ui/focus-4layer",
			"persona_web_shell=focus-ui/focus-4layer; persona_web_shell=other-ui/other-shell",
			"persona_web_shell=focus-ui/focus-4layer; persona_web_shell=focus-ui/focus-4layer",
		} {
			w := serve("http://127.0.0.1:18660/overview", nil, hdr)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "BUILTIN") || w.Header().Get(webShellHeader) != "" {
				t.Fatalf("plain HTTP duplicate cookie %q must fall back to builtin, got %d header=%q", hdr, w.Code, w.Header().Get(webShellHeader))
			}
		}
		multiReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18660/overview", nil)
		multiReq.Header.Add("Cookie", "persona_web_shell=focus-ui/focus-4layer")
		multiReq.Header.Add("Cookie", "persona_web_shell=other-ui/other-shell")
		multiRec := httptest.NewRecorder()
		h.ServeHTTP(multiRec, multiReq)
		if multiRec.Code != http.StatusOK || !strings.Contains(multiRec.Body.String(), "BUILTIN") || multiRec.Header().Get(webShellHeader) != "" {
			t.Fatalf("plain HTTP duplicate across Cookie headers must fall back to builtin, got %d header=%q", multiRec.Code, multiRec.Header().Get(webShellHeader))
		}

		// Plain HTTP escape hatch clears only the scoped plain cookie without Secure.
		w = serve("http://127.0.0.1:18660/overview?shell=builtin", map[string]string{"X-Forwarded-Prefix": "/persona"}, "persona_web_shell=focus-ui/focus-4layer")
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != webShellCookie || cookies[0].Path != "/persona/" || cookies[0].Secure || cookies[0].MaxAge >= 0 {
			t.Fatalf("plain HTTP escape hatch unexpected cookies: %+v", cookies)
		}
	})
}
