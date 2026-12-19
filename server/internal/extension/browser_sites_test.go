package extension

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestParseBrowserOrigin(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"https://claude.ai", "https://claude.ai"},
		{"HTTPS://GitHub.COM:443/", "https://github.com"},
		{"https://example.com:8443", "https://example.com:8443"},
		{"https://127.0.0.1:443/", "https://127.0.0.1"},
		{"https://[2001:db8::1]:8443/", "https://[2001:db8::1]:8443"},
		{"https://[2001:0DB8:0:0:0:0:0:1]/", "https://[2001:db8::1]"},
	} {
		got, err := ParseBrowserOrigin(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseBrowserOrigin(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{
		"",
		" http://example.com",
		"http://example.com",
		"//example.com",
		"https://*.example.com",
		"https://example.com/path",
		"https://example.com/?query=1",
		"https://example.com/#fragment",
		"https://user@example.com",
		"https://example.com:",
		"https://example.com:0",
		"https://example.com:65536",
		"https://example.com//",
	} {
		if got, err := ParseBrowserOrigin(in); err == nil {
			t.Errorf("ParseBrowserOrigin(%q) = %q, want an error", in, got)
		}
	}
}

func TestBrowserOriginAllowedMatchesExactOrigin(t *testing.T) {
	sites := []string{
		"https://claude.ai",
		"https://github.com",
		"https://example.com:8443",
		"https://[2001:db8::1]",
	}
	for _, raw := range []string{
		"https://claude.ai/chat",
		"https://github.com:443/settings/installations?x=1#fragment",
		"https://example.com:8443/path",
		"https://[2001:db8::1]/path",
	} {
		if !BrowserOriginAllowed(raw, sites) {
			t.Errorf("%q should be allowed", raw)
		}
	}
	for _, raw := range []string{
		"http://claude.ai/chat",
		"https://www.claude.ai/",
		"https://claude.ai.evil/",
		"https://github.com:8443/",
		"https://example.com/",
		"https://example.com:843/",
		"https://:@github.com/",
		"https://[2001:db8::2]/",
	} {
		if BrowserOriginAllowed(raw, sites) {
			t.Errorf("%q should be refused", raw)
		}
	}
}

func TestManifestBrowserSites(t *testing.T) {
	valid := with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{
			"hub":     []any{ScopeBrowserRun},
			"browser": map[string]any{"sites": []any{"https://GitHub.com:443/", "https://claude.ai"}},
		}
	})
	parsed, err := Parse(valid)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Permissions.Browser.Sites; len(got) != 2 || got[0] != "https://claude.ai" || got[1] != "https://github.com" {
		t.Fatalf("normalized sites = %v", got)
	}
	if err := wire.ValidateJSON("Manifest", valid); err != nil {
		t.Fatalf("schema refused a valid declaration: %v", err)
	}

	for _, tc := range []struct {
		name          string
		perms         map[string]any
		hubError      string
		schemaInvalid bool
	}{
		{"without browser.run", map[string]any{"hub": []any{ScopeKBRead}, "browser": map[string]any{"sites": []any{"https://claude.ai"}}}, "requires permissions.hub", false},
		{"no sites", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{}}, "at least one", true},
		{"http", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"http://claude.ai"}}}, "only https", true},
		{"wildcard", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"https://*.example.com"}}}, "wildcards", true},
		{"path", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"https://claude.ai/settings"}}}, "path", true},
		{"query", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"https://claude.ai/?x=1"}}}, "query", true},
		{"userinfo", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"https://:@claude.ai"}}}, "user information", true},
		{"same origin twice", map[string]any{"hub": []any{ScopeBrowserRun}, "browser": map[string]any{"sites": []any{"https://claude.ai", "HTTPS://CLAUDE.AI:443/"}}}, "same origin", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := with(t, func(m map[string]any) { m["permissions"] = tc.perms })
			if _, err := Parse(raw); err == nil || !strings.Contains(err.Error(), tc.hubError) {
				t.Fatalf("hub parse = %v, want %q", err, tc.hubError)
			}
			schemaErr := wire.ValidateJSON("Manifest", raw)
			if (schemaErr != nil) != tc.schemaInvalid {
				t.Fatalf("schema error = %v, want invalid=%v", schemaErr, tc.schemaInvalid)
			}
		})
	}
}

