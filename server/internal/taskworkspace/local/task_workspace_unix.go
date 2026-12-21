//go:build unix

package local

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

const workspaceLockSurvivesCommand = true

func workspaceInheritLocks(cmd *exec.Cmd, locks []*os.File) {
	cmd.ExtraFiles = append(cmd.ExtraFiles, locks...)
}
func FileID(path string) (string, error) {
	return workspaceDirID(os.Lstat(path))
}
func workspaceRootID(root *os.Root) (string, error) {
	return workspaceDirID(root.Stat("."))
}
func workspaceDirID(st os.FileInfo, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("not a directory")
	}
	sys := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", sys.Dev, sys.Ino), nil
}
func SyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
