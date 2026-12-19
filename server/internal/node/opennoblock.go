package node

import (
	"os"

	"github.com/nwverse/persona/server/internal/node/nodekit"
)

// openNoBlock opens path for reading without waiting on it or following a link. The platform-specific flags live in
// node/nodekit so the computer-use browser module shares the identical safe open.
func openNoBlock(path string) (*os.File, error) { return nodekit.OpenNoBlock(path) }

func openNoBlockInRoot(root *os.Root, path string) (*os.File, error) {
	return nodekit.OpenNoBlockInRoot(root, path)
}

func openKnowledgeFile(root *os.Root, path string) (*os.File, error) {
	return openNoBlockInRoot(root, path)
}
