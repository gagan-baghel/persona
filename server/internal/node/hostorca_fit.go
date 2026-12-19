package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/herdr"
)

// orcaTTYSize reads the window size of the terminal a process runs on (tests read the fake's size instead).
var orcaTTYSize = herdr.TTYSize

func (h orcaLocal) TerminalSize(ctx context.Context, pid int) (int, int, error) {
	if h.termSize != nil {
		return h.termSize(ctx, pid)
	}
	return orcaTTYSize(ctx, pid)
}
