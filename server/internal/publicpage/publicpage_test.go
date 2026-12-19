package publicpage

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestWantsJSON(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		accept  string
		apiPath bool
		want    bool
	}{
		{"browser navigation", http.MethodGet, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", false, false},
		{"wildcard accept", http.MethodGet, "*/*", false, false},
		{"empty accept", http.MethodGet, "", false, false},
		{"head browser", http.MethodHead, "text/html", false, false},
		{"explicit json", http.MethodGet, "application/json", false, true},
		{"json with wildcard", http.MethodGet, "application/json, */*;q=0.8", false, true},
		{"problem json", http.MethodGet, "application/problem+json", false, true},
		{"html preferred over json", http.MethodGet, "text/html, application/json;q=0.8", false, false},
		{"json preferred over html", http.MethodGet, "application/json;q=0.9, text/html;q=0.5", false, true},
		{"json q zero", http.MethodGet, "application/json;q=0", false, false},
		{"api path always json", http.MethodGet, "text/html", true, true},
		{"post always json", http.MethodPost, "text/html", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "https://share.example.com/", nil)
			if tc.accept != "" {
				r.Header.Set("Accept", tc.accept)
			}
			if got := WantsJSON(r, tc.apiPath); got != tc.want {
				t.Fatalf("WantsJSON(%s, %q, api=%v) = %v, want %v", tc.method, tc.accept, tc.apiPath, got, tc.want)
			}
		})
	}
}

func TestRenderUnavailableHTMLAllLocales(t *testing.T) {
	for _, tc := range []struct {
		lang    i18n.Lang
		title   string
		heading string
	}{
		{i18n.En, "Link unavailable — Persona", "This link doesn&#39;t exist or is no longer available"},
		{i18n.ZhHans, "链接已失效 — Persona", "链接不存在或已失效"},
		{i18n.Ja, "リンクは無効です — Persona", "このリンクは存在しないか、無効になっています"},
	} {
		html := string(RenderUnavailableHTML(tc.lang))
		if !strings.Contains(html, `<title>`+tc.title+`</title>`) {
			t.Errorf("lang %s missing title %q in %s", tc.lang, tc.title, html)
		}
		if !strings.Contains(html, tc.heading) {
			t.Errorf("lang %s missing heading %q", tc.lang, tc.heading)
		}
		if strings.Contains(html, "Read-only snapshot") || strings.Contains(html, "只读快照") {
			t.Errorf("lang %s leaked read-only snapshot label into unavailable footer", tc.lang)
		}
		if !strings.Contains(html, `href="/favicon-light.png"`) || !strings.Contains(html, `href="/favicon-dark.png"`) || !strings.Contains(html, `href="/favicon.ico"`) {
			t.Errorf("lang %s missing public origin favicon links", tc.lang)
		}
	}

	appHTML := string(RenderAppOriginUnavailableHTML(i18n.En))
	if !strings.Contains(appHTML, `href="/app-icon-64.png"`) || !strings.Contains(appHTML, `href="/app-icon-dark-64.png"`) {
		t.Fatalf("app origin unavailable HTML missing app icons: %s", appHTML)
	}
}

func TestServeFavicon(t *testing.T) {
	for _, tc := range []struct {
		path string
		ct   string
		sig  []byte
	}{
		{FaviconICOPath, "image/x-icon", []byte{0, 0, 1, 0, 1, 0}},
		{FaviconLightPath, "image/png", []byte{0x89, 'P', 'N', 'G'}},
		{FaviconDarkPath, "image/png", []byte{0x89, 'P', 'N', 'G'}},
	} {
		r := httptest.NewRequest(http.MethodGet, "https://share.example.com"+tc.path, nil)
		w := httptest.NewRecorder()
		if !ServeFavicon(w, r) {
			t.Fatalf("ServeFavicon(%s) returned false", tc.path)
		}
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.ct {
			t.Fatalf("%s: status=%d ct=%q", tc.path, w.Code, w.Header().Get("Content-Type"))
		}
		if !bytes.HasPrefix(w.Body.Bytes(), tc.sig) {
			t.Fatalf("%s: unexpected magic prefix %x", tc.path, w.Body.Bytes()[:min(8, w.Body.Len())])
		}
	}

	// HEAD returns headers and empty body.
	w := httptest.NewRecorder()
	if !ServeFavicon(w, httptest.NewRequest(http.MethodHead, "https://share.example.com/favicon.ico", nil)) {
		t.Fatal("HEAD /favicon.ico not served")
	}
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("HEAD /favicon.ico status=%d len=%d", w.Code, w.Body.Len())
	}

	// Non-GET/HEAD or unknown path returns false.
	if ServeFavicon(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "https://share.example.com/favicon.ico", nil)) {
		t.Fatal("POST /favicon.ico should not be served")
	}
	if ServeFavicon(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://share.example.com/other.png", nil)) {
		t.Fatal("unknown path should not be served")
	}
}

func TestCSPPoliciesHaveNoUnsafeInline(t *testing.T) {
	for name, policy := range map[string]string{
		"UnavailableCSP": UnavailableCSP(),
		"ShareViewerCSP": ShareViewerCSP(),
	} {
		if strings.Contains(policy, "unsafe-inline") || strings.Contains(policy, "unsafe-eval") {
			t.Errorf("%s contains unsafe directive: %s", name, policy)
		}
		if !strings.Contains(policy, UnavailableStyleHash()) {
			t.Errorf("%s missing style hash %s: %s", name, UnavailableStyleHash(), policy)
		}
		if !strings.Contains(policy, "img-src 'self'") {
			t.Errorf("%s must allow same-origin favicons via img-src 'self': %s", name, policy)
		}
	}
}
