package artifactrules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStateHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	StateHeaders(w)
	h := w.Header()
	for key, want := range map[string]string{
		"Cache-Control":              "no-store",
		"X-Content-Type-Options":     "nosniff",
		"Referrer-Policy":            "no-referrer",
		"X-Frame-Options":            "DENY",
		"Cross-Origin-Opener-Policy": "same-origin",
		"X-Robots-Tag":               "noindex, noarchive, nofollow",
		"Content-Security-Policy":    "default-src 'none'; frame-ancestors 'none'",
		"Content-Type":               "application/json; charset=utf-8",
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestAuthHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	AuthHeaders(w)
	h := w.Header()
	for key, want := range map[string]string{
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"X-Robots-Tag":           "noindex, noarchive, nofollow",
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestWriteStateJSON(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/s/tok/__state/_session", nil)
	WriteStateJSON(w, r, http.StatusOK, map[string]any{"mode": "owner"})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("state headers not applied")
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["mode"] != "owner" {
		t.Fatalf("body = %q err=%v", w.Body.String(), err)
	}

	// HEAD writes the status and headers but no body.
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodHead, "/s/tok/__state/_session", nil)
	WriteStateJSON(w, r, http.StatusOK, map[string]any{"mode": "owner"})
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("HEAD code=%d body=%q", w.Code, w.Body.String())
	}
}

func TestStateErrorKey(t *testing.T) {
	if got := StateErrorKey("CONFLICT"); got != "artifacts.state_conflict" {
		t.Errorf("CONFLICT key = %q", got)
	}
	if got := StateErrorKey("GUEST_APPEND_DISABLED"); got != "artifacts.state_guest_append_disabled" {
		t.Errorf("guest key = %q", got)
	}
	if got := StateErrorKey("UNKNOWN"); got != "" {
		t.Errorf("unknown key = %q, want empty", got)
	}
}
