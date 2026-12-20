package localext

import (
	"context"
	"maps"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func NowTime(c *assistantwire.VisibilityCache[Key, Snapshots]) time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func ClearLocked(c *assistantwire.VisibilityCache[Key, Snapshots]) {
	c.Decisions = nil
	c.Snapshots = Snapshots{}
	c.Flights = nil
}

// PrepareCatalog retires older Assistant discovery flights only after the resident has released the session.
func PrepareCatalog(c *assistantwire.VisibilityCache[Key, Snapshots], id, digest string) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	c.Snapshots.Prepare(id, digest)
	maps.DeleteFunc(c.Flights, func(k assistantwire.FlightKey[Key], _ *assistantwire.DiscoverFlight) bool {
		return k.Key.ForAssistant(id)
	})
}

// ProbePrepareAndWarm runs the launch catalog probe and its flight retirement first. Only after PrepareCatalog has
// finished may warm start; otherwise that preparation deletes the new discovery flight and discards its result.
func ProbePrepareAndWarm(
	ctx context.Context,
	c *assistantwire.VisibilityCache[Key, Snapshots],
	discover func(context.Context, assistantwire.MCPToolsQuery) (assistantwire.MCPToolsReply, error),
	session, id, cwd, set string,
	guest bool,
	warm func(),
) string {
	digest := Probe(ctx, discover, session, cwd, set, guest)
	if digest != "" && !guest {
		PrepareCatalog(c, id, digest)
	}
	if warm != nil {
		warm()
	}
	return digest
}

// EvictSession invalidates every discovery variant when a session's schema is outdated.
func EvictSession(c *assistantwire.VisibilityCache[Key, Snapshots], id string) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	c.Snapshots.Evict(id)
	maps.DeleteFunc(c.Flights, func(k assistantwire.FlightKey[Key], _ *assistantwire.DiscoverFlight) bool {
		return k.Key.ForSession(id)
	})
}
