package shareproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func BenchmarkShareHeaders(b *testing.B) {
	h := http.Header{"Connection": {"keep-alive, ordinary"}}
	for b.Loop() {
		if hasUpgradeRequest(h) {
			b.Fatal("unexpected upgrade")
		}
	}
}

func BenchmarkShareBody(b *testing.B) {
	for _, size := range []int{1024, 64 << 10, maxResponse} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			payload := make([]byte, size)
			up := http.Header{"Content-Type": {"text/plain"}}
			b.SetBytes(int64(size))
			for b.Loop() {
				r := http.Response{StatusCode: 200, Header: up, Body: io.NopCloser(bytes.NewReader(payload)), ContentLength: int64(size)}
				body, err := boundedResponse(&r)
				if err != nil {
					b.Fatal(err)
				}
				releaseBody(body)
			}
		})
	}
}

func BenchmarkShareIngress(b *testing.B) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "share")
	}))
	defer s.Close()
	h, transport, err := handlerWithTransport(Config{Listen: ":18081", Upstream: s.URL, PublicOrigin: testOrigin, IngressKey: testIngressKey})
	if err != nil {
		b.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	req := httptest.NewRequest("GET", "/share/"+testToken, nil)
	req.Host = "share.example.test:18081"
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			b.Fatal(w.Code)
		}
	}
}
