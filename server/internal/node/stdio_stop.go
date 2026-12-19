package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/node/hubwatch"
)

// A variable so the standalone node test can shorten it.
var hubSilence = hubwatch.DefaultSilence

// watchHub runs w until ctx ends, checking ten times per silence, and ends the connection with hubwatch.ErrSilent once the
// hub has been silent that long.
func (n *Node) watchHub(ctx context.Context, w *hubwatch.Watch, silence time.Duration, end context.CancelCauseFunc) {
	t := time.NewTicker(silence / 10)
	defer t.Stop()
	w.Run(ctx, silence, t.C, func(idle time.Duration) {
		n.logf("no frame from the hub for %s: ending this connection so a new one can take over", idle.Round(time.Second))
		end(hubwatch.ErrSilent)
	})
}
