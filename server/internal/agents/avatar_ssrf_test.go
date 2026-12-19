package agents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestDecodeAvatarBlocksLoopbackSSRF(t *testing.T) {
	ctx := context.Background()

	t.Run("ipv4_loopback_not_dialed", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		var dialed atomic.Bool
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				dialed.Store(true)
				_ = c.Close()
			}
		}()

		if _, err := decodeAvatar(ctx, "https://"+ln.Addr().String()+"/avatar.png"); err == nil {
			t.Fatal("expected error fetching loopback IPv4 avatar URL")
		}
		if dialed.Load() {
			t.Fatal("decodeAvatar dialed loopback IPv4 address")
		}
	})

	t.Run("localhost_not_dialed", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		_, port, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			t.Fatalf("split host port: %v", err)
		}

		var dialed atomic.Bool
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				dialed.Store(true)
				_ = c.Close()
			}
		}()

		if _, err := decodeAvatar(ctx, "https://localhost:"+port+"/avatar.png"); err == nil {
			t.Fatal("expected error fetching localhost avatar URL")
		}
		if dialed.Load() {
			t.Fatal("decodeAvatar dialed localhost")
		}
	})

	t.Run("ipv6_loopback_not_dialed", func(t *testing.T) {
		ln, err := net.Listen("tcp6", "[::1]:0")
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		defer ln.Close()

		var dialed atomic.Bool
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				dialed.Store(true)
				_ = c.Close()
			}
		}()

		if _, err := decodeAvatar(ctx, "https://"+ln.Addr().String()+"/avatar.png"); err == nil {
			t.Fatal("expected error fetching loopback IPv6 avatar URL")
		}
		if dialed.Load() {
			t.Fatal("decodeAvatar dialed loopback IPv6 address")
		}
	})

	t.Run("userinfo_rejected_before_dial", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		var dialed atomic.Bool
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				dialed.Store(true)
				_ = c.Close()
			}
		}()

		if _, err := decodeAvatar(ctx, "https://user:pass@"+ln.Addr().String()+"/avatar.png"); err == nil {
			t.Fatal("expected error for URL containing userinfo")
		}
		if dialed.Load() {
			t.Fatal("decodeAvatar dialed URL containing userinfo")
		}
	})
}

func TestDecodeAvatarRedirectHardening(t *testing.T) {
	ctx := context.Background()
	pngBytes := tinyPNG(t)

	t.Run("rejects_https_to_http_downgrade", func(t *testing.T) {
		var httpHit atomic.Bool
		httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			httpHit.Store(true)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}))
		defer httpSrv.Close()

		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, httpSrv.URL+"/secret.png", http.StatusFound)
		}))
		defer tlsSrv.Close()

		old := avatarHTTP
		avatarHTTP = tlsSrv.Client()
		defer func() { avatarHTTP = old }()

		if _, err := decodeAvatar(ctx, tlsSrv.URL+"/avatar"); err == nil {
			t.Fatal("expected error when HTTPS avatar redirects to plain HTTP")
		}
		if httpHit.Load() {
			t.Fatal("decodeAvatar followed redirect to plain HTTP endpoint")
		}
	})

	t.Run("strips_referer_and_caps_redirect_chain", func(t *testing.T) {
		var sawReferer atomic.Bool
		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/once":
				http.Redirect(w, r, "/final", http.StatusFound)
			case "/final":
				if r.Header.Get("Referer") != "" {
					sawReferer.Store(true)
				}
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			case "/hop0":
				http.Redirect(w, r, "/hop1", http.StatusFound)
			case "/hop1":
				http.Redirect(w, r, "/hop2", http.StatusFound)
			case "/hop2":
				http.Redirect(w, r, "/hop3", http.StatusFound)
			case "/hop3":
				http.Redirect(w, r, "/final", http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		}))
		defer tlsSrv.Close()

		old := avatarHTTP
		avatarHTTP = tlsSrv.Client()
		defer func() { avatarHTTP = old }()

		if a, err := decodeAvatar(ctx, tlsSrv.URL+"/once"); err != nil || a.ContentType != "image/png" {
			t.Fatalf("single HTTPS redirect failed: avatar=%+v err=%v", a, err)
		}
		if sawReferer.Load() {
			t.Fatal("decodeAvatar leaked Referer header on redirect")
		}
		if _, err := decodeAvatar(ctx, tlsSrv.URL+"/hop0"); err == nil {
			t.Fatal("expected error when redirect chain exceeds limit")
		}
	})
}

