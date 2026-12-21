package node

import (
	"github.com/nwverse/persona/server/internal/node/workspace"
)

// fileReadIsSysfs checks the open descriptor (not the pathname) for sysfs;
// the platform implementation moved to node/workspace in W8-1a (#33387). The
// fileReadHandle interface stays declared in files.go.
func fileReadIsSysfs(f fileReadHandle) (bool, error) { return workspace.FileReadIsSysfs(f) }
