//go:build linux

package node

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procOpenFiles returns file paths currently held open by pid (test-stubbable).
var procOpenFiles = defaultProcOpenFiles

func defaultProcOpenFiles(pid int) []string {
	if pid <= 0 {
		return nil
	}
	fdDir := "/proc/" + strconv.Itoa(pid) + "/fd"
	f, err := os.Open(fdDir)
	if err != nil {
		return nil
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		target, err := os.Readlink(fdDir + "/" + name)
		if err != nil || !strings.HasPrefix(target, "/") {
			continue
		}
		target = strings.TrimSuffix(target, " (deleted)")
		out = append(out, target)
	}
	return out
}

// procHasOpenFile reports whether pid currently holds targetPath open.
func procHasOpenFile(pid int, targetPath string) bool {
	if pid <= 0 || targetPath == "" || procOpenFiles == nil {
		return false
	}
	wantClean := filepath.Clean(targetPath)
	wantReal := wantClean
	if real, err := filepath.EvalSymlinks(wantClean); err == nil {
		wantReal = real
	}
	for _, p := range procOpenFiles(pid) {
		clean := filepath.Clean(p)
		if clean == wantClean || clean == wantReal {
			return true
		}
	}
	return false
}
