package node

import (
	"context"
	"strings"
	"time"
)

// A hub that restarts on purpose (a deploy, an update, a slot switch behind the hub edge: docs/operations/hub-restart.md)
// is back within seconds, and the runtimes' sessions go on meanwhile (the resident node keeps them). Their Persona tool
// calls should go on too: a call made while the hub is away waits for it to come back instead of failing at once
// ("Persona hub is not connected"), as long as the hub went away no longer than hubSwitchWindow ago. A hub away longer
// than that, or one this node never had, fails the call at once as before.

// hubSwitchWindow is how long after the hub went away a tool call still waits for it: the apps' own grace after a
// restart (30 s), well past a slot switch (under 2 s) and a plain restart (5 to 8 s). A var for tests.
var hubSwitchWindow = 30 * time.Second

// hubGate is when the hub went away, under RuntimeHost.mu: back is closed when a hub is there again (nil while one is,
// and before the first), lost when the last one went away.
type hubGate struct {
	back chan struct{}
	lost time.Time
}

// upLocked: a hub is there (attach); whoever waits for it goes on.
func (g *hubGate) upLocked() {
	if g.back != nil {
		close(g.back)
		g.back = nil
	}
	g.lost = time.Time{}
}

// downLocked: the hub went away at now (detach).
func (g *hubGate) downLocked(now time.Time) {
	if g.back == nil {
		g.back = make(chan struct{})
		g.lost = now
	}
}

// awaitHub is the Node serving the hub, waiting for the next one while the hub is switching: gone for less than
// hubSwitchWindow. nil when there is none by the end of that window, ctx ends first, or the hub has been gone longer.
func (rh *RuntimeHost) awaitHub(ctx context.Context) runtimeEndpoint {
	for {
		rh.mu.Lock()
		n, back, lost := rh.hub.Load(), rh.hubGate.back, rh.hubGate.lost
		rh.mu.Unlock()
		if n != nil || back == nil {
			return n
		}
		left := time.Until(lost.Add(hubSwitchWindow))
		if left <= 0 {
			return nil
		}
		timer := time.NewTimer(left)
		select {
		case <-back: // attached; it may be gone again by the time it is read: look once more
			timer.Stop()
		case <-timer.C:
			return rh.current()
		case <-ctx.Done():
			timer.Stop()
			return nil
		}
	}
}

// mcpOpID is the operation id a tool call carries to the hub: the caller's (the Persona MCP server makes one per call,
// mcpserver), or a new one. It names the one call wherever it is answered, so an answer can be matched to it.
func mcpOpID(id string) string {
	if id = strings.TrimSpace(id); id != "" {
		return id
	}
	return newUUID()
}
