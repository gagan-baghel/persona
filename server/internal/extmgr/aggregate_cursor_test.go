package extmgr

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func aggregateCursorConfig(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newAggregateCursorServer(t *testing.T, config string) *httptest.Server {
	t.Helper()
	h := New(Options{Dir: t.TempDir(), ConfigFile: config, Logf: t.Logf})
	mux := http.NewServeMux()
	h.aggregateCursorRoutes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func getAggregateCursor(t *testing.T, server *httptest.Server, cursor, ifNoneMatch string) *http.Response {
	t.Helper()
	target := server.URL + assistantwire.AggregateCursorPath
	if cursor != "" {
		target += "?cursor=" + url.QueryEscape(cursor)
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// The route is off by default, and an extension's token reads it only with agents.read.
func TestAggregateCursorRouteDefaultsOffAndIsScoped(t *testing.T) {
	if assistantwire.AggregateCursorDefaultEnabled {
		t.Fatal("aggregate cursor must default to off")
	}
	if got := extwire.RouteScopes[assistantwire.AggregateCursorRoute]; got != extwire.ScopeAgentsRead {
		t.Fatalf("aggregate cursor scope %q, want %q", got, extwire.ScopeAgentsRead)
	}
	server := newAggregateCursorServer(t, aggregateCursorConfig(t, `{}`))
	resp := getAggregateCursor(t, server, "not-a-cursor", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("disabled route: %d", resp.StatusCode)
	}
	var failure assistantwire.AggregateCursorErrorResponse
	if err := json.NewDecoder(resp.Body).Decode(&failure); err != nil {
		t.Fatal(err)
	}
	if failure.Error.Code != assistantwire.AggregateCursorErrorDisabled {
		t.Fatalf("disabled error %+v", failure.Error)
	}
}

// With the switch on and no registered source the route answers an empty page, not an error, and the page's ETag
// makes the next poll a 304.
func TestAggregateCursorRouteEmptyPageAndETag(t *testing.T) {
	server := newAggregateCursorServer(t, aggregateCursorConfig(t, `{"assistant":{"aggregate_cursor":true}}`))
	resp := getAggregateCursor(t, server, "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enabled route: %d", resp.StatusCode)
	}
	var page assistantwire.AggregateCursorPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if page.NextCursor == "" || page.More || len(page.Changes) != 0 {
		t.Fatalf("empty page %+v", page)
	}
	tag := resp.Header.Get("ETag")
	if tag == "" {
		t.Fatal("missing ETag")
	}
	notModified := getAggregateCursor(t, server, string(page.NextCursor), "W/"+tag)
	if notModified.StatusCode != http.StatusNotModified {
		t.Fatalf("unchanged poll: %d", notModified.StatusCode)
	}
	if body, _ := io.ReadAll(notModified.Body); len(body) != 0 {
		t.Fatalf("304 body %q", body)
	}
}

// The switch reads the nested assistant object and the older dotted top-level key alike.
func TestAggregateCursorFlagShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"missing", `{}`, false},
		{"nested off", `{"assistant":{"aggregate_cursor":false}}`, false},
		{"nested on", `{"assistant":{"aggregate_cursor":true}}`, true},
		{"dotted on", `{"assistant.aggregate_cursor":true}`, true},
		{"broken", `{"assistant":42}`, false},
	} {
		h := New(Options{Dir: t.TempDir(), ConfigFile: aggregateCursorConfig(t, tc.raw), Logf: t.Logf})
		if got := h.aggregateCursorEnabled(); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
