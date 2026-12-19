package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestSandboxOriginZeroConfigDefaultAndCrossOriginValidation(t *testing.T) {
	// Zero-config single-domain default: empty sandbox_origin passes and does NOT advertise featureSandboxOrigin.
	h := &Hub{version: "test", cfg: &Config{Name: "home", PublicURL: "https://persona.example.com"}}
	if err := h.cfg.checkSandboxOrigin(); err != nil {
		t.Fatalf("empty sandbox_origin failed: %v", err)
	}
	if slices.Contains(h.features(), featureSandboxOrigin) || h.hello().SandboxOrigin != "" {
		t.Fatalf("zero-config hub unexpectedly advertised sandbox_origin: features=%v hello=%q",
			h.features(), h.hello().SandboxOrigin)
	}

	// Valid distinct HTTPS cross-origin sandbox_origin advertises featureSandboxOrigin and hello.sandbox_origin.
	h2 := &Hub{
		version: "test",
		cfg: &Config{
			Name:          "home",
			PublicURL:     "https://persona.example.com",
			SandboxOrigin: "https://sandbox.example.net",
		},
	}
	if err := h2.cfg.checkSandboxOrigin(); err != nil {
		t.Fatalf("valid sandbox_origin failed: %v", err)
	}
	if !slices.Contains(h2.features(), featureSandboxOrigin) {
		t.Fatalf("expected %q in features: %v", featureSandboxOrigin, h2.features())
	}
	if got := h2.hello().SandboxOrigin; got != "https://sandbox.example.net" {
		t.Fatalf("hello.sandbox_origin = %q, want %q", got, "https://sandbox.example.net")
	}

	// Reject same-origin, same-host, non-HTTPS non-loopback, path/query/credentials, and preview overlap.
	badConfigs := []Config{
		{PublicURL: "https://persona.example.com", SandboxOrigin: "https://persona.example.com"},
		{PublicURL: "https://persona.example.com", SandboxOrigin: "https://persona.example.com:8443"},
		{PublicURL: "https://persona.example.com", SandboxOrigin: "http://sandbox.example.net"},
		{PublicURL: "https://persona.example.com", SandboxOrigin: "https://sandbox.example.net/proxy"},
		{PublicURL: "https://persona.example.com", SandboxOrigin: "https://user:pass@sandbox.example.net"},
		{PublicURL: "https://persona.example.com", Preview: PreviewConfig{Domain: "preview.example.com"}, SandboxOrigin: "https://a.preview.example.com"},
	}
	for i, cfg := range badConfigs {
		if err := cfg.checkSandboxOrigin(); err == nil {
			t.Errorf("case %d (%q): expected checkSandboxOrigin error, got nil", i, cfg.SandboxOrigin)
		}
	}

	// Extensions cannot spoof sandbox_origin feature via extReport.
	h3 := newTestHub(t)
	h3.keepExtReport("extension", &extwire.Report{Features: []string{featureSandboxOrigin}})
	if slices.Contains(h3.features(), featureSandboxOrigin) {
		t.Fatalf("extension report spoofed %q", featureSandboxOrigin)
	}
}

func TestProbeSandboxOriginHealthAndCSP(t *testing.T) {
	// 1. Healthy sandbox server with strict CSP passes.
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; frame-ancestors https://persona.example.com")
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()

	cfg := &Config{PublicURL: "https://persona.example.com", SandboxOrigin: good.URL}
	if err := ProbeSandboxOrigin(context.Background(), cfg, good.Client()); err != nil {
		t.Fatalf("ProbeSandboxOrigin good server failed: %v", err)
	}

	// 2. Missing CSP header fails.
	noCSP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer noCSP.Close()
	if err := ProbeSandboxOrigin(context.Background(), &Config{PublicURL: "https://persona.example.com", SandboxOrigin: noCSP.URL}, noCSP.Client()); err == nil {
		t.Fatal("expected missing CSP header to fail probe")
	}

	// 3. Wildcard frame-ancestors * fails.
	wild := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors *")
		w.WriteHeader(http.StatusOK)
	}))
	defer wild.Close()
	if err := ProbeSandboxOrigin(context.Background(), &Config{PublicURL: "https://persona.example.com", SandboxOrigin: wild.URL}, wild.Client()); err == nil {
		t.Fatal("expected frame-ancestors * to fail probe")
	}
}
