package localext

import (
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/node/workspace"
)

// fileChangeTime is the platform status-change time (ctime).
func fileChangeTime(info os.FileInfo) time.Time { return workspace.FileChangeTime(info) }

// rootRenameNoReplace renames within an os.Root without replacing an existing target.
func rootRenameNoReplace(root *os.Root, from, to string) error {
	return workspace.RootRenameNoReplace(root, from, to)
}
