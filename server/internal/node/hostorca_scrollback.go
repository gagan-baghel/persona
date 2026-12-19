package node

import (
	"time"

	"github.com/nwverse/persona/server/internal/host"
)

var _ host.QuickScreen = (*orcaHost)(nil)

// orcaScreenRefresh: a watched Orca screen may be read this often. One read is one request on the local socket that
// Orca answers from its own emulator's state, a fraction of a millisecond of its time (measured, #17048).
const orcaScreenRefresh = 250 * time.Millisecond

// ScreenRefresh: Orca's screen read is cheap (orcaScreenRefresh).
func (h *orcaHost) ScreenRefresh() time.Duration { return orcaScreenRefresh }
