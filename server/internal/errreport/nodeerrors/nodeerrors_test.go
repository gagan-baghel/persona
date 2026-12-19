package nodeerrors

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/errreport"
)

// Report makes the stderr tee report error lines as source node; at most perMinute a minute are queued; Run with no
// peer ends with its context.
func TestReportsGoOutAtMostPerMinute(t *testing.T) {
	tee := errreport.Stderr.(*errreport.Tee)
	build, on, sink, w := tee.Build, tee.On, tee.Sink, tee.W
	defer func() { tee.Build, tee.On, tee.Sink, tee.W = build, on, sink, w }()
	tee.W = &bytes.Buffer{}
	Report("v9.9.9")
	for range perMinute + 10 {
		_, _ = tee.Write([]byte("2026/12/18 10:00:00 node: tmux failed: exit status 1\n"))
	}
	if n := len(outbox.queue); n != perMinute {
		t.Fatalf("%d queued, want %d", n, perMinute)
	}
	r := <-outbox.queue
	if r.Source != wire.ErrorSourceNode || r.Release != "v9.9.9" || r.Kind != wire.ErrorKindLog {
		t.Errorf("report %+v", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Run(ctx, nil); close(done) }() // no peer: what it takes is dropped
	cancel()
	<-done
}

// The package-level log, which most of a node's lines go through, reports its error lines too, still writing where it
// wrote; a second Report puts no second tee on it.
func TestPackageLogReports(t *testing.T) {
	tee := errreport.Stderr.(*errreport.Tee)
	build, on, sink, before := tee.Build, tee.On, tee.Sink, log.Writer()
	var out bytes.Buffer
	log.SetOutput(&out)
	defer func() { tee.Build, tee.On, tee.Sink = build, on, sink; log.SetOutput(before) }()
	outbox.mu.Lock()
	outbox.minute, outbox.sent = time.Time{}, 0
	outbox.mu.Unlock()
	for len(outbox.queue) > 0 {
		<-outbox.queue
	}
	Report("v9.9.9")
	Report("v9.9.9")
	log.Printf("node: terminal close failed: exit status 1")
	if !strings.Contains(out.String(), "terminal close failed") {
		t.Errorf("the line was not written where the log writes: %q", out.String())
	}
	if n := len(outbox.queue); n != 1 {
		t.Fatalf("%d queued, want 1", n)
	}
	if r := <-outbox.queue; r.Source != wire.ErrorSourceNode || r.Release != "v9.9.9" {
		t.Errorf("report %+v", r)
	}
}
