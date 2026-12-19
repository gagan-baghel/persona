package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// featureSandboxOrigin is advertised in hello.features and trusted /api/v1/health ONLY when hub.json
// explicitly configures a valid cross-origin sandbox_origin for pure-Web Lane 2C (SEP-1865 double-iframe proxy).
// Zero-config single-domain deployments leave sandbox_origin empty and never advertise this feature.
const featureSandboxOrigin = "sandbox_origin"

// canonicalSandboxOrigin validates and normalizes sandbox_origin into "scheme://host[:port]".
// Non-loopback origins must use https://; path, query, fragment, and credentials are forbidden.
func canonicalSandboxOrigin(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	orig := canonicalPreviewOrigin(s, false)
	if orig == "" {
		return "", fmt.Errorf("sandbox_origin %q: must be a canonical http(s)://host[:port] origin without path, query, fragment, or credentials", raw)
	}
	u, err := url.Parse(orig)
	if err != nil {
		return "", fmt.Errorf("sandbox_origin %q: %w", raw, err)
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && !isLoopbackSandboxHost(host) {
		return "", fmt.Errorf("sandbox_origin %q: non-loopback sandbox_origin must use https://", raw)
	}
	return orig, nil
}

func isLoopbackSandboxHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// checkSandboxOrigin validates hub.json's optional sandbox_origin setting against the hub's own origins.
// Empty (the default) disables Lane 2C and returns nil.
func (c *Config) checkSandboxOrigin() error {
	if c == nil || strings.TrimSpace(c.SandboxOrigin) == "" {
		return nil
	}
	sandboxOrig, err := canonicalSandboxOrigin(c.SandboxOrigin)
	if err != nil {
		return err
	}
	su, _ := url.Parse(sandboxOrig)
	sandboxHost := strings.ToLower(su.Hostname())

	checkAgainst := func(label, raw string, allowPath bool) error {
		hubOrig := canonicalPreviewOrigin(raw, allowPath)
		if hubOrig == "" && !strings.Contains(raw, "://") && strings.TrimSpace(raw) != "" {
			hubOrig = canonicalPreviewOrigin("https://"+strings.TrimSpace(raw), allowPath)
		}
		if hubOrig == "" {
			return nil
		}
		if hubOrig == sandboxOrig {
			return fmt.Errorf("sandbox_origin %q must be strictly cross-origin from %s %q", sandboxOrig, label, raw)
		}
		if hu, err := url.Parse(hubOrig); err == nil && strings.ToLower(hu.Hostname()) == sandboxHost {
			return fmt.Errorf("sandbox_origin %q must use a distinct host from %s %q", sandboxOrig, label, raw)
		}
		return nil
	}
	if err := checkAgainst("public_url", c.PublicURL, true); err != nil {
		return err
	}
	for _, adv := range c.Public.Advertise {
		if err := checkAgainst("public.advertise", adv, true); err != nil {
			return err
		}
	}
	if c.Sharing != nil && c.Sharing.PublicOrigin != "" {
		if err := checkAgainst("sharing.public_origin", c.Sharing.PublicOrigin, false); err != nil {
			return err
		}
	}
	if previewDom, err := previewDomainOf(c.Preview.Domain); err == nil && previewDom != "" {
		if hostMatchesPreviewDomain(sandboxHost, previewDom) {
			return fmt.Errorf("sandbox_origin %q must not overlap preview.domain %q", sandboxOrig, previewDom)
		}
	}
	return nil
}

// sandboxOrigin returns the canonical sandbox_origin when validly configured, else "".
func (h *Hub) sandboxOrigin() string {
	if h.cfg == nil || strings.TrimSpace(h.cfg.SandboxOrigin) == "" {
		return ""
	}
	if h.cfg.checkSandboxOrigin() != nil {
		return ""
	}
	orig, err := canonicalSandboxOrigin(h.cfg.SandboxOrigin)
	if err != nil {
		return ""
	}
	return orig
}

func (h *Hub) sandboxOriginEnabled() bool { return h.sandboxOrigin() != "" }

// sandboxOriginFeatures returns featureSandboxOrigin only when sandbox_origin is validly configured.
// Read statically by scripts/test/test_doc_wire.py: returns must stay []string{…} or nil.
func (h *Hub) sandboxOriginFeatures() []string {
	if !h.sandboxOriginEnabled() {
		return nil
	}
	return []string{featureSandboxOrigin}
}

// ProbeSandboxOrigin performs a health and CSP header check against the configured sandbox_origin
// (no redirects followed, bounded timeout) to confirm the external Lane 2C proxy is reachable and isolated.
func ProbeSandboxOrigin(ctx context.Context, cfg *Config, client *http.Client) error {
	if cfg == nil || strings.TrimSpace(cfg.SandboxOrigin) == "" {
		return errors.New("sandbox_origin is not configured")
	}
	if err := cfg.checkSandboxOrigin(); err != nil {
		return err
	}
	orig, err := canonicalSandboxOrigin(cfg.SandboxOrigin)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	// Copy client to guarantee redirects are never followed to another origin.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, orig+"/", nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("sandbox_origin probe failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sandbox_origin probe returned HTTP %d, want 200", resp.StatusCode)
	}
	csp := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Security-Policy")))
	if csp == "" {
		return errors.New("sandbox_origin probe response missing Content-Security-Policy header")
	}
	if !strings.Contains(csp, "default-src") && !strings.Contains(csp, "sandbox") {
		return errors.New("sandbox_origin Content-Security-Policy must enforce default-src or sandbox")
	}
	if strings.Contains(csp, "frame-ancestors *") {
		return errors.New("sandbox_origin Content-Security-Policy must not allow frame-ancestors *")
	}
	return nil
}
