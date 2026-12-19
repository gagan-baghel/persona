package nodekit

import (
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// ExactPath rejects empty or whitespace-only input while preserving exact path bytes
// so entries ending in whitespace never resolve to a trimmed neighbor (#4567).
func ExactPath(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	return raw, true
}

// TrimTrailingSlashKeepSpace strips trailing '/' characters unless raw is all slashes,
// without trimming leading or trailing whitespace.
func TrimTrailingSlashKeepSpace(raw string) string {
	if s := strings.TrimRight(raw, "/"); s != "" {
		return s
	}
	return raw
}

// ExactPathTrimSlash rejects empty or whitespace-only input and strips non-root trailing
// '/' characters while preserving whitespace in the path itself.
func ExactPathTrimSlash(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	return TrimTrailingSlashKeepSpace(raw), true
}

// SplitExactPath splits a path into dir and name after stripping trailing '/' without
// trimming whitespace; empty or whitespace-only input returns empty dir and name.
func SplitExactPath(raw string) (dir, name string) {
	if strings.TrimSpace(raw) == "" {
		return "", ""
	}
	return filepath.Split(strings.TrimRight(raw, "/"))
}

// ResolveExactPath turns a path into a clean absolute path using home and cwd while
// keeping exact path bytes; empty or whitespace-only input returns "".
func ResolveExactPath(path, home, cwd string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	path = proto.ExpandHome(path, home)
	switch {
	case path == "":
		return ""
	case !filepath.IsAbs(path):
		if cwd == "" {
			return ""
		}
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

// ExpandExactPath turns an app path (~/..., relative to cwd, or "" for cwd itself) into a
// clean path without following symlinks. Exact path bytes are preserved; whitespace-only
// non-empty input is rejected ("") rather than treated as cwd.
func ExpandExactPath(path, home, cwd string) string {
	switch {
	case path == "":
		path = cwd
	case strings.TrimSpace(path) == "":
		return ""
	case path == "~" || strings.HasPrefix(path, "~/"):
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	case !filepath.IsAbs(path) && cwd != "":
		path = filepath.Join(cwd, path)
	}
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}
