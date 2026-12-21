package localext

import "github.com/nwverse/persona/server/internal/node/workspace"

// ErrNoReplaceRename is the root's rename-no-replace sentinel, re-exported so
// the dream conflict classifier shares the exact identity the root and
// workspace use.
var ErrNoReplaceRename = workspace.ErrNoReplaceRename
