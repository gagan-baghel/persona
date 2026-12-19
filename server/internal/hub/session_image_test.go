package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSessionImagePreviewHTTP(t *testing.T) {
	original := proto.Image{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString([]byte("original"))}
	version := original.ContentVersion()
	m := wireNodeRPC(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		var p struct {
			SessionID string `json:"session_id"`
			ItemID    string `json:"item_id"`
			Preview   int    `json:"preview"`
		}
		if err := json.Unmarshal(raw, &p); err != nil || method != "session.image" || p.SessionID != "chat" || p.ItemID != "item#1" {
			t.Errorf("unexpected image request %s %s (%v)", method, raw, err)
		}
		switch p.Preview {
		case 0, 128: // no preview requested, or an older peer ignored the preview spec
			return original, nil
		case 320, 800:
			return proto.Image{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString([]byte("preview")), Preview: p.Preview, Version: version}, nil
		default:
			t.Errorf("unexpected preview size %d", p.Preview)
			return nil, nil
		}
	})
	h := &Hub{}
	const path = "/api/v1/sessions/m1/chat/items/item%231/image"
	get := func(query, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path+query, nil)
		r.SetPathValue("sid", "chat")
		r.SetPathValue("iid", "item#1")
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		h.sessionImage(w, r, m)
		return w
	}

	full := get("", "")
	if full.Code != http.StatusOK || full.Body.String() != "original" || full.Header().Get("ETag") == "" {
		t.Fatalf("original status=%d headers=%v body=%q", full.Code, full.Header(), full.Body)
	}
	q := "?preview=800&v=" + version
	w := get(q, full.Header().Get("ETag"))
	tag := w.Header().Get("ETag")
	if w.Code != http.StatusOK || w.Body.String() != "preview" || !strings.Contains(tag, "800-"+version+"-image/jpeg") ||
		w.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("versioned preview status=%d headers=%v body=%q", w.Code, w.Header(), w.Body)
	}
	if cached := get(q, "W/"+tag); cached.Code != http.StatusNotModified || cached.Body.Len() != 0 || cached.Header().Get("ETag") != tag ||
		cached.Header().Get("X-Content-Type-Options") != "nosniff" ||
		cached.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		cached.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("cached preview status=%d headers=%v body=%q", cached.Code, cached.Header(), cached.Body)
	}
	if changed := get("?preview=320", tag); changed.Code != http.StatusOK || changed.Header().Get("ETag") == tag || changed.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("different size status=%d headers=%v", changed.Code, changed.Header())
	}
	if stale := get("?preview=800&v=stale", ""); stale.Code != http.StatusOK || stale.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("stale version status=%d headers=%v", stale.Code, stale.Header())
	}
	if bad := get("?preview=5000", ""); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid preview status=%d", bad.Code)
	}
	older := get("?preview=128&v=stale&token=test-token", "")
	location, err := url.Parse(older.Header().Get("Location"))
	if older.Code != http.StatusFound || older.Header().Get("Cache-Control") != "private, no-store" ||
		older.Header().Get("X-Content-Type-Options") != "nosniff" ||
		older.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		older.Header().Get("Referrer-Policy") != "no-referrer" ||
		err != nil || location.RequestURI() != path+"?token=test-token" {
		t.Fatalf("legacy redirect status=%d headers=%v", older.Code, older.Header())
	}
}

func TestSessionImagePreviewRejectsUnsafeMIME(t *testing.T) {
	for _, badMime := range []string{"image/svg+xml", "text/html", "image/png, text/html", "image/*", ""} {
		t.Run("reject_"+badMime, func(t *testing.T) {
			m := wireNodeRPC(t, func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
				return proto.Image{
					Mime:    badMime,
					Data:    base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>")),
					Preview: 800,
					Version: "v1",
				}, nil
			})
			h := &Hub{}
			r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/m1/chat/items/item%231/image?preview=800&v=v1", nil)
			r.SetPathValue("sid", "chat")
			r.SetPathValue("iid", "item#1")
			w := httptest.NewRecorder()
			h.sessionImage(w, r, m)
			if w.Code != http.StatusBadGateway {
				t.Fatalf("status=%d want 502 headers=%v", w.Code, w.Header())
			}
			if got := w.Header().Get("ETag"); got != "" {
				t.Fatalf("502 preview set ETag %q", got)
			}
			if got := w.Header().Get("Cache-Control"); strings.Contains(got, "max-age") {
				t.Fatalf("502 preview set cacheable Cache-Control %q", got)
			}
		})
	}
}

