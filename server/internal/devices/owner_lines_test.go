package devices

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A node's report of its Agents' lines is the manager's alone: one the manager does not answer is refused, never
// passed on to the hub, while a manager that answers it gets it.
func TestOwnerLinesNeverReachTheHub(t *testing.T) {
	d := newTestDevices(t)
	var answered atomic.Bool
	d.opts.Answer = func(_ context.Context, _, method string, _ json.RawMessage) (any, bool, error) {
		if method == assistantwire.MethodOwnerLines && answered.Load() {
			return assistantwire.OwnerLinesResponse{Taken: 1}, true, nil
		}
		return nil, false, nil
	}
	f := d.host()
	hub := make(chan string, 4)
	f.request = func(_ context.Context, p devicewire.NodeCall) (json.RawMessage, error) {
		hub <- p.Method
		return json.RawMessage(`{}`), nil
	}
	n := &testNode{}
	connectedMachine(t, d, "box", n)
	call := func() (assistantwire.OwnerLinesResponse, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var out assistantwire.OwnerLinesResponse
		err := n.current().Call(ctx, assistantwire.MethodOwnerLines, assistantwire.OwnerLinesRequest{Lines: []assistantwire.OwnerLine{
			{SessionID: "11111111-2222-3333-4444-555555555555", Item: "u1#0", At: time.Now().UTC(), Text: "private words"}}}, &out)
		return out, err
	}
	var re *rpc.Error
	if _, err := call(); !errors.As(err, &re) || re.Code != "unavailable" {
		t.Fatalf("a report no one answers = %v, want refused as unavailable", err)
	}
	answered.Store(true)
	if out, err := call(); err != nil || out.Taken != 1 {
		t.Fatalf("a report the manager answers = %+v, %v", out, err)
	}
	select {
	case m := <-hub:
		t.Fatalf("%s reached the hub", m)
	default:
	}
}
