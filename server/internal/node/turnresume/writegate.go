package turnresume

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// PeerCall is the manager RPC surface the pre-write fence needs.
type PeerCall interface {
	Call(ctx context.Context, method string, params, out any) error
}

// WriteGateDeps is the node surface for the one-shot pre-write check.
type WriteGateDeps interface {
	StopCause(id string) proto.StopCause
	PeerCall() PeerCall
	Refusal(code, reason string) error
}

// BeforeWrite returns the one-shot fence that runs immediately before the
// continuation is written to stdin: it re-checks the owner/stop fence with the
// manager and refuses a second delivery.
func BeforeWrite(ctx context.Context, d WriteGateDeps, id string, req *Request) func() error {
	var attempted atomic.Bool
	return func() error {
		changed := func(reason string) error { return d.Refusal(assistantwire.CodeAnswerAgainChanged, reason) }
		if !attempted.CompareAndSwap(false, true) {
			return changed("this continuation was already attempted")
		}
		if cause := d.StopCause(id); cause == proto.StopUser || cause == proto.StopExit {
			return changed("the owner stopped the turn")
		}
		peer := d.PeerCall()
		if peer == nil {
			return changed("the manager fence is unavailable")
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var out struct {
			Allowed bool `json:"allowed"`
		}
		if err := peer.Call(checkCtx, assistantwire.DeviceAssistantResumeCheck, map[string]any{
			"session_id": id, "owner_client_msg_id": req.OwnerID(), "claim_token": req.ClaimToken(),
		}, &out); err != nil || !out.Allowed {
			return changed("the turn was superseded or its manager is unavailable")
		}
		return nil
	}
}
