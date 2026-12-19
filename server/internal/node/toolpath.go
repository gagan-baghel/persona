package node

import (
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/node/workspace"
)

func versionManagerShims(home string, getenv func(string) string) []string {
	return workspace.VersionManagerShims(home, getenv)
}

func withDirsBefore(path string, dirs []string) string { return workspace.WithDirsBefore(path, dirs) }

func withDirsAfter(path string, dirs []string) string { return workspace.WithDirsAfter(path, dirs) }

// extraPath tracks the node's PATH base from New and the hub-configured extra_path dirs placed in front of it.
var extraPath struct {
	mu   sync.Mutex
	base *string
	dirs []string
}

// withoutExtraPath strips setExtraPath's dirs while path still matches what New or setExtraPath produced.
func withoutExtraPath(path string) (base string, resident bool) {
	extraPath.mu.Lock()
	defer extraPath.mu.Unlock()
	if extraPath.base == nil {
		return path, false
	}
	made := *extraPath.base
	if len(extraPath.dirs) > 0 {
		list := slices.Clone(extraPath.dirs)
		if made != "" {
			list = append(list, made)
		}
		made = strings.Join(list, string(os.PathListSeparator))
	}
	if path != made {
		return path, false
	}
	return *extraPath.base, true
}

// resetExtraPath makes path the node's PATH without configured directories (New).
func resetExtraPath(path string) {
	extraPath.mu.Lock()
	defer extraPath.mu.Unlock()
	extraPath.base, extraPath.dirs = &path, nil
}

// setExtraPath places hub-configured machines[].extra_path directories at the front of PATH.
func (n *Node) setExtraPath(dirs []string) {
	keep := workspace.NormalizeExtraDirs(n.home, dirs)
	extraPath.mu.Lock()
	if extraPath.base == nil {
		base := os.Getenv("PATH")
		extraPath.base = &base
	}
	if slices.Equal(keep, extraPath.dirs) {
		extraPath.mu.Unlock()
		return
	}
	extraPath.dirs = keep
	list := slices.Clone(keep)
	if *extraPath.base != "" { // an empty one would add "", the working directory
		list = append(list, *extraPath.base)
	}
	os.Setenv("PATH", strings.Join(list, string(os.PathListSeparator)))
	extraPath.mu.Unlock()
	invalidateLauncherCache()
}

// herdrToolDirs returns the configured directories followed by version-manager shims for herdrServerEnv.
func herdrToolDirs(home string) []string {
	extraPath.mu.Lock()
	dirs := slices.Clone(extraPath.dirs)
	extraPath.mu.Unlock()
	for _, d := range versionManagerShims(home, os.Getenv) {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}
