package reviewtest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type Fixture struct {
	Handler http.Handler
	Token   string
	Store   *Memory
	Flush   func(time.Duration) (int, error)
}

func SiteDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	reviewDir := filepath.Join(dir, "web", "public-review")
	if err := os.MkdirAll(filepath.Join(reviewDir, "review-assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "index.html"), []byte("<!doctype html><html><body>review-app</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "review-assets", "app.js"), []byte("console.log('review');"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Put a distinct main web app index.html to assert /r/ never falls back to it.
	if err := os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<!doctype html><html><body>main-app</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func AssertHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, noarchive, nofollow" {
		t.Fatalf("X-Robots-Tag = %q", got)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := w.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := w.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Fatalf("Cross-Origin-Resource-Policy = %q", got)
	}
	if got := w.Header().Get("Content-Security-Policy"); got == "" {
		t.Fatal("missing Content-Security-Policy")
	}
}

func (fixture Fixture) Create(t *testing.T, payload map[string]any) (id, rawToken string) {
	t.Helper()
	cb, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://hub.example.test/api/v1/review-shares", bytes.NewReader(cb))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	fixture.Handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Review struct {
			ID string `json:"id"`
		} `json:"review"`
		PublicURL string `json:"public_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimPrefix(resp.PublicURL, "https://hub.example.test/r/")
	return resp.Review.ID, tok
}