func TestBrowserSitesPermissionText(t *testing.T) {
	declared := mustParse(t)(with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{
			"hub":     []any{ScopeBrowserRun},
			"browser": map[string]any{"sites": []any{"https://claude.ai", "https://github.com"}},
		}
	}))
	legacy := mustParse(t)(with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{"hub": []any{ScopeBrowserRun}}
	}))
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		var sites, warning PermissionLine
		for _, line := range ExplainIn(lang, declared) {
			if line.Key == "browser_sites" {
				sites = line
			}
		}
		for _, line := range ExplainIn(lang, legacy) {
			if line.Key == "browser_sites_legacy" {
				warning = line
			}
		}
		if sites.Key == "" || !strings.Contains(sites.Detail, "https://claude.ai") || !strings.Contains(sites.Detail, "https://github.com") {
			t.Fatalf("%s declared sites line = %+v", lang, sites)
		}
		if warning.Key == "" || warning.Detail == "" || strings.Contains(warning.Detail, "extension-permissions.") {
			t.Fatalf("%s legacy warning = %+v", lang, warning)
		}
	}
}

func TestBrowserSitesNeedConsentOnlyWhenWidened(t *testing.T) {
	legacy := mustParse(t)(with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{"hub": []any{ScopeBrowserRun}}
	}))
	one := mustParse(t)(with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{
			"hub":     []any{ScopeBrowserRun},
			"browser": map[string]any{"sites": []any{"https://claude.ai"}},
		}
	}))
	two := mustParse(t)(with(t, func(m map[string]any) {
		m["permissions"] = map[string]any{
			"hub":     []any{ScopeBrowserRun},
			"browser": map[string]any{"sites": []any{"https://claude.ai", "https://github.com"}},
		}
	}))
	if !legacy.Permissions.Covers(one.Permissions) {
		t.Fatal("narrowing a legacy all-site grant must not require new consent")
	}
	if one.Permissions.Covers(two.Permissions) || !MorePermissions(&Extension{Record: Record{Granted: one.Permissions}, Manifest: one, Full: one}, two) {
		t.Fatal("adding a site must require consent")
	}
	if two.Permissions.Covers(legacy.Permissions) {
		t.Fatal("dropping the site list widens back to the legacy grant and must require consent")
	}
}

func TestFillSiteMatchesLikeOnePassword(t *testing.T) {
	for _, c := range []struct {
		origin   string
		websites []string
		want     bool
	}{
		{"https://login.example.com", []string{"https://login.example.com/signin"}, true},
		{"https://login.example.com", []string{"example.com"}, true},             // a subdomain of the item's site
		{"https://login.example.com", []string{"https://www.example.com"}, true}, // www. left off the website
		{"https://example.com", []string{"https://www.example.com"}, true},
		{"https://login.example.com", []string{"http://login.example.com"}, true}, // the page is https, the host the same
		{"https://example.com", []string{"login.example.com"}, false},             // a parent is not a subdomain
		{"https://login.example.com.evil.example", []string{"example.com"}, false},
		{"https://notexample.com", []string{"example.com"}, false},
		{"http://login.example.com", []string{"login.example.com"}, false}, // never over http
		{"https://login.example.com:8443", []string{"login.example.com"}, false},
		{"https://login.example.com:8443", []string{"https://login.example.com:8443"}, true},
		{"https://login.example.co.uk", []string{"co.uk"}, false}, // a public suffix matches nothing under it
		{"https://example.com", []string{"com"}, false},
		{"https://203.0.113.5", []string{"https://203.0.113.5"}, true},
		{"https://1.203.0.113.5", []string{"203.0.113.5"}, false},
		{"https://login.example.com", []string{"android://com.example.app", "ssh://login.example.com"}, false},
		{"https://login.example.com", nil, false},
		// A frame of the same registrable domain is not on an item that names another host of it.
		{"https://idmsa.example.com", []string{"https://appstoreconnect.example.com"}, false},
		{"https://idmsa.example.com", []string{"example.com"}, true},
		{"https://user-content.github.io", []string{"https://github.io"}, false}, // a private public suffix
		{"null", []string{"example.com"}, false},                                 // an opaque (sandboxed) frame
	} {
		if got := FillSiteMatches(c.origin, c.websites); got != c.want {
			t.Errorf("FillSiteMatches(%q, %q) = %v", c.origin, c.websites, got)
		}
	}
}
