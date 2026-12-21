package netproxy

import (
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestNetproxyHistory(t *testing.T) {
	t.Run("NETPROXY-PARSE", func(t *testing.T) { // 1218423885b7
		rng := rand.New(rand.NewPCG(0x8445b178a842d777, 1))
		for i := 0; i < 160; i++ {
			scheme := []string{"http", "socks5", "https"}[i%3]
			host := []string{"proxy.example", "[2001:db8::7]"}[rng.IntN(2)]
			port := []string{"", ":", ":0", ":65536", ":x", ":1", ":65535", ":" + strconv.Itoa(1+rng.IntN(65535))}[i%8]
			raw := scheme + "://user:fixture-marker@" + host + port + "/"
			for _, p := range []struct {
				parse func(string) (*url.URL, error)
				socks bool
			}{{Parse, false}, {ParseHTTPOrSOCKS5, true}} {
				ok := (scheme == "http" || p.socks && scheme == "socks5") && (port == "" || i%8 >= 5)
				u, err := p.parse(raw)
				if (err == nil) != ok || (u != nil) != ok {
					t.Fatalf("case %d: expected accepted=%v", i, ok)
				}
				if !ok {
					if strings.Contains(err.Error(), "fixture-marker") {
						t.Fatal("diagnostic contained userinfo")
					}
					continue
				}
				want := strings.TrimPrefix(port, ":")
				if port == "" {
					want = "80"
					if scheme == "socks5" {
						want = "1080"
					}
				}
				h, v, err := net.SplitHostPort(u.Host)
				if err != nil || h != strings.Trim(host, "[]") || v != want || u.Scheme != scheme {
					t.Fatalf("wrong authority %s", u.Host)
				}
			}
		}
	})
	t.Run("NETPROXY-ENVIRONMENT", func(t *testing.T) { // b203d210510b
		clearProxyEnv(t)
		t.Setenv("HTTP_PROXY", "http://plain.example:82")
		rng := rand.New(rand.NewPCG(0x5486fd2784814ed9, 1))
		for i := 0; i < 12; i++ {
			upper := i%2 == 0
			https, upperProxy := "lower.example:81", ""
			if upper {
				https = "upper.example:83"
				upperProxy = "http://" + https
			}
			setProxyVar(t, "HTTPS_PROXY", upperProxy, "http://lower.example:81")
			rule := []string{".example.test,192.0.2.0/24", "*", "site.example.test:8443"}[i%3]
			t.Setenv("NO_PROXY", rule)
			for _, override := range []string{"", "http://explicit.example:84"} {
				c, err := (Egress{Proxy: override}).HTTPClient(0)
				if err != nil {
					t.Fatal(err)
				}
				match := c.Transport.(*http.Transport).Proxy
				for _, n := range rng.Perm(8) {
					host := []string{"site.example.test", "site.example.test:8443", "192.0.2.7", "elsewhere.example"}[n%4]
					scheme := "https"
					want := https
					if n >= 4 {
						scheme = "http"
						want = "plain.example:82"
					}
					if rule == "*" || i%3 == 0 && n%4 != 3 || i%3 == 2 && n%4 == 1 {
						want = ""
					}
					if override != "" {
						want = "explicit.example:84"
					}
					req, _ := http.NewRequest("GET", scheme+"://"+host+"/", nil)
					var u *url.URL
					if match != nil {
						u, err = match(req)
					}
					if err != nil || (want == "") != (u == nil) || u != nil && u.Host != want {
						t.Fatalf("rule %q, %s %s: want %q, got %v (%v)", rule, scheme, host, want, u, err)
					}
				}
				c.CloseIdleConnections()
			}
		}
	})
}
