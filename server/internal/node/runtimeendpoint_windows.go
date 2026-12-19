//go:build windows

package node

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/fslock"
)

func publishRuntimePipe(path, name string) error {
	if !validRuntimePipeName(name) {
		return fmt.Errorf("invalid runtime pipe name %q", name)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	path, err := privateRuntimePipePath(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	unlock, err := fslock.LockDir(dir, "")
	if err != nil {
		return err
	}
	defer unlock()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && attrs&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return fmt.Errorf("runtime pipe endpoint %s must be a regular file", path)
	}
	sddl, err := currentUserOnlySDDL()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "runtime.pipe.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	// The protected directory excludes other users; restrict the empty file before writing the pipe name.
	if err := windows.SetNamedSecurityInfo(f.Name(), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	if _, err := f.WriteString(name); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func clearRuntimePipe(path, name string) error {
	if !validRuntimePipeName(name) {
		return nil
	}
	path, err := privateRuntimePipePath(path)
	if err != nil {
		return err
	}
	// Publication and compare/remove must share a cross-process lock during handover.
	unlock, err := fslock.LockDir(filepath.Dir(path), "")
	if err != nil {
		return err
	}
	defer unlock()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Inspect and delete the same entry without following links or allowing replacement.
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.DELETE, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return fmt.Errorf("runtime pipe endpoint %s must be a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(name)+1)))
	if err != nil {
		return err
	}
	if string(data) != name {
		return nil
	}
	remove := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
}

func privateRuntimePipePath(path string) (string, error) {
	// The state root may be a symlink or junction; private subdirectories still may not.
	dir := openWorkspaceDirectory(filepath.Dir(path))
	if dir == "" {
		return "", fmt.Errorf("runtime pipe state directory %s has an unavailable directory target", filepath.Dir(path))
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return "", err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", fmt.Errorf("runtime pipe state directory %s is still a reparse point", dir)
	}
	if err := EnsurePrivateDir(dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}
