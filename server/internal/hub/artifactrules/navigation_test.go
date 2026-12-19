package artifactrules

import (
	"net/http"
	"testing"
)

func TestDocumentNavigation(t *testing.T) {
	newReq := func(method string, headers map[string]string) *http.Request {
		r := &http.Request{Method: method, Header: http.Header{}}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		return r
	}
	document := map[string]string{"Sec-Fetch-Dest": "document"}
	if !DocumentNavigation(newReq(http.MethodGet, document)) {
		t.Error("a top-level document GET must count as navigation")
	}
	if DocumentNavigation(newReq(http.MethodPost, document)) {
		t.Error("non-GET must not count")
	}
	if DocumentNavigation(newReq(http.MethodGet, map[string]string{"Sec-Fetch-Dest": "image"})) {
		t.Error("an image fetch must not count")
	}
	if DocumentNavigation(newReq(http.MethodGet, map[string]string{"Sec-Fetch-Dest": "document", "Sec-Purpose": "prefetch"})) {
		t.Error("Sec-Purpose: prefetch must not count")
	}
	if DocumentNavigation(newReq(http.MethodGet, map[string]string{"Sec-Fetch-Dest": "document", "Purpose": "prefetch"})) {
		t.Error("Purpose: prefetch must not count")
	}
	if DocumentNavigation(newReq(http.MethodGet, map[string]string{"Sec-Fetch-Dest": "document", "X-Moz": "prefetch"})) {
		t.Error("X-Moz prefetch must not count")
	}
	// A normal document navigation with no prefetch marker counts.
	if !DocumentNavigation(newReq(http.MethodGet, map[string]string{"Sec-Fetch-Dest": "document", "User-Agent": "x"})) {
		t.Error("plain document navigation must count")
	}
}
