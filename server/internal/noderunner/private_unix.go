//go:build !windows

package noderunner

import (
	"os"

	"github.com/nwverse/persona/server/internal/osproc"
)

func runnerTempBase() string { return "/tmp" }

func privateRoot(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && privateRootInfo(st)
}

func privateRootInfo(st os.FileInfo) bool {
	return st.Mode() == os.ModeDir|0700 && osproc.OwnedByMe(st)
}

func privatePath(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
