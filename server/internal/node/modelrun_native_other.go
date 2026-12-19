//go:build !windows

package node

import (
	"context"
	"os"
	"os/exec"
)

func (n *Node) nativeModelRunCodexCommand(context.Context, string, []string, string, *os.File) (*exec.Cmd, bool, error) {
	return nil, false, nil
}
