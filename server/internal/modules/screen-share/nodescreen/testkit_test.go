package nodescreen

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// rpcCode returns the rpc.Error code without failing the test; the Phone Screen tests compare codes in table flows.
func rpcCode(err error) string {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// eventually polls until ok or a 3s deadline.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(3 * time.Second)
	for !ok() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("never: %s", what)
		}
	}
}

// waitWithin polls until ok or the given deadline.
func waitWithin(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond) // sleep-ok: bounded poll backoff inside deadline-checked waitWithin; exits as soon as ok
	}
	t.Fatalf("never: %s", what)
}

// fakeInputHost stands in for the node core's Persona Input surface (screenport.InputHost).
type fakeInputHost struct {
	helperPath  string
	helperStamp string
	preflight   string
	rawCalls    int
	forgets     int
}

func (h *fakeInputHost) Helper(context.Context, func(string, ...any)) (string, string) {
	return h.helperPath, h.helperStamp
}

func (h *fakeInputHost) PreflightRaw(context.Context, string) string {
	h.rawCalls++
	return h.preflight
}

func (h *fakeInputHost) ForgetPermission() { h.forgets++ }
