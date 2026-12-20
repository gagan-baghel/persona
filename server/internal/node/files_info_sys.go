package node

import (
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/node/workspace"
)

// fileInfoSys reads the platform owner/timestamp core; the implementation and
// its per-OS statx / birth-time handling converged into node/workspace in
// W8-1a (#33387). The fileOwner alias stays declared in files_info.go.
func fileInfoSys(info os.FileInfo, path string) fileOwner {
	return workspace.FileInfoSys(info, path)
}

// fileChangeTime is the platform status-change time (ctime).
func fileChangeTime(info os.FileInfo) time.Time { return workspace.FileChangeTime(info) }
