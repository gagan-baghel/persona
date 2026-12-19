package mcpcatalog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// LiveIndex is the set of config directories a completed process scan proved
// are in use. A discovery or search pass builds it once from the snapshot's
// byPID map; testing each candidate against it is O(1) per candidate instead
// of re-stat-ing every live pid's directory pair for every candidate
// (O(roots × pids) newfstatat fan-out, #27051). The inode identities are
// resolved lazily: the common case (a found root spelled exactly as its live
// process's CLAUDE_CONFIG_DIR) is a map hit with no extra stat.
type LiveIndex struct {
	spellings map[string]struct{} // Clean(expanded) raw CLAUDE_CONFIG_DIR spellings
	raw       []string            // distinct expanded spellings, for lazy identity stats
	infos     []os.FileInfo       // one stat per live directory, for os.SameFile
	infosDone bool
}

// NewLiveIndex builds a LiveIndex from a live pid -> config dir map, expanding
// each non-empty directory with expand (or using it verbatim when expand is nil).
func NewLiveIndex(byPID map[int]string, expand func(string) string) *LiveIndex {
	idx := &LiveIndex{spellings: make(map[string]struct{}, len(byPID))}
	seen := make(map[string]bool, len(byPID))
	for _, candidate := range byPID {
		if expand != nil {
			candidate = expand(candidate)
		}
		if candidate == "" {
			continue
		}
		key := filepath.Clean(candidate)
		if seen[key] {
			continue // several pids can share one config directory
		}
		seen[key] = true
		idx.spellings[key] = struct{}{}
		idx.raw = append(idx.raw, candidate)
	}
	return idx
}

func (idx *LiveIndex) buildInfos() {
	if idx.infosDone {
		return
	}
	idx.infosDone = true
	for _, candidate := range idx.raw {
		// One stat per distinct live directory, paid only when a candidate does
		// not match lexically. A missing path contributes no identity, matching
		// sameDir returning false for an unreadable side.
		if fi, err := os.Stat(candidate); err == nil {
			idx.infos = append(idx.infos, fi)
		}
	}
}

// HasSpelling reports whether filepath.Clean(dir) matches a live process's
// config directory spelling with zero syscalls.
func (idx *LiveIndex) HasSpelling(dir string) bool {
	if idx == nil || dir == "" {
		return false
	}
	_, ok := idx.spellings[filepath.Clean(dir)]
	return ok
}

// Live reports whether dir (or its resolved real path) is a directory a live
// claude uses. It reproduces sameDir's equivalences — lexical Clean equality
// and os.SameFile inode identity — without a per-pid stat loop.
func (idx *LiveIndex) Live(dir, real string) bool {
	if idx == nil {
		return false
	}
	if _, ok := idx.spellings[filepath.Clean(dir)]; ok {
		return true
	}
	if real != "" {
		if _, ok := idx.spellings[filepath.Clean(real)]; ok {
			return true
		}
	}
	idx.buildInfos()
	candidate, err := os.Stat(dir)
	if err != nil && real != "" {
		candidate, err = os.Stat(real)
	}
	if err != nil {
		return false
	}
	for _, live := range idx.infos {
		if os.SameFile(live, candidate) {
			return true
		}
	}
	return false
}

// MemoizeResolver wraps resolve so each distinct input spelling is resolved at
// most once within a single discovery pass (avoiding redundant stat/EvalSymlinks
// probes across expiration pre-checks and the main candidate loop).
func MemoizeResolver(resolve func(string) (string, error)) func(string) (string, error) {
	type result struct {
		real string
		err  error
	}
	cache := make(map[string]result)
	return func(dir string) (string, error) {
		if r, ok := cache[dir]; ok {
			return r.real, r.err
		}
		real, err := resolve(dir)
		cache[dir] = result{real: real, err: err}
		return real, err
	}
}

// DirHasParent reports whether dir contains a ".." path component.
// filepath.Join cleans parent components before following symlinks, so callers
// keep those components during expansion and resolve symlinks before child lookups.
func DirHasParent(dir string) bool {
	if !strings.Contains(dir, "..") {
		return false
	}
	for component := range strings.SplitSeq(filepath.ToSlash(dir), "/") {
		if component == ".." {
			return true
		}
	}
	return false
}

// ScannedConfigDir normalizes a running claude's CLAUDE_CONFIG_DIR for goos.
// On Windows forward slashes are normalized to backslashes so one profile is
// listed once.
func ScannedConfigDir(goos, dir string) string {
	if goos != "windows" {
		return dir
	}
	dir = strings.ReplaceAll(dir, "/", `\`)
	if DirHasParent(dir) {
		return dir
	}
	return filepath.Clean(dir)
}

// EnvFlag reports whether an environment variable value represents a truthy flag.
func EnvFlag(value string) bool {
	return slices.Contains([]string{"1", "true", "yes", "on"}, strings.ToLower(value))
}

// SettingsFlag returns the last file-path --settings argument on a claude
// command line before "--". Inline JSON objects (starting with "{") are ignored.
func SettingsFlag(argv []string) string {
	var out string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			break
		}
		switch {
		case a == "--settings" && i+1 < len(argv):
			i++
			out = argv[i]
		case strings.HasPrefix(a, "--settings="):
			out = strings.TrimPrefix(a, "--settings=")
		}
	}
	out = strings.TrimSpace(out)
	if out == "" || strings.HasPrefix(out, "{") {
		return ""
	}
	return out
}

var psEnvAssignRe = lazyre.New(`\s[A-Za-z_][A-Za-z0-9_]*=`)

// PSSettingsFlag extracts the last file-path --settings value from a
// `ps -E -o pid=,command=` line.
func PSSettingsFlag(line string) string {
	if before, _, ok := strings.Cut(line, " -- "); ok {
		line = before
	}
	var out string
	for rest := line; ; {
		iSp := strings.Index(rest, " --settings ")
		iEq := strings.Index(rest, " --settings=")
		var idx, step int
		switch {
		case iSp >= 0 && (iEq < 0 || iSp < iEq):
			idx, step = iSp, len(" --settings ")
		case iEq >= 0:
			idx, step = iEq, len(" --settings=")
		default:
			out = strings.TrimSpace(out)
			if out == "" || strings.HasPrefix(out, "{") {
				return ""
			}
			return out
		}
		rest = rest[idx+step:]
		end := len(rest)
		if j := strings.Index(rest, " -"); j >= 0 && j < end {
			end = j
		}
		if loc := psEnvAssignRe.FindStringIndex(rest); loc != nil && loc[0] < end {
			end = loc[0]
		}
		if v := strings.TrimSpace(rest[:end]); v != "" {
			out = v
		}
		rest = rest[end:]
	}
}

// ResolveProcSettingsPath resolves a relative --settings path against cwd (when
// known) and cleans it.
func ResolveProcSettingsPath(path, cwd string) string {
	path = strings.TrimSpace(path)
	if path == "" || strings.HasPrefix(path, "{") {
		return ""
	}
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "$HOME") && !strings.HasPrefix(path, "${HOME}") && cwd != "" {
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}
