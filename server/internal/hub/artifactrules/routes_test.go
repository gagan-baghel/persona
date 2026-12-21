package artifactrules

import (
	"net/http"
	"testing"
)

func TestPlatformPath(t *testing.T) {
	for rel, want := range map[string]bool{
		"__state/mine/item": true,
		"__state/":          true,
		"__state":           false, // the prefix rule requires the trailing slash
		"__persona/login":   true,
		"index.html":        false,
		"docs/__state/x":    false,
		"__statex":          false,
	} {
		if got := PlatformPath(rel); got != want {
			t.Errorf("PlatformPath(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestPublishingMethodAllowed(t *testing.T) {
	cases := []struct {
		method, rel string
		preview     bool
		want        bool
	}{
		{http.MethodGet, "index.html", false, true},
		{http.MethodHead, "index.html", true, true},
		{http.MethodGet, "__state/mine/item", false, true},
		{http.MethodPut, "__state/mine/item", false, true},
		{http.MethodPost, "__state/mine/append", true, true},
		{http.MethodDelete, "__state/mine/item", false, true},
		{http.MethodPost, "__persona/logout", false, true},
		{http.MethodPost, "__persona/logout", true, false},
		{http.MethodPut, "app.js", false, false},
		{http.MethodPost, "index.html", false, false},
		{http.MethodPatch, "__state/mine/item", false, false},
		{http.MethodGet, "__persona/logout", false, true}, // GET is allowed everywhere at this layer
	}
	for _, tc := range cases {
		if got := PublishingMethodAllowed(tc.method, tc.rel, tc.preview); got != tc.want {
			t.Errorf("PublishingMethodAllowed(%s,%q,preview=%v) = %v, want %v", tc.method, tc.rel, tc.preview, got, tc.want)
		}
	}
}

func TestPublishingWriteRoute(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/s/tok/__persona/logout", true},
		{http.MethodPut, "/s/tok/__state/mine/item", true},
		{http.MethodPost, "/p/ptok/__state/mine/append", true},
		{http.MethodDelete, "/p/ptok/__state/mine/item", true},
		{http.MethodPost, "/p/ptok/__persona/logout", false}, // preview sign-out is not a write route
		{http.MethodPost, "/s/tok/index.html", false},
		// The predicate delegates to the method rule, which admits GET; the dispatcher only calls it after
		// excluding GET/HEAD, so this documents the predicate's raw behavior.
		{http.MethodGet, "/s/tok/__state/mine/item", true},
		{http.MethodPost, "/api/v1/artifacts/x/state", false},
	} {
		r := &http.Request{Method: tc.method, URL: mustParseURL(t, tc.path)}
		if got := PublishingWriteRoute(r); got != tc.want {
			t.Errorf("PublishingWriteRoute(%s %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}
