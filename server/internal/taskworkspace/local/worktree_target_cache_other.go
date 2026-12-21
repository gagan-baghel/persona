//go:build !unix && !windows

package local

import (
	"errors"
	"os"
)

const freezeSharedCacheFiles = true

var errTargetCacheUnsupported = errors.New("worktree target cache requires unix or windows filesystem locking")

func acquireTargetCacheLock(string) (func(), error) { return nil, errTargetCacheUnsupported }

func tryAcquireTargetCacheLock(string) (func(), bool, error) {
	return nil, false, errTargetCacheUnsupported
}

func sameFilesystemDevice(string, string) bool { return false }

func availableDiskBytes(string) (uint64, error) { return 0, errTargetCacheUnsupported }

func pathDevIno(string, os.FileInfo) (uint64, uint64, bool) { return 0, 0, false }

func pathDiskStat(string, os.FileInfo) (uint64, uint64, uint64, int64, bool) {
	return 0, 0, 0, 0, false
}

func prepareForcedTreeDelete(root string) { chmodDirsWritable(root) }

func renameCacheDir(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }
