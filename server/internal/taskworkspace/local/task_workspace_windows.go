//go:build windows

package local

import (
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

// A node interrupted during a Git command keeps an unknown receipt on Windows;
// it never infers that the child ended merely because a lock was released.
const workspaceLockSurvivesCommand = false

func workspaceInheritLocks(cmd *exec.Cmd, locks []*os.File) {}
func FileID(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("not a directory")
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return workspaceHandleID(h)
}
func workspaceRootID(root *os.Root) (string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	return workspaceHandleID(windows.Handle(dir.Fd()))
}
func workspaceHandleID(h windows.Handle) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
func SyncDir(path string) error { return nil }
