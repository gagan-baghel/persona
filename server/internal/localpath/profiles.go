package localpath

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
)

// DataDirs collects configured, default and legacy data roots, including resolved aliases.
func DataDirs(home, homeReal string, resolve func(string) (string, error), dataDirs ...string) []string {
	var bases []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		for _, have := range bases {
			if have == dir {
				return
			}
		}
		bases = append(bases, dir)
	}
	for _, dir := range dataDirs {
		add(dir)
	}
	if home != "" {
		add(filepath.Join(home, ".persona"))
		add(filepath.Join(home, compat.StateDir))
		if homeReal != "" {
			add(filepath.Join(homeReal, ".persona"))
			add(filepath.Join(homeReal, compat.StateDir))
		}
	}
	for _, dir := range append([]string(nil), bases...) {
		if real, err := resolve(dir); err == nil {
			add(real)
		}
	}
	return bases
}

// InDataDirs checks the written path and the path behind its links.
func InDataDirs(path string, dirs []string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	if holdsClean(dirs, filepath.Clean(path)) {
		return true
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && holdsClean(dirs, real)
}

func holdsClean(dirs []string, path string) bool {
	for _, dir := range dirs {
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// OtherProfile: dir is a private Claude Code profile of another Persona's data directory
// (<data dir>/profiles/<launcher>, assistantConfigDir) seen through its claudes or remembered by the hub: its
// conversations are that Persona's, so this node neither looks in it nor reports it. owns is asked only for a
// profiles directory.
func OtherProfile(dir string, owns func(string) bool) bool {
	clean := filepath.Clean(dir)
	profiles := filepath.Dir(clean)
	if filepath.Base(profiles) != "profiles" || owns(clean) {
		return false
	}
	data := filepath.Dir(profiles)
	if compat.IsStateDir(filepath.Base(data)) {
		return true
	}
	_, err := os.Stat(filepath.Join(data, "machine-uid")) // every node's data directory has one
	return err == nil
}
