package local

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/node/mcpcatalog"
	"github.com/nwverse/persona/server/internal/proto"
)

// ExpandClaudeDir preserves parent components until symlinks have been resolved.
func ExpandClaudeDir(home, dir string) string {
	if home != "" && len(dir) > 1 && dir[0] == '~' && os.IsPathSeparator(dir[1]) && mcpcatalog.DirHasParent(dir) {
		return strings.TrimSuffix(home, string(filepath.Separator)) + dir[1:]
	}
	return proto.ExpandHome(dir, home)
}

// ProjectDirs selects the first spelling of each readable projects directory.
func ProjectDirs(roots []string, budget time.Duration, readable func(string, time.Time) (string, bool)) []string {
	deadline := time.Now().Add(budget)
	var out, seen []string
	for _, d := range roots {
		p := filepath.Join(d, "projects")
		real, ok := readable(p, deadline)
		if !ok {
			continue
		}
		if !slices.Contains(seen, real) {
			seen = append(seen, real)
			out = append(out, p)
		}
	}
	return out
}

// ProjectTranscripts lists all main files first, then subagents, then workflow agents.
// A session-scoped reader restricts both the roots walked and the paths returned.
func ProjectTranscripts(roots []string, allowRoot, allowFile func(string) bool, readDir func(string) []os.DirEntry) []string {
	var mains, subs, flows []string
	for _, p := range roots {
		if allowRoot != nil && !allowRoot(p) {
			continue
		}
		var m, s, f []string
		if HasGlobMeta(p) { // the globs would read p as a pattern: let them
			m, _ = filepath.Glob(filepath.Join(p, "*", "*.jsonl"))
			s, _ = filepath.Glob(filepath.Join(p, "*", "*", "subagents", "*.jsonl"))
			f, _ = filepath.Glob(filepath.Join(p, "*", "*", "subagents", "workflows", "*", "agent-*.jsonl"))
		} else {
			m, s, f = WalkProjects(filepath.Clean(p), true, readDir)
		}
		for _, path := range m {
			if allowFile == nil || allowFile(path) {
				mains = append(mains, path)
			}
		}
		for _, path := range s {
			if allowFile == nil || allowFile(path) {
				subs = append(subs, path)
			}
		}
		for _, path := range f {
			if allowFile == nil || allowFile(path) {
				flows = append(flows, path)
			}
		}
	}
	return append(append(mains, subs...), flows...)
}

type projectReader func(string) []os.DirEntry

func (c projectReader) readDir(path string) []os.DirEntry {
	if c != nil {
		return c(path)
	}
	entries, _ := os.ReadDir(path)
	return entries
}

// WalkProjects visits each directory once. A live meter can supply its directory cache.
func WalkProjects(root string, nested bool, readDir func(string) []os.DirEntry) (mains, subs, flows []string) {
	c := projectReader(readDir)
	projects := c.readDir(root)
	for _, project := range projects {
		dir := filepath.Join(root, project.Name())
		for _, e := range c.readDirFollowing(dir, project.Type()) {
			path := filepath.Join(dir, e.Name())
			if strings.HasSuffix(e.Name(), ".jsonl") {
				mains = append(mains, path)
			}
			if !nested {
				continue
			}
			for _, sub := range c.readDirFollowing(path, e.Type()) {
				if sub.Name() != "subagents" {
					continue
				}
				agents := filepath.Join(path, sub.Name())
				for _, a := range c.readDirFollowing(agents, sub.Type()) {
					if strings.HasSuffix(a.Name(), ".jsonl") {
						subs = append(subs, filepath.Join(agents, a.Name()))
					}
					if a.Name() != "workflows" {
						continue
					}
					runs := filepath.Join(agents, a.Name())
					for _, run := range c.readDirFollowing(runs, a.Type()) {
						dir := filepath.Join(runs, run.Name())
						for _, f := range c.readDirFollowing(dir, run.Type()) {
							if strings.HasPrefix(f.Name(), "agent-") && strings.HasSuffix(f.Name(), ".jsonl") {
								flows = append(flows, filepath.Join(dir, f.Name()))
							}
						}
					}
				}
			}
		}
	}
	return mains, subs, flows
}

// readDirFollowing reads path, a directory entry of type typ, if it is a directory or leads to one; Glob reads the same
// ones (os.Stat, then the directory). A regular file needs no stat to be passed over.
func (c projectReader) readDirFollowing(path string, typ fs.FileMode) []os.DirEntry {
	switch {
	case typ.IsRegular():
		return nil
	case c == nil && typ != fs.ModeDir:
		if st, err := os.Stat(path); err != nil || !st.IsDir() {
			return nil
		}
	}
	// Like Glob, keep the names read before an error.
	return c.readDir(path)
}

// HasGlobMeta reports whether path holds a character filepath.Glob treats as a pattern (its hasMeta).
func HasGlobMeta(path string) bool {
	meta := `*?[\`
	if runtime.GOOS == "windows" {
		meta = `*?[`
	}
	return strings.ContainsAny(path, meta)
}
