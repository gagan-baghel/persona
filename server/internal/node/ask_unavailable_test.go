package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAskOnceHubUnavailableIsNodeGoneOnlyForResumableCard(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resumable bool
		wantGone  bool
	}{
		{name: "resumable hub_away", resumable: true, wantGone: true},
		{name: "non-resumable hub_away", resumable: false, wantGone: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, hub := runtimeNode(t)
			hub.mu.Lock()
			hub.resolveErr = func(proto.Interaction) error {
				return &rpc.Error{Code: nodeproto.ErrHubAway, Message: "the manager cannot reach the hub now"}
			}
			hub.mu.Unlock()

			ix := proto.Interaction{Resumable: tc.resumable, ExpiresAt: time.Now().Add(time.Minute)}
			_, ok, err := n.askOnce(context.Background(), ix)
			if ok {
				t.Fatal("a failed hub call must not answer the interaction")
			}
			if got := errors.Is(err, errNodeGone); got != tc.wantGone {
				t.Fatalf("errNodeGone = %v (%v), want %v", got, err, tc.wantGone)
			}
		})
	}
}