func TestDecodeAvatarBlocksPrivateAndMetadataIPs(t *testing.T) {
	cases := []struct {
		name string
		ips  []net.IPAddr
	}{
		{name: "rfc1918_10", ips: []net.IPAddr{{IP: net.IPv4(10, 0, 0, 1)}}},
		{name: "rfc1918_172", ips: []net.IPAddr{{IP: net.IPv4(172, 16, 0, 1)}}},
		{name: "rfc1918_192", ips: []net.IPAddr{{IP: net.IPv4(192, 168, 1, 1)}}},
		{name: "aws_gcp_imds", ips: []net.IPAddr{{IP: net.IPv4(169, 254, 169, 254)}}},
		{name: "alibaba_imds", ips: []net.IPAddr{{IP: net.IPv4(100, 100, 100, 200)}}},
		{name: "azure_wireserver", ips: []net.IPAddr{{IP: net.IPv4(168, 63, 129, 16)}}},
		{name: "cgnat", ips: []net.IPAddr{{IP: net.IPv4(100, 64, 0, 1)}}},
		{name: "ipv6_ula_imds", ips: []net.IPAddr{{IP: net.ParseIP("fd00:ec2::254")}}},
		{name: "ipv6_link_local_zone", ips: []net.IPAddr{{IP: net.ParseIP("fe80::1"), Zone: "en0"}}},
		{name: "mixed_dns_rebinding", ips: []net.IPAddr{
			{IP: net.ParseIP("93.184.216.34")},
			{IP: net.IPv4(127, 0, 0, 1)},
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dialCalled atomic.Bool
			client := newAvatarHTTPClientWith(
				func(_ context.Context, _ string) ([]net.IPAddr, error) {
					return tc.ips, nil
				},
				func(_ context.Context, _, _ string) (net.Conn, error) {
					dialCalled.Store(true)
					return nil, net.ErrClosed
				},
				func(*http.Request) (*url.URL, error) { return nil, nil },
				nil,
			)
			old := avatarHTTP
			avatarHTTP = client
			defer func() { avatarHTTP = old }()

			if _, err := decodeAvatar(context.Background(), "https://avatar.example/pic.png"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if dialCalled.Load() {
				t.Fatalf("dialer was invoked for disallowed destination %s", tc.name)
			}
		})
	}
}

func TestDecodeAvatarRedirectToPrivateHostBlocked(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://internal.example/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	srvAddr := srv.Listener.Addr().String()
	var mu sync.Mutex
	var dialed []string

	client := newAvatarHTTPClientWith(
		func(_ context.Context, host string) ([]net.IPAddr, error) {
			switch host {
			case "public.example":
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			case "internal.example":
				return []net.IPAddr{{IP: net.IPv4(169, 254, 169, 254)}}, nil
			default:
				return nil, &net.DNSError{Err: "no such host", Name: host}
			}
		},
		func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			dialed = append(dialed, address)
			mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, srvAddr)
		},
		func(*http.Request) (*url.URL, error) { return nil, nil },
		&tls.Config{InsecureSkipVerify: true},
	)

	old := avatarHTTP
	avatarHTTP = client
	defer func() { avatarHTTP = old }()

	if _, err := decodeAvatar(context.Background(), "https://public.example/avatar.png"); err == nil {
		t.Fatal("expected error when public avatar redirects to private metadata host")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Fatalf("unexpected dial targets: %v", dialed)
	}
}

func TestDecodeAvatarPinsNumericIPDirectAndThroughProxy(t *testing.T) {
	pngBytes := tinyPNG(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()
	srvAddr := srv.Listener.Addr().String()

	t.Run("direct_pinned_numeric", func(t *testing.T) {
		var mu sync.Mutex
		var dialed []string

		client := newAvatarHTTPClientWith(
			func(_ context.Context, host string) ([]net.IPAddr, error) {
				if host != "cdn.example" {
					t.Errorf("unexpected lookup host %q", host)
				}
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			},
			func(ctx context.Context, network, address string) (net.Conn, error) {
				mu.Lock()
				dialed = append(dialed, address)
				mu.Unlock()
				return (&net.Dialer{}).DialContext(ctx, network, srvAddr)
			},
			func(*http.Request) (*url.URL, error) { return nil, nil },
			&tls.Config{InsecureSkipVerify: true},
		)

		old := avatarHTTP
		avatarHTTP = client
		defer func() { avatarHTTP = old }()

		av, err := decodeAvatar(context.Background(), "https://cdn.example/avatar.png")
		if err != nil {
			t.Fatalf("decodeAvatar failed: %v", err)
		}
		if av.ContentType != "image/png" || !bytes.Equal(av.Data, pngBytes) {
			t.Fatalf("unexpected avatar: contentType=%q len=%d", av.ContentType, len(av.Data))
		}
		mu.Lock()
		defer mu.Unlock()
		if len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
			t.Fatalf("expected pinned numeric dial 93.184.216.34:443, got %v", dialed)
		}
	})

	t.Run("proxy_connect_uses_pinned_numeric", func(t *testing.T) {
		proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen proxy: %v", err)
		}
		defer proxyLn.Close()

		var mu sync.Mutex
		var connectTarget string
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, err := proxyLn.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			br := bufio.NewReader(c)
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			mu.Lock()
			connectTarget = req.Host
			mu.Unlock()
			if req.Method != http.MethodConnect {
				_, _ = io.WriteString(c, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
				return
			}
			backend, err := net.Dial("tcp", srvAddr)
			if err != nil {
				_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
				return
			}
			defer backend.Close()
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
			go func() {
				_, _ = io.Copy(backend, br)
				if tc, ok := backend.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}()
			_, _ = io.Copy(c, backend)
		}()

		proxyURL, err := url.Parse("http://" + proxyLn.Addr().String())
		if err != nil {
			t.Fatalf("parse proxy url: %v", err)
		}

		client := newAvatarHTTPClientWith(
			func(_ context.Context, _ string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			},
			nil,
			func(*http.Request) (*url.URL, error) { return proxyURL, nil },
			&tls.Config{InsecureSkipVerify: true},
		)

		old := avatarHTTP
		avatarHTTP = client
		defer func() { avatarHTTP = old }()

		av, err := decodeAvatar(context.Background(), "https://cdn.example/avatar.png")
		if err != nil {
			t.Fatalf("decodeAvatar through proxy failed: %v", err)
		}
		if av.ContentType != "image/png" || !bytes.Equal(av.Data, pngBytes) {
			t.Fatalf("unexpected avatar through proxy: contentType=%q len=%d", av.ContentType, len(av.Data))
		}
		client.CloseIdleConnections()
		<-done

		mu.Lock()
		got := connectTarget
		mu.Unlock()
		if got != "93.184.216.34:443" || strings.Contains(got, "cdn.example") {
			t.Fatalf("expected CONNECT to pinned numeric IP 93.184.216.34:443, got %q", got)
		}
	})
}
