package node

import (
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/node/workspace"
)

// fileBirth is a thin root forwarding shell for the platform birth-time read
// converged into node/workspace (W8-1a, #33387). The node wiring (memory
// projection) keeps calling the root name; the pure platform implementation
// and its tests live in the workspace domain.
func fileBirth(path string, info os.FileInfo) (time.Time, bool) {
	return workspace.FileBirth(path, info)
}
