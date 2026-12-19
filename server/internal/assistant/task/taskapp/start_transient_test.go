package taskapp

import (
	"errors"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestTransientStartErr(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{rpc.ErrClosed, true},
		{fmt.Errorf("box: %w", apierr.ErrOffline), true},
		{fmt.Errorf("wrapped: %w", rpc.ErrClosed), true},
		{&rpc.Error{Message: "rpc: connection closed"}, true}, // a link further on dropped
		{&rpc.Error{Code: proto.CodeTerminalNotReady, Message: "pane_send_failed: …"}, true},
		{&rpc.Error{Message: "session.start: no such launcher"}, false},
		{errors.New("launcher not found"), false},
	} {
		if got := TransientStartErr(c.err); got != c.want {
			t.Errorf("TransientStartErr(%v) = %v", c.err, got)
		}
	}
}
