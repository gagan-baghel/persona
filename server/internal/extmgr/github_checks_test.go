//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
)

func TestGitHubChecksUsesOnlyTheWatchedHost(t *testing.T) {
	for _, tc := range []struct {
		host    string
		allowed bool
	}{
		{"", true}, {"GITHUB.COM", true}, {"github.example.com", false},
	} {
		c := proc.New(proc.Config{ID: "github", Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus}, Hosts: []string{githubAuthHost(tc.host)}}})
		if got := githubChecksPublicHost(c); got != tc.allowed {
			t.Errorf("host %q allowed %v, want %v", tc.host, got, tc.allowed)
		}
	}
}

func TestGitHubChecksDoesNotQueryOtherHost(t *testing.T) {
	var otherCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Local service discovery probes the server root without credentials.
		if r.Method == http.MethodGet && r.URL.Path == "/" && r.Header.Get("Authorization") == "" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/user" {
			_, _ = w.Write([]byte(`{"login":"tester"}`))
			return
		}
		otherCalls.Add(1)
		_, _ = w.Write([]byte(`{"head":{"sha":"abc"}}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := githubtest.Open(t, server.URL)
	h := newTestManager(t)
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{Host: "github.example.com"}}
	h.connectors = connector.NewRegistry(nil)
	if err := h.connectors.Add(c); err != nil {
		t.Fatal(err)
	}
	_, _, available, err := h.PRChecks(ctx, "example/repo", 12)
	if err != nil || available || otherCalls.Load() != 0 {
		t.Fatalf("available %v, error %v, wrong-host calls %d", available, err, otherCalls.Load())
	}
}

// The standard program must go through snapshot v1,
// including the host's validation and stable check identity.
func TestPRChecksVersionedReaderParity(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	var limited atomic.Bool
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Local service discovery probes the server root without credentials.
		if r.Method == http.MethodGet && r.URL.Path == "/" && r.Header.Get("Authorization") == "" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/user" {
			_, _ = w.Write([]byte(`{"login":"tester"}`))
			return
		}
		calls.Add(1)
		if limited.Load() {
			w.Header().Set("Retry-After", "180")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"secondary rate limit"}`))
			return
		}
		switch r.URL.Path {
		case "/repos/example/repo/pulls/12":
			_, _ = w.Write([]byte(`{"head":{"sha":"` + head + `"}}`))
		case "/repos/example/repo/commits/" + head + "/check-runs":
			_, _ = w.Write([]byte(`{"total_count":1,"check_runs":[{"id":1,"name":"lint","status":"completed","conclusion":"failure","app":{"slug":"github-actions"},"output":{"title":"details"}}]}`))
		case "/repos/example/repo/commits/" + head + "/status":
			_, _ = w.Write([]byte(`{"total_count":1,"statuses":[{"context":"preview","state":"pending"}]}`))
		default:
			t.Errorf("unexpected snapshot request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := githubtest.Open(t, upstream.URL)
	h := newTestManager(t)
	h.connectors = connector.NewRegistry(nil)
	if err := h.connectors.Add(c); err != nil {
		t.Fatal(err)
	}
	want, ok := parseGitHubSnapshot(validSnapshot, "example/repo", 12)
	got, reset, available, err := h.PRChecks(ctx, "example/repo", 12)
	if !ok || err != nil || !available || !reset.IsZero() || calls.Load() != 4 || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot=%+v want=%+v available=%v reset=%v calls=%d err=%v", got, want, available, reset, calls.Load(), err)
	}
	limited.Store(true)
	for range 2 {
		_, reset, available, err = h.PRChecks(ctx, "example/repo", 12)
		if err != nil || !available || calls.Load() != 5 || reset.Before(time.Now().Add(2*time.Minute)) || reset.After(time.Now().Add(4*time.Minute)) {
			t.Fatalf("rate limit: available=%v reset=%v calls=%d err=%v", available, reset, calls.Load(), err)
		}
	}
}
