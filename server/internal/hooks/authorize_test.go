package hooks

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestHubAskUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "rpc closed", err: rpc.ErrClosed, want: true},
		{name: "dropped after send", err: rpc.ErrDropped, want: true},
		{name: "eof", err: io.EOF, want: true},
		{name: "unexpected eof", err: io.ErrUnexpectedEOF, want: true},
		{name: "closed pipe", err: io.ErrClosedPipe, want: true},
		{name: "closed network connection", err: net.ErrClosed, want: true},
		{name: "manager cannot reach hub", err: &rpc.Error{Code: nodeproto.ErrHubAway, Message: "hub away"}, want: true},
		{name: "hub stopping", err: &rpc.Error{Code: "hub_stopping", Message: "hub stopping"}, want: true},
		{name: "hub state loading", err: &rpc.Error{Code: "state_loading", Message: "loading"}, want: true},
		{name: "temporarily unavailable", err: &rpc.Error{Code: "unavailable", Message: "unavailable"}, want: true},
		{name: "wrapped transport error", err: errors.Join(errors.New("interaction.create"), io.EOF), want: true},
		{name: "bad request", err: &rpc.Error{Code: "bad_request", Message: "bad interaction"}, want: false},
		{name: "deadline", err: context.DeadlineExceeded, want: false},
		{name: "caller canceled", err: context.Canceled, want: false},
		{name: "ordinary failure", err: errors.New("decode failed"), want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Unavailable(tc.err); got != tc.want {
				t.Fatalf("Unavailable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestAskOnceWithoutHubKeepsResumableCardAlive(t *testing.T) {
	var auth Authorizer
	for _, tc := range []struct {
		name      string
		resumable bool
		wantGone  bool
	}{
		{name: "resumable", resumable: true, wantGone: true},
		{name: "no stable id", resumable: false, wantGone: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok, err := auth.Authorize(context.Background(), nil, proto.Interaction{Resumable: tc.resumable}, "")
			if ok {
				t.Fatal("a missing hub must not answer the interaction")
			}
			if got := errors.Is(err, ErrDisconnected); got != tc.wantGone {
				t.Fatalf("ErrDisconnected = %v (%v), want %v", got, err, tc.wantGone)
			}
		})
	}
}

func TestWithdrawalClearsActiveCardBeforeRPCReturns(t *testing.T) {
	var asks ActiveAsks
	ix := proto.Interaction{SessionID: "session", ToolUseID: "call", Kind: proto.IxQuestion}
	plugin, cancel := context.WithCancel(t.Context())
	first, done := asks.Enter(plugin, ix)
	if !first || !asks.Active(ix.SessionID) || !asks.CoversAsk(ix.SessionID, ix.ToolUseID) {
		t.Fatal("question not active")
	}
	cancel()
	if asks.Active(ix.SessionID) || asks.CoversAsk(ix.SessionID, ix.ToolUseID) {
		t.Fatal("withdrawn card still actionable")
	}
	first, finish := asks.Enter(t.Context(), ix)
	if !first || done() || !asks.Active(ix.SessionID) || !finish() || finish() {
		t.Fatal("late completion changed replacement card")
	}
}
