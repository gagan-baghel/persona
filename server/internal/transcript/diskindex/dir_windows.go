//go:build windows

package diskindex

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ensurePrivateDir creates dir mode 0700. Windows reports every folder as 0777
// and has no POSIX owners; the user's own LocalAppData keeps it private.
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
	return nil
}

// FileInode is unavailable from FileInfo on Windows.
func FileInode(os.FileInfo) uint64 { return 0 }

// FileChangeTime is unavailable from FileInfo on Windows.
func FileChangeTime(os.FileInfo) time.Time { return time.Time{} }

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
