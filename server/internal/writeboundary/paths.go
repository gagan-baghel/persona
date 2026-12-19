package writeboundary

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// ResolveCommandGatePath retains command_gate's original path resolution and fallback.
func ResolveCommandGatePath(target string, fallback func(string) string) (string, bool) {
	const maxSymlinkHops = 40
	cur := filepath.Clean(target)
	for hops := 0; hops < maxSymlinkHops; hops++ {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(resolved), true
		}
		// Walk up components to find the deepest existing entry (which may be a dangling symlink or real dir).
		walk := cur
		var tail []string
		followedLink := false
		for {
			info, err := os.Lstat(walk)
			if err == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					linkDest, rerr := os.Readlink(walk)
					if rerr != nil {
						return "", false
					}
					if !filepath.IsAbs(linkDest) {
						linkDest = filepath.Join(filepath.Dir(walk), linkDest)
					}
					parts := make([]string, 0, len(tail)+1)
					parts = append(parts, linkDest)
					for i := len(tail) - 1; i >= 0; i-- {
						parts = append(parts, tail[i])
					}
					cur = filepath.Clean(filepath.Join(parts...))
					followedLink = true
					break
				}
				if resolved, rerr := filepath.EvalSymlinks(walk); rerr == nil {
					parts := make([]string, 0, len(tail)+1)
					parts = append(parts, resolved)
					for i := len(tail) - 1; i >= 0; i-- {
						parts = append(parts, tail[i])
					}
					return filepath.Clean(filepath.Join(parts...)), true
				}
				return cur, true
			}
			parent := filepath.Dir(walk)
			if parent == walk {
				return fallback(cur), true
			}
			tail = append(tail, filepath.Base(walk))
			walk = parent
		}
		if !followedLink {
			return cur, true
		}
	}
	// Symlink loop detected: fail closed.
	return "", false
}

// CanonicalRoots resolves configured roots against the assistant process home. Unresolvable paths and volume roots
// confer no permission. The deepest existing ancestor is enough for a directory that has yet to be created.
func CanonicalRoots(home string, roots []string) []string {
	var canonical []string
	for _, root := range roots {
		root = expandHome(home, root)
		real, ok := resolveWritePath(root)
		if ok && filepath.Dir(real) != real && directoryOrMissing(real) && !slices.Contains(canonical, real) {
			canonical = append(canonical, real)
		}
	}
	return canonical
}

func directoryOrMissing(path string) bool {
	info, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist) || err == nil && info.IsDir()
}

func safeWriteInode(path string) bool {
	info, err := os.Lstat(path)
	// A regular file with another link can name the same inode in a repository outside the writable roots.
	return errors.Is(err, fs.ErrNotExist) || err == nil && (info.IsDir() || info.Mode().IsRegular() && singleFileLink(info))
}

func expandHome(home, path string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok && filepath.IsAbs(home) {
		return home + string(filepath.Separator) + rest
	}
	return path
}

func (b Boundary) writablePath(cwd, path string, allowRoot bool) (string, bool) {
	path = expandHome(b.home, path)
	if path == "" {
		return "", false
	}
	path = absoluteFrom(cwd, path)
	real, ok := resolveWritePath(path)
	if !ok || !safeWriteInode(real) {
		return "", false
	}
	for _, root := range b.roots {
		rel, err := filepath.Rel(root, real)
		if err == nil && (allowRoot || rel != ".") && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return real, true
		}
	}
	return real, false
}

// absoluteFrom retains symlink/.. order. filepath.Join would clean the raw path before links can be checked.
func absoluteFrom(cwd, path string) string {
	if filepath.IsAbs(path) || !filepath.IsAbs(cwd) || filepath.VolumeName(path) != "" {
		return path
	}
	return cwd + string(filepath.Separator) + path
}

// resolveWritePath follows the existing ancestors and both existing and dangling links before evaluating .. .
// The legacy command rule matcher has a tolerant fallback. The write boundary instead refuses I/O errors, loops,
// non-directory parents, or a climb through a missing component, since those do not prove a target.
func resolveWritePath(path string) (string, bool) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || runtime.GOOS == "windows" {
		return "", false
	}
	const maxSymlinks = 40
	current := string(filepath.Separator)
	pending := strings.Split(path, string(filepath.Separator))
	for hops := 0; len(pending) > 0; {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, part)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			if slices.Contains(pending, "..") {
				return "", false
			}
			return filepath.Join(append([]string{next}, pending...)...), true
		}
		if err != nil {
			return "", false
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.IsDir() && len(pending) > 0 {
				return "", false
			}
			current = next
			continue
		}
		target, err := os.Readlink(next)
		hops++
		if err != nil || hops > maxSymlinks {
			return "", false
		}
		if filepath.IsAbs(target) {
			current = string(filepath.Separator)
		}
		pending = append(strings.Split(target, string(filepath.Separator)), pending...)
	}
	return current, true
}
