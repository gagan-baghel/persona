package netdiag

import (
	"context"
	"io"
	"log"
	"testing"
)

// The hub in office network mode stops this process's tailcat endpoint once and for good; with none, nothing happens.
func TestStopTailcat(t *testing.T) {
	StopTailcat() // none served: nothing to stop
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tailcatStop.Store(&tailcatEndpoint{cancel: cancel, logger: log.New(io.Discard, "", 0)})
	StopTailcat()
	if ctx.Err() == nil {
		t.Fatal("the endpoint's context is still live")
	}
	if tailcatStop.Load() != nil {
		t.Fatal("the endpoint is still recorded")
	}
}
