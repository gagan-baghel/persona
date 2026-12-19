package localpath

import (
	"os"
	"path/filepath"
	"strings"
)

// DiskCase spells each existing component of an absolute, clean path
// the way its directory stores it. On a case-insensitive volume (the default on
// macOS and Windows) "~/workspace" opens "~/Workspace", but Git reports the
// stored spelling, so a plan frozen with the typed spelling never compares
// equal to what Git says about it. Components that do not exist yet, and
// everything after a symbolic link, are kept as given: the path checks that
// run later must still see them.
func DiskCase(path string) string {
	return DiskCaseIn(path, nil)
}

// DiskCaseIn spells the path like DiskCase, with one lookup
// per (on-disk parent, typed component) per pass, including misses. A nil pass
// looks up each component fresh. If a component is replaced by a symlink after
// its first lookup, the pass still uses that result, so the walk may continue
// below it for the rest of the pass.
func DiskCaseIn(path string, pass *DiskNames) string {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return path
	}
	vol := filepath.VolumeName(path)
	sep := string(filepath.Separator)
	out := vol + sep
	parts := strings.Split(strings.TrimPrefix(path[len(vol):], sep), sep)
	for i, part := range parts {
		if part == "" {
			continue
		}
		stored := pass.storedName(out, part)
		if !stored.exists {
			return filepath.Join(append([]string{out}, parts[i:]...)...)
		}
		out = filepath.Join(out, stored.name)
		if stored.symlink {
			return filepath.Join(append([]string{out}, parts[i+1:]...)...)
		}
	}
	return out
}

type DiskNames struct{ storedNames map[storedNameKey]storedName }

type storedNameKey struct{ dir, part string }

type storedName struct {
	name    string
	symlink bool
	exists  bool
}

// storedName keeps the first lookup of a component in its respelled parent for this pass, including misses.
func (p *DiskNames) storedName(dir, part string) storedName {
	if p == nil {
		return lookupStoredName(dir, part)
	}
	key := storedNameKey{dir, part}
	stored, ok := p.storedNames[key]
	if !ok {
		stored = lookupStoredName(dir, part)
		if p.storedNames == nil {
			p.storedNames = make(map[storedNameKey]storedName)
		}
		p.storedNames[key] = stored
	}
	return stored
}

func lookupStoredName(dir, part string) storedName {
	st, err := os.Lstat(filepath.Join(dir, part))
	if err != nil {
		return storedName{}
	}
	name := workspaceStoredName(dir, part, st)
	return storedName{name: name, symlink: st.Mode()&os.ModeSymlink != 0, exists: true}
}

// workspaceStoredName is the entry of dir that is the same file as name. A
// case-sensitive volume has no such entry under a different spelling.
func workspaceStoredName(dir, name string, st os.FileInfo) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return name
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return name
		}
	}
	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), name) {
			continue
		}
		if other, err := os.Lstat(filepath.Join(dir, entry.Name())); err == nil && os.SameFile(st, other) {
			return entry.Name()
		}
	}
	return name
}

// Cached reports whether this pass already found the given component.
func (p *DiskNames) Cached(dir, part string) bool {
	return p.storedNames[storedNameKey{dir, part}].exists
}
