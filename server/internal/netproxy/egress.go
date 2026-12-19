// Package netproxy configures outbound HTTP and SOCKS5 proxies.
package netproxy

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"golang.org/x/net/http/httpproxy"
)

// Parse accepts an optional HTTP proxy and normalizes its port without exposing credentials.
func Parse(raw string) (*url.URL, error) { return parseProxy(raw, false) }

// ParseHTTPOrSOCKS5 also accepts socks5:// proxies, with 1080 as the default port.
func ParseHTTPOrSOCKS5(raw string) (*url.URL, error) { return parseProxy(raw, true) }

func parseProxy(raw string, allowSOCKS bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme == "http" || allowSOCKS && u.Scheme == "socks5") &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
		if address, err := DialAddress(u); err == nil {
			u.Host = address
			return u, nil
		}
	}
	format := "http://[user:pass@]host:port"
	if allowSOCKS {
		format += " or socks5://[user:pass@]host:port"
	}
	return nil, fmt.Errorf("proxy must be %s, got %q", format, redact(raw))
}

var errInvalidProxy = errors.New("invalid proxy")
var defaultPorts = map[string]string{"": "80", "http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}

// DialAddress validates the proxy authority and supplies the default port.
func DialAddress(u *url.URL) (string, error) {
	if u == nil {
		return "", errInvalidProxy
	}
	port := defaultPorts[strings.ToLower(u.Scheme)]
	if host, p, err := net.SplitHostPort(u.Host); err == nil {
		if host != "" && !strings.ContainsAny(host, "[]") && ValidPort(p) {
			if port == "" {
				return "", errors.New("unsupported proxy scheme")
			}
			return u.Host, nil
		}
		return "", errInvalidProxy
	}
	host := u.Hostname()
	if port == "" || host == "" || strings.ContainsAny(host, "[]") || (u.Host != host && u.Host != "["+host+"]") {
		return "", errInvalidProxy
	}
	if u.Host == host && strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return "", errInvalidProxy
		}
	}
	return net.JoinHostPort(host, port), nil
}

// ValidPort accepts a decimal service port, including leading zeros.
func ValidPort(s string) bool {
	n := 0
	for i := range len(s) {
		d := s[i] - '0'
		n = 10*n + int(d)
		if d > 9 || n > 65535 {
			return false
		}
	}
	return n != 0
}

// HTTPClient uses an explicit proxy or dials directly when it is nil.
func HTTPClient(proxy *url.URL, timeout time.Duration) *http.Client {
	if proxy == nil {
		return httpClient(nil, timeout)
	}
	return httpClient(http.ProxyURL(proxy), timeout)
}

func envProxyConfig() *httpproxy.Config {
	return &httpproxy.Config{
		HTTPProxy:  cmp.Or(os.Getenv("HTTP_PROXY"), os.Getenv("http_proxy")),
		HTTPSProxy: cmp.Or(os.Getenv("HTTPS_PROXY"), os.Getenv("https_proxy")),
		NoProxy:    cmp.Or(os.Getenv("NO_PROXY"), os.Getenv("no_proxy")),
		CGI:        os.Getenv("REQUEST_METHOD") != "",
	}
}

// redact removes credentials before the last '@' so malformed proxy errors cannot leak passwords.
func redact(raw string) string {
	if at := strings.LastIndexByte(raw, '@'); at >= 0 {
		return schemePrefix.FindString(raw[:at]) + "xxxxx" + raw[at:]
	}
	return raw
}

// EnvHTTPClient snapshots the proxy environment when the client is created.
func EnvHTTPClient(timeout time.Duration) *http.Client {
	match := envProxyConfig().ProxyFunc()
	// Cache the first authority in this environment snapshot.
	type decision struct {
		scheme, host string
		proxy        *url.URL
	}
	var first atomic.Pointer[decision]
	return httpClient(func(r *http.Request) (*url.URL, error) {
		u := r.URL
		d := first.Load()
		if d != nil && d.host == u.Host && d.scheme == u.Scheme {
			return d.proxy, nil
		}
		p, err := match(u)
		if d == nil && err == nil && len(u.Host) <= 255 && (u.Scheme == "http" || u.Scheme == "https") {
			first.CompareAndSwap(nil, &decision{strings.Clone(u.Scheme), strings.Clone(u.Host), p})
		}
		return p, err
	}, timeout)
}

func httpClient(proxy func(*http.Request) (*url.URL, error), timeout time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = proxy
	return &http.Client{Timeout: timeout, Transport: t}
}

// schemePrefix matches a URL's leading "scheme://".
var schemePrefix = lazyre.New(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// Egress uses a configured HTTP proxy or inherits the process environment.
type Egress struct {
	Proxy string `json:"proxy,omitempty"`
}

// HTTPClient rejects a malformed explicit proxy.
func (e Egress) HTTPClient(timeout time.Duration) (*http.Client, error) {
	u, err := Parse(e.Proxy)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return EnvHTTPClient(timeout), nil
	}
	return HTTPClient(u, timeout), nil
}
