package codexhistory

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// MissDirs are the directories a new rollout appears in: the day directories
// of the scan window, where a thread's rollout is created, and archived_sessions,
// where an archived one moves.
func MissDirs(home string, now time.Time, window time.Duration) []string {
	days := int(window / (24 * time.Hour))
	out := make([]string, 0, days+2)
	for d := 0; d <= days; d++ {
		day := now.AddDate(0, 0, -d)
		out = append(out, filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02")))
	}
	return append(out, filepath.Join(home, "archived_sessions"))
}

// DirStamps reports each directory's modification time in Unix nanoseconds
// (zero when absent or unreadable). parentSkip short-circuits directories whose
// parent is known to be missing for this pass; the root adapter owns the
// per-pass parent cache and poll-path normalization.
func DirStamps(dirs []string, stat func(string) (os.FileInfo, error), parentSkip func(dir string) bool) []int64 {
	out := make([]int64, len(dirs))
	for i, dir := range dirs {
		if parentSkip != nil && parentSkip(dir) {
			continue
		}
		st, err := stat(dir)
		if err == nil {
			out[i] = st.ModTime().UnixNano()
		}
	}
	return out
}

// RecentRolloutFiles globs the recent day directories for rollout files and
// returns the set of directories that were listed. idOf parses the thread id
// from a rollout filename (injected by the node adapter).
func RecentRolloutFiles(dirs []string, glob func(string) ([]string, error), idOf func(string) string) ([]File, map[string]bool) {
	recentDirs := make(map[string]bool, len(dirs))
	var files []File
	for _, dir := range dirs {
		recentDirs[dir] = true
		paths, _ := glob(filepath.Join(dir, "rollout-*.jsonl*"))
		for _, p := range paths {
			if id := idOf(p); id != "" {
				files = append(files, File{Path: p, ID: id})
			}
		}
	}
	return files, recentDirs
}

// OlderRolloutFiles globs every day directory and archived_sessions for files
// outside the recent set. It also returns the full path listing used to relist
// misses and the parent directories represented by the older files.
func OlderRolloutFiles(home string, glob func(string) ([]string, error), recent map[string]bool, idOf func(string) string) (files []File, all []string, olderDirs map[string]bool) {
	all, _ = glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl*"))
	archived, _ := glob(filepath.Join(home, "archived_sessions", "rollout-*.jsonl*"))
	all = append(all, archived...)
	olderDirs = map[string]bool{}
	for _, p := range all {
		dir := filepath.Dir(p)
		if id := idOf(p); id != "" && !recent[dir] {
			files = append(files, File{Path: p, ID: id})
			olderDirs[dir] = true
		}
	}
	return files, all, olderDirs
}

// MatchDirs are the distinct parent directories of paths, sorted.
func MatchDirs(paths []string) []string {
	dirs := make([]string, 0, len(paths))
	for _, path := range paths {
		if dir := filepath.Dir(path); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs)
	return dirs
}

// RolloutNames renders the basename of every path, one per line ("\n" after
// each), for substring matching against a thread id.
func RolloutNames(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(filepath.Base(p))
		b.WriteByte('\n')
	}
	return b.String()
}

// StalePass records settled older-day compressed rollouts whose directory did
// not change and skips re-statting them while it stays unchanged.
type StalePass interface {
	Skip(path string) bool
	Record(path string)
}

// File is a rollout path and the thread id parsed from its filename.
type file struct {
	Path string
	ID   string
}

// File is the exported alias of the unexported record.
type File = file

// ScannedRollout is one listed rollout with its session metadata.
type scannedRollout struct {
	Path  string
	ID    string
	Mtime time.Time
	Meta  Meta
}

// ScannedRollout is the exported alias of the unexported record.
type ScannedRollout = scannedRollout

// ScanIndex is the deduped, newest-first rollout index plus its by-id lookup
// and the fork/continuation grouping of the raw segments.
type scanIndex struct {
	Rollouts     []ScannedRollout
	ByID         map[string]string
	ByForkParent map[string][]string
	Segments     []ScannedRollout
}

// ScanIndex is the exported alias of the unexported record.
type ScanIndex = scanIndex

// InspectMeta reads and caches a rollout header for one stat. The node adapter
// binds the shared MetaCache and the ambiguous-header settle interval.
type InspectMeta func(path, id string, st os.FileInfo, now time.Time) (Meta, string, bool)

// BuildRolloutIndex stats and inspects every file, drops stale compressed
// archives outside the window, sorts newest first and collapses continuation
// segments of one logical thread into its newest file while retaining all
// segments for token usage reads.
func BuildRolloutIndex(files []File, firstOlder int, now time.Time, window time.Duration, stale StalePass, inspect InspectMeta) ScanIndex {
	out := make([]ScannedRollout, 0, len(files))
	for i, f := range files {
		if i >= firstOlder && stale != nil && stale.Skip(f.Path) {
			continue
		}
		st, err := os.Stat(f.Path)
		if err != nil {
			continue
		}
		if i >= firstOlder && now.Sub(st.ModTime()) > window {
			// Compressed .jsonl.zst archives are never appended to in place; once settled outside the window in an
			// unchanged settled parent directory, skip re-statting them on 5s rescans until the dir changes.
			if stale != nil {
				stale.Record(f.Path)
			}
			continue
		}
		meta, id, ok := inspect(f.Path, f.ID, st, now)
		if !ok {
			continue // an ambiguous continuation header is still being written
		}
		out = append(out, ScannedRollout{Path: f.Path, ID: id, Mtime: st.ModTime(), Meta: meta})
	}
	slices.SortFunc(out, func(a, b ScannedRollout) int {
		if RolloutBefore(a.Path, a.Mtime, b.Path, b.Mtime) {
			return -1
		}
		if RolloutBefore(b.Path, b.Mtime, a.Path, a.Mtime) {
			return 1
		}
		return 0
	})
	// A continuation is another physical rollout for the same logical thread. As with resumed
	// transcript copies, follow its newest file; do not advertise each segment as a new session.
	segments := slices.Clone(out)
	seen := make(map[string]bool)
	unique := out[:0]
	byID := make(map[string]string, len(out))
	var byForkParent map[string][]string
	for _, r := range out {
		if !seen[r.ID] {
			seen[r.ID] = true
			byID[r.ID] = r.Path
			unique = append(unique, r)
			if !r.Meta.Subagent() && r.Meta.ForkedFrom() != "" && r.Meta.ForkedFrom() != r.ID {
				if byForkParent == nil {
					byForkParent = map[string][]string{}
				}
				byForkParent[r.Meta.ForkedFrom()] = append(byForkParent[r.Meta.ForkedFrom()], r.ID)
			}
		}
	}
	return scanIndex{Rollouts: unique, ByID: byID, ByForkParent: byForkParent, Segments: segments}
}
