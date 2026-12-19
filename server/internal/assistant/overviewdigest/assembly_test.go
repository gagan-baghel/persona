package overviewdigest_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TestRootWiringAssembly walks the real root assembly chain over httptest: the Service mux registers
// GET /api/v1/assistant/overview-digest (via Service.New -> overviewDigestRoutes), the overviewdigest handler
// calls the root *Service.OverviewDigestInput Source, which assembles the hydrated read/category/direction/
// schedule inputs, and Build writes the digest. It lives in the subpackage's external test so the assistant-root
// line/file ratchets are untouched (no root test file or lines added). A storeless in-memory service is enough
// for the empty-data path; the lifecycle reader assertion simply degrades to no signals.
func TestRootWiringAssembly(t *testing.T) {
	hub := assistant.NewBusHub(assistant.BusOptions{
		Hub:   "http://127.0.0.1:1",
		Token: "jb_test",
		Logf:  func(string, ...any) {},
	})
	svc := assistant.New(assistant.Options{Hub: hub, Logf: func(string, ...any) {}})

	if !containsRoute(svc.Routes(), assistantwire.RouteOverviewDigest) {
		t.Fatalf("root Service routes = %v; missing %s", svc.Routes(), assistantwire.RouteOverviewDigest)
	}
	if overviewdigest.RoutePattern != assistantwire.RouteOverviewDigest {
		t.Fatalf("RoutePattern alias = %q", overviewdigest.RoutePattern)
	}

	req := httptest.NewRequest("GET", "/api/v1/assistant/overview-digest?axis=category&limit=10", nil)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("assembly status = %d body = %s", rec.Code, rec.Body.String())
	}
	var d assistantwire.OverviewDigest
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("decode digest: %v body=%s", err, rec.Body.String())
	}
	if d.Axis != "category" {
		t.Fatalf("axis = %q, want category", d.Axis)
	}
	if d.GeneratedAt.IsZero() {
		t.Fatal("GeneratedAt must be populated by Build")
	}
	// Empty slices are omitempty on the wire, so a storeless service decodes them as nil; the web client
	// defaults missing arrays to empty. The assembly chain itself returned 200 with a valid digest.
	if len(d.TopN) != 0 || len(d.Clusters) != 0 {
		t.Fatalf("storeless assembly should be empty, got top=%d clusters=%d", len(d.TopN), len(d.Clusters))
	}
}

func containsRoute(routes []string, want string) bool {
	for _, r := range routes {
		if r == want {
			return true
		}
	}
	return false
}
