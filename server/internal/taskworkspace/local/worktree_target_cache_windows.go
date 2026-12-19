//go:build windows

package local

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// On NTFS, FILE_ATTRIBUTE_READONLY is stored on the MFT file record (shared across hard links)
// and makes git worktree remove, os.RemoveAll, cargo, and npm fail with ERROR_ACCESS_DENIED.
// Keep shared cache files writable-unlinkable and copy mutable metadata files separately.
const freezeSharedCacheFiles = false

func acquireTargetCacheLock(lockPath string) (func(), error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
		_ = f.Close()
	}, nil
}

func tryAcquireTargetCacheLock(lockPath string) (func(), bool, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
		_ = f.Close()
	}, true, nil
}

func winExtendedPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	abs = filepath.FromSlash(abs)
	if len(abs) < 248 {
		return abs
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(abs, `\\`)
	}
	return `\\?\` + abs
}

func winFileInfoByPath(path string, followReparse bool) (windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	p, err := windows.UTF16PtrFromString(winExtendedPath(path))
	if err != nil {
		return info, err
	}
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
	if !followReparse {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	h, err := windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		flags,
		0,
	)
	if err != nil {
		return info, err
	}
	defer windows.CloseHandle(h)
	err = windows.GetFileInformationByHandle(h, &info)
	return info, err
}

func sameFilesystemDevice(a, b string) bool {
	ia, errA := winFileInfoByPath(a, true)
	if errA != nil {
		return false
	}
	ib, errB := winFileInfoByPath(b, true)
	if errB != nil {
		return false
	}
	return ia.VolumeSerialNumber == ib.VolumeSerialNumber
}

func availableDiskBytes(path string) (uint64, error) {
	dir := path
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		dir = filepath.Dir(path)
	}
	p, err := windows.UTF16PtrFromString(winExtendedPath(dir))
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}

func pathDevIno(path string, _ os.FileInfo) (dev, ino uint64, ok bool) {
	fi, err := winFileInfoByPath(path, true)
	if err != nil {
		return 0, 0, false
	}
	return uint64(fi.VolumeSerialNumber), (uint64(fi.FileIndexHigh) << 32) | uint64(fi.FileIndexLow), true
}

func pathDiskStat(path string, info os.FileInfo) (dev, ino, nlink uint64, allocBytes int64, ok bool) {
	fi, err := winFileInfoByPath(path, false)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	size := (int64(fi.FileSizeHigh) << 32) | int64(fi.FileSizeLow)
	if size == 0 && info != nil {
		size = info.Size()
	}
	if size < 0 {
		size = 0
	}
	return uint64(fi.VolumeSerialNumber), (uint64(fi.FileIndexHigh) << 32) | uint64(fi.FileIndexLow), uint64(fi.NumberOfLinks), size, true
}

func prepareForcedTreeDelete(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() && info.Mode()&0o200 == 0 {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
}

func renameCacheDir(oldPath, newPath string) error {
	var err error
	for attempt := range 5 {
		if attempt > 0 {
			time.Sleep((20 * time.Millisecond) << (attempt - 1))
		}
		err = os.Rename(oldPath, newPath)
		if err == nil {
			return nil
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
	}
	return err
}
