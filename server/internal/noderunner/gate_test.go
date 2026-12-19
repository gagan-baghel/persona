package noderunner

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunnerGateForwardAndNodeGap(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "gate.sock")
	gate, base, err := newGateForwarder(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, "POST", base+"/key/v1/send?x=1", strings.NewReader("fixture"))
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			defer res.Body.Close()
			_, err = io.Copy(io.Discard, res.Body)
			if res.StatusCode != 503 {
				t.Errorf("status %d", res.StatusCode)
			}
		}
		result <- err
	}()
	// The Unix endpoint starts after the request. A second request must not be
	// dispatched when the node itself returns 503.
	var count atomic.Int32
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.URL.RequestURI() != "/key/v1/send?x=1" || string(body) != "fixture" {
			t.Error("gate request changed")
		}
		w.WriteHeader(503)
	})}
	defer srv.Close()
	go srv.Serve(ln)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("gate did not recover")
	}
	if count.Load() != 1 {
		t.Fatal("gate replayed a dispatched request")
	}
}

func TestRunnerGateDialWaitsForNodeAndCancels(t *testing.T) {
	// A unix socket path stays short: t.TempDir() on macOS is past the about 104 bytes bind accepts.
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		short, err := os.MkdirTemp("/tmp", "nrg-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(short) })
		dir = short
	}
	socket := filepath.Join(dir, "node.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	failed := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		c, err := dialRunnerGate(ctx, socket, func() {
			select {
			case failed <- struct{}{}:
			default:
			}
		})
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	select {
	case <-failed:
	case <-ctx.Done():
		t.Fatal("did not attempt absent node")
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("did not reconnect")
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := dialRunnerGate(cancelled, socket+"-absent", nil); err == nil {
		t.Fatal("ignored cancellation")
	}
}
