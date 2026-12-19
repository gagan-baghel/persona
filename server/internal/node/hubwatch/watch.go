// Package hubwatch monitors the stdin connection between a standalone node and its hub.
//
//persona:layer library
package hubwatch

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// ReadUntilDone is r until ctx ends: from then on a Read fails with ctx's cause at once, also the one that was
// waiting. release drops the watch on ctx once the reader is no longer used.
//
// `personad node --stdio` reads the hub from stdin, and the pipe or socket sshd hands it is a blocking descriptor:
// Close does not interrupt a read on it and it takes no deadline. A node told to stop (SIGTERM cancels ctx) stayed in
// that read, so Serve never returned, its cleanup never ran, and it went on answering the hub until it was killed
// (#23087). With this the read loop sees the connection end as it does at EOF. The goroutine reading r is left in its
// read, since nothing can end it, and drops what that read returns: the process exits right after Serve.
func ReadUntilDone(ctx context.Context, r io.Reader) (_ io.Reader, release func() bool) {
	pr, pw := io.Pipe()
	go func() {
		_, err := io.Copy(pw, r)
		_ = pw.CloseWithError(err) // nil is io.EOF to the reader: the hub went away
	}()
	// The write half is what gives the reader an error of its own; the first one stays (io.PipeWriter.CloseWithError).
	return pr, context.AfterFunc(ctx, func() { _ = pw.CloseWithError(context.Cause(ctx)) })
}

// A standalone stdio node on a half-open link waited for the hub forever (#30255). When the path to the hub dies and
// nothing tells this computer (no FIN, no RST), the hub misses two pings, closes its end and dials again, but here the
// read on stdin just waits: sshd notices only through its ClientAlive probes, minutes later, and until then this node
// keeps the hook and runtime sockets, so every node the hub starts meanwhile finds them served and exits
// (claimStandalone). So a node whose hub pings ends its connection once nothing at all has come from the hub for about
// five ping intervals, and exits, which frees the sockets for the next one. A hub that never pings is never cut.

// hubPingEvery mirrors the hub's pingInterval (server/internal/devices/paths_view.go): how often the hub pings every
// computer it drives.
const hubPingEvery = 30 * time.Second

// DefaultSilence is how long a standalone stdio node goes without a byte from a hub that has pinged it before it ends the
// connection: five ping intervals, and the hub's wait for an answer to one (pingWait there). The hub pings its
// computers one after another, so slow ones ahead of this one stretch the time between its pings past hubPingEvery
// (#10442); the margin keeps that from cutting a live link, and it is still far shorter than sshd's ClientAlive probes.
const DefaultSilence = 5*hubPingEvery + 5*time.Second

// ErrSilent is a stdio connection's end when its hub, after pinging it, sent nothing for DefaultSilence.
var ErrSilent = errors.New("no frame from the hub: the link to it is gone")

// Watch is what a standalone stdio node sees of its hub: when its last byte arrived, and whether it has pinged.
// Read stamps each read of in that returns bytes, in the goroutine ReadUntilDone starts, so a frame the read loop has
// not reached yet counts too; Observe, the peer's ObserveFrame, notes the first ping.
type Watch struct {
	in     io.Reader
	now    func() time.Time
	start  time.Time
	last   atomic.Int64 // when a read last returned bytes, as time since start
	pinged atomic.Bool
}

// New starts tracking reads of in using now to measure elapsed time.
func New(in io.Reader, now func() time.Time) *Watch {
	return &Watch{in: in, now: now, start: now()}
}

func (w *Watch) Read(b []byte) (int, error) {
	n, err := w.in.Read(b)
	if n > 0 {
		w.last.Store(int64(w.now().Sub(w.start)))
	}
	return n, err
}

// Observe arms the watch at the hub's first ping.
func (w *Watch) Observe(f rpc.FrameObservation) {
	if f.Inbound && f.Kind == rpc.FrameRequest && f.Name == "ping" {
		w.pinged.Store(true)
	}
}

// Run checks at every tick whether the hub, once it has pinged, has been silent for silence or longer, and if so
// calls end with how long, and returns. It also returns when ctx ends.
func (w *Watch) Run(ctx context.Context, silence time.Duration, ticks <-chan time.Time, end func(idle time.Duration)) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticks:
			if !w.pinged.Load() {
				continue
			}
			if idle := t.Sub(w.start) - time.Duration(w.last.Load()); idle >= silence {
				end(idle)
				return
			}
		}
	}
}