func TestSessionImageOriginalSandboxesAndNormalizesMIME(t *testing.T) {
	const strictCSP = "default-src 'none'; sandbox"
	const svgCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	cases := []struct {
		name     string
		mime     string
		body     string
		wantCT   string
		wantCSP  string
		wantDisp string
	}{
		{"svg original sandboxed attachment", "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`, "image/svg+xml", svgCSP, "attachment"},
		{"arbitrary image xml downgraded", "image/xhtml+xml", `<html xmlns="http://www.w3.org/1999/xhtml"><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"bogus image html downgraded", "image/html", `<script>alert(1)</script>`, "application/octet-stream", strictCSP, "attachment"},
		{"html mime downgraded", "text/html; charset=utf-8", `<script>alert(1)</script>`, "application/octet-stream", strictCSP, "attachment"},
		{"xhtml mime downgraded", "application/xhtml+xml", `<html xmlns="http://www.w3.org/1999/xhtml"><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"pdf mime downgraded", "application/pdf", `%PDF-1.4`, "application/octet-stream", strictCSP, "attachment"},
		{"comma smuggled mime downgraded", "image/png, text/html", `<script>alert(1)</script>`, "application/octet-stream", strictCSP, "attachment"},
		{"empty mime downgraded", "", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"whitespace mime downgraded", "   ", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"slashless mime downgraded", "image", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"wildcard image mime downgraded", "image/*", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"malformed param mime downgraded", "image/png; bad", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"incomplete image mime downgraded", "image/", `<html><script>alert(1)</script></html>`, "application/octet-stream", strictCSP, "attachment"},
		{"canonicalizes valid raster image", "IMAGE/PNG; quality=90", "\x89PNG\r\n\x1a\n", "image/png", strictCSP, ""},
		{"normalizes image/jpg alias", "image/jpg", "\xff\xd8\xff", "image/jpeg", strictCSP, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := proto.Image{Mime: tc.mime, Data: base64.StdEncoding.EncodeToString([]byte(tc.body))}
			m := wireNodeRPC(t, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
				if method != "session.image" {
					t.Errorf("unexpected method %s", method)
				}
				return img, nil
			})
			h := &Hub{}
			req := func(ifNoneMatch string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/m1/chat/items/item%231/image", nil)
				r.SetPathValue("sid", "chat")
				r.SetPathValue("iid", "item#1")
				if ifNoneMatch != "" {
					r.Header.Set("If-None-Match", ifNoneMatch)
				}
				w := httptest.NewRecorder()
				h.sessionImage(w, r, m)
				return w
			}

			w := req("")
			if w.Code != http.StatusOK || w.Body.String() != tc.body {
				t.Fatalf("status=%d body=%q headers=%v", w.Code, w.Body.String(), w.Header())
			}
			if got := w.Header().Get("Content-Type"); got != tc.wantCT {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantCT)
			}
			if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := w.Header().Get("Content-Security-Policy"); got != tc.wantCSP {
				t.Fatalf("Content-Security-Policy = %q, want %q", got, tc.wantCSP)
			}
			if got := w.Header().Get("Content-Disposition"); got != tc.wantDisp {
				t.Fatalf("Content-Disposition = %q, want %q", got, tc.wantDisp)
			}
			if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
			}

			// 304 Not Modified must also preserve sandbox, nosniff, and Content-Disposition headers.
			w304 := req(w.Header().Get("ETag"))
			if w304.Code != http.StatusNotModified || w304.Body.Len() != 0 {
				t.Fatalf("304 status=%d body=%q", w304.Code, w304.Body.String())
			}
			if got := w304.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("304 X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := w304.Header().Get("Content-Security-Policy"); got != tc.wantCSP {
				t.Fatalf("304 Content-Security-Policy = %q, want %q", got, tc.wantCSP)
			}
			if got := w304.Header().Get("Content-Disposition"); got != tc.wantDisp {
				t.Fatalf("304 Content-Disposition = %q, want %q", got, tc.wantDisp)
			}
			if got := w304.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Fatalf("304 Referrer-Policy = %q, want no-referrer", got)
			}
			// A legacy ETag without contentType (e.g., pre-fix cached text/html) must NOT revalidate as 304.
			legacyTag := `"original-` + img.ContentVersion() + `"`
			if wLegacy := req(legacyTag); wLegacy.Code != http.StatusOK {
				t.Fatalf("legacy ETag %s got %d, want 200 to invalidate pre-fix cached MIME", legacyTag, wLegacy.Code)
			}
		})
	}
}

func TestSessionVisualizationSandboxesHTML(t *testing.T) {
	const payload = `<!doctype html><html><body><script>window.top.localStorage.getItem("token")</script></body></html>`
	m := wireNodeRPC(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		if method != "session.visualization" {
			t.Errorf("unexpected method %s", method)
		}
		var p struct {
			SessionID string `json:"session_id"`
			ItemID    string `json:"item_id"`
		}
		if err := json.Unmarshal(raw, &p); err != nil || p.SessionID != "chat" || p.ItemID != "viz#1" {
			t.Errorf("unexpected visualization request %s (%v)", raw, err)
		}
		return payload, nil
	})
	h := &Hub{}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/m1/chat/items/viz%231/visualization", nil)
	r.SetPathValue("sid", "chat")
	r.SetPathValue("iid", "viz#1")
	w := httptest.NewRecorder()
	h.sessionVisualization(w, r, m)

	if w.Code != http.StatusOK || w.Body.String() != payload {
		t.Fatalf("status=%d body=%q headers=%v", w.Code, w.Body.String(), w.Header())
	}
	if got := w.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/html; charset=utf-8", got)
	}
	if got := w.Header().Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("Content-Disposition = %q, want attachment", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
		t.Fatalf("Content-Security-Policy = %q, want default-src 'none'; sandbox", got)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
	}
}
