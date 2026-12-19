package shareproxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func freeLoopbackAddr(t *testing.T) (addr, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requireNoError(t, err)
	addr = ln.Addr().String()
	_ = ln.Close()
	_, port, _ = net.SplitHostPort(addr)
	return addr, port
}

func waitProxyReady(t *testing.T, client *http.Client, addr, port string, serveDone <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/share/"+testToken, nil)
		req.Host = "share.example.test:" + port
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("readiness status %d", resp.StatusCode)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("shareproxy listener did not become ready")
		}
		select {
		case err := <-serveDone:
			t.Fatalf("Serve exited before becoming ready: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestServeDrainsInFlightRequestBeforeReturning(t *testing.T) { checkShutdown(t, false) }
func TestServeForcesCloseAfterShutdownGrace(t *testing.T)        { checkShutdown(t, true) }

func awaitResult[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func checkShutdown(t *testing.T, forced bool) {
	t.Helper()
	token, body := strings.Repeat("B", 64), "{\"drained\":true}"
	if forced {
		token, body = strings.Repeat("C", 64), "{}"
		old := shutdownGrace
		shutdownGrace = 100 * time.Millisecond
		t.Cleanup(func() { shutdownGrace = old })
	}
	entered, release := make(chan struct{}), make(chan struct{})
	markEntered := sync.OnceFunc(func() { close(entered) })
	unblock := sync.OnceFunc(func() { close(release) })
	up := httptest.NewServer(acknowledged(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, token) {
			markEntered()
			if forced {
				<-release
			} else {
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	})))
	defer up.Close()
	defer unblock()
	addr, port := freeLoopbackAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, Config{Listen: addr, Upstream: up.URL, PublicOrigin: "http://share.example.test:" + port, IngressKey: testIngressKey})
	}()
	waitProxyReady(t, &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}, addr, port, served)
	type result struct {
		status int
		body   string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/public/agent-shares/"+token, nil)
		req.Host = "share.example.test:" + port
		client := &http.Client{Timeout: 5 * time.Second}
		if !forced {
			client.Transport = &http.Transport{DisableKeepAlives: true}
		}
		res, err := client.Do(req)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		done <- result{res.StatusCode, string(b), err}
	}()
	awaitResult(t, entered, 5*time.Second, "upstream entry")
	cancel()
	if forced {
		requireNoError(t, awaitResult(t, served, 3*time.Second, "forced shutdown"))
		unblock()
		awaitResult(t, done, 5*time.Second, "client exit")
		return
	}
	select {
	case err := <-served:
		t.Fatalf("Serve returned during drain: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	if res := awaitResult(t, done, 5*time.Second, "drained response"); res.err != nil || res.status != 200 || res.body != body {
		t.Fatalf("drained response %+v, want HTTP 200 with %s", res, body)
	}
	requireNoError(t, awaitResult(t, served, 5*time.Second, "clean shutdown"))
}
