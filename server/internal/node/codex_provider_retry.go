package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec/codex/codexdaemon"
	"github.com/nwverse/persona/server/internal/proto"
)

// Captured in the Codex runtime diagnostics, not in the transcript or the Hub
// connection state. Read only the counters from the exact provider target.
const codexRetryTTL = codexdaemon.RetryTTL

type toolActivityPosition struct {
	thread, turn string
	after        time.Time
}

// codexRetryReader keeps its state in the node-free codexdaemon core; the root
// type preserves the white-box construction and lowercase apply seam.
type codexRetryReader struct {
	core codexdaemon.RetryReader
}

func (r *codexRetryReader) apply(ctx context.Context, home string, pos toolActivityPosition, now time.Time, state *proto.LiveToolState) {
	r.core.Apply(ctx, codexdaemon.RetryPorts{
		NumberedDB: codexNumberedDB,
		FileStamp:  fileStamp,
		Query:      querySQLite,
		ValidID:    validID,
	}, home, codexdaemon.ActivityPosition{
		Thread: pos.thread,
		Turn:   pos.turn,
		After:  pos.after,
	}, now, state)
}
