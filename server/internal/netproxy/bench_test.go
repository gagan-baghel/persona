package netproxy

import (
	"net/http"
	"testing"
)

func BenchmarkProxyParse(b *testing.B) {
	for b.Loop() {
		if _, err := ParseHTTPOrSOCKS5("http://proxy.example:3128"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProxyBypass(b *testing.B) {
	b.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	b.Setenv("NO_PROXY", ".example.test,192.0.2.0/24")
	client := EnvHTTPClient(0)
	defer client.CloseIdleConnections()
	proxy := client.Transport.(*http.Transport).Proxy
	req, _ := http.NewRequest(http.MethodGet, "https://service.example.test/status", nil)
	for b.Loop() {
		if u, err := proxy(req); u != nil || err != nil {
			b.Fatal("expected bypass")
		}
	}
}
