// Package nodeerrors hands a node's own error reports to its manager (docs/extensions/extensions.md "Error reports"):
// the error lines of its log, as errreport.Stderr's tee and the package-level log's turn them into reports. The manager puts them through the
// same pipeline as the hub's and the apps' (scrubbing, fingerprints, rate limits) and drops them while no extension
// takes error reports. Nothing here blocks or logs: Put is called from inside the log's writer.
//
//persona:layer library
package nodeerrors

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/errreport"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	queueMost = 100             // reports waiting for a connection; more are dropped
	batchMost = 20              // reports in one event
	every     = 2 * time.Second // how often a batch that is not full goes
	perMinute = 30              // reports a minute at most, the manager's per-device limit
)

// outbox is the node's reports waiting to be sent, whichever connection sends them.
var outbox = struct {
	queue  chan wire.ErrorReport
	mu     sync.Mutex
	minute time.Time
	sent   int
}{queue: make(chan wire.ErrorReport, queueMost)}

// Report makes the node's error lines reports of source node at this release, from now on: those of the loggers that
// write to errreport.Stderr, and those of the package-level log (most of a node's lines), which then writes through a
// tee to where it wrote, unless it already writes through one. Call it before anything logs: a tee reads its settings
// unlocked.
func Report(release string) {
	build, on := errreport.Build{Source: wire.ErrorSourceNode, Release: release}, func() bool { return true }
	if t, ok := errreport.Stderr.(*errreport.Tee); ok {
		t.Build, t.On, t.Sink = build, on, Put
	}
	if _, teed := log.Writer().(*errreport.Tee); !teed {
		log.SetOutput(&errreport.Tee{W: log.Writer(), Build: build, On: on, Sink: Put})
	}
}

// Put queues one report; past perMinute in a minute, or with the queue full, it is dropped.
func Put(r wire.ErrorReport) {
	outbox.mu.Lock()
	now := time.Now()
	if now.Sub(outbox.minute) >= time.Minute {
		outbox.minute, outbox.sent = now, 0
	}
	full := outbox.sent >= perMinute
	if !full {
		outbox.sent++
	}
	outbox.mu.Unlock()
	if full {
		return
	}
	select {
	case outbox.queue <- r:
	default:
	}
}

// Run sends the queued reports to the manager on peer in batches until ctx ends (nodeproto.EventErrorReports); a
// node with no peer drops what it takes.
func Run(ctx context.Context, peer *rpc.Peer) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	var batch []wire.ErrorReport
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-outbox.queue:
			batch = append(batch, r)
			if len(batch) < batchMost {
				continue
			}
		case <-tick.C:
			if len(batch) == 0 {
				continue
			}
		}
		if peer != nil {
			_ = peer.Notify(nodeproto.EventErrorReports, map[string]any{"reports": batch}) // a lost connection loses them
		}
		batch = nil
	}
}
