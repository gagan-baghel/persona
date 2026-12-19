package localext

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestLeaderToolWatchRechecksLatePaneIdentity(t *testing.T) {
	for _, tc := range []struct{ name, previous, current, want string }{
		{"still unknown", "", "", "revision"},
		{"late leader", "", "leader", ""},
		{"same leader", "leader", "leader", "revision"},
		{"pane reused", "leader", "worker", ""},
		{"identity lost", "leader", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]string{"revision": "revision", "session": tc.previous})
			got := Query(raw, tc.current, false, true)
			if got.Revision != tc.want || got.SessionID.String() != tc.current || got.Assistant || !got.Guest {
				t.Fatalf("watch changed caller identity or reused a stale cursor: %v", got)
			}
		})
	}
}

func TestProbePrepareAndWarmStartsAfterFlightRetirement(t *testing.T) {
	var cache assistantwire.VisibilityCache[Key, Snapshots]
	key, ok := CacheKey(ClaudePrewarmQuery("chat", "/workspace", ""))
	if !ok {
		t.Fatal("Claude prewarm query is not cacheable")
	}
	fkey := assistantwire.FlightKey[Key]{Key: key}
	cache.Flights = map[assistantwire.FlightKey[Key]]*assistantwire.DiscoverFlight{
		fkey: {Done: make(chan struct{})},
	}
	discover := func(_ context.Context, q assistantwire.MCPToolsQuery) (assistantwire.MCPToolsReply, error) {
		if !q.CatalogOnly {
			t.Fatalf("launch probe query = %+v, want CatalogOnly", q)
		}
		return assistantwire.MCPToolsReply{CatalogDigest: "digest"}, nil
	}
	oldFlightStillPresent := false
	digest := ProbePrepareAndWarm(t.Context(), &cache, discover, "chat", "chat", "/workspace", "", false, func() {
		cache.Mu.Lock()
		_, oldFlightStillPresent = cache.Flights[fkey]
		cache.Flights[fkey] = &assistantwire.DiscoverFlight{Done: make(chan struct{})}
		cache.Mu.Unlock()
	})
	if digest != "digest" {
		t.Fatalf("catalog digest = %q", digest)
	}
	if oldFlightStillPresent {
		t.Fatal("PrepareCatalog did not retire the pre-existing flight before warm started")
	}
	cache.Mu.Lock()
	_, warmFlightPresent := cache.Flights[fkey]
	cache.Mu.Unlock()
	if !warmFlightPresent {
		t.Fatal("PrepareCatalog deleted the flight started by warm")
	}

	now := time.Unix(100, 0)
	cache.Mu.Lock()
	delete(cache.Flights, fkey)
	cache.Snapshots.Put(key, 0, 0, assistantwire.MCPToolsReply{Revision: "prewarm"}, now)
	cache.Mu.Unlock()
	if got, hit := cache.Snapshots.Get(key, 0, 0, now); !hit || got.Revision != "prewarm" {
		t.Fatalf("prewarm snapshot = %+v, hit=%v", got, hit)
	}
}

func TestCatalogProbe(t *testing.T) {
	for _, tc := range []struct {
		name, digest, want string
		err                error
	}{
		{"current", "new", "new", nil},
		{"legacy", "", "", nil},
		{"failed", "partial", "", errors.New("disconnected")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			discover := func(ctx context.Context, q assistantwire.MCPToolsQuery) (assistantwire.MCPToolsReply, error) {
				if _, ok := ctx.Deadline(); !ok || !q.CatalogOnly || !q.WithVisibility || !q.Assistant || q.SessionID != "session" || q.ToolSet != "restricted" || !q.Guest || q.CallerCwd != "workspace" {
					t.Fatalf("wrong scope: %+v", q)
				}
				return assistantwire.MCPToolsReply{CatalogDigest: tc.digest}, tc.err
			}
			if got := Probe(t.Context(), discover, "session", "workspace", "restricted", true); got != tc.want {
				t.Fatalf("got %q", got)
			}
		})
	}
}
