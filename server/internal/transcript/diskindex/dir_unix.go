//go:build !windows

package diskindex

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ensurePrivateDir creates dir mode 0700 and refuses a symlink, a non-directory,
// a folder open to group/others, or one owned by another user.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is not private to this user (mode %v)", dir, st.Mode().Perm())
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not owned by this user", dir)
	}
	return nil
}

// FileInode is the file's inode number (0 when unavailable).
func FileInode(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}

var processTemp = struct {
	mu   syncMutex
	dirs map[string]string
}{dirs: map[string]string{}}

func defaultRoot() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		processTemp.mu.Lock()
		defer processTemp.mu.Unlock()
		if dir, ok := processTemp.dirs[DefaultDirectoryName]; ok {
			if ensurePrivateDir(dir) == nil {
				return dir, nil
			}
		}
		dir, err := os.MkdirTemp("", "persona-"+DefaultDirectoryName+"-")
		if err != nil {
			return "", err
		}
		processTemp.dirs[DefaultDirectoryName] = dir
		return dir, nil
	}
	dir := filepath.Join(base, "persona", DefaultDirectoryName)
	if err := ensurePrivateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}
