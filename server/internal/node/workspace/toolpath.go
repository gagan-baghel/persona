// toolpath: manages the node's PATH composition: prepending default tool directories without duplication,
// appending version-manager shims, and normalizing hub-configured extra_path entries.
package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// VersionManagerShims returns the existing shims directories of mise and asdf, where their data-directory
// environment variables or defaults place them.
func VersionManagerShims(home string, getenv func(string) string) []string {
	mise := getenv("MISE_DATA_DIR")
	if mise == "" {
		if xdg := getenv("XDG_DATA_HOME"); xdg != "" {
			mise = filepath.Join(xdg, "mise")
		} else {
			mise = filepath.Join(home, ".local", "share", "mise")
		}
	}
	asdf := getenv("ASDF_DATA_DIR")
	if asdf == "" {
		asdf = filepath.Join(home, ".asdf")
	}
	var out []string
	for _, d := range []string{filepath.Join(mise, "shims"), filepath.Join(asdf, "shims")} {
		if st, err := os.Stat(d); err == nil && st.IsDir() && filepath.IsAbs(d) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// WithDirsBefore returns PATH with dirs placed in front of path and duplicate entries removed while keeping each
// directory's earliest position. Empty segments are dropped so an empty PATH does not pick up the working directory.
func WithDirsBefore(path string, dirs []string) string {
	seen := make(map[string]struct{}, len(dirs)+8)
	var out []string
	add := func(raw string) {
		if raw == "" {
			return
		}
		clean := filepath.Clean(raw)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		out = append(out, raw)
	}
	for _, d := range dirs {
		add(d)
	}
	for _, p := range filepath.SplitList(path) {
		add(p)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// WithDirsAfter returns PATH with those of dirs it lacks added at its end.
func WithDirsAfter(path string, dirs []string) string {
	list := filepath.SplitList(path)
	for _, d := range dirs {
		if !slices.ContainsFunc(list, func(p string) bool { return p != "" && filepath.Clean(p) == d }) {
			list = append(list, d)
		}
	}
	return strings.Join(list, string(os.PathListSeparator))
}

// NormalizeExtraDirs expands "~/" against home, drops relative or variable-bearing entries, cleans and deduplicates.
func NormalizeExtraDirs(home string, dirs []string) []string {
	var keep []string
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if rest, ok := strings.CutPrefix(d, "~/"); ok && home != "" {
			d = filepath.Join(home, rest)
		} else if d == "~" && home != "" {
			d = home
		}
		if !filepath.IsAbs(d) || strings.ContainsAny(d, "$`"+string(os.PathListSeparator)) {
			continue
		}
		if d = filepath.Clean(d); !slices.Contains(keep, d) {
			keep = append(keep, d)
		}
	}
	return keep
}
