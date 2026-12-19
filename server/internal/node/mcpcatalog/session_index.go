package mcpcatalog

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// SessionFileIndex indexes <root>/sessions/<pid>.json filenames across the
// filtered Claude config search roots for a short TTL window.
//
// For settled sessions directories (mtime older than the racily-clean window),
// an unknown PID lookup consults byPID in O(1) instead of issuing an O(roots)
// fan-out of ENOENT stat syscalls across every ephemeral config root (#27051).
// Any root whose sessions directory was recently modified (not settled) is kept
// in racyDirs and always probed directly so newly written session files are
// visible immediately.
type SessionFileIndex struct {
	dirs     []string
	byPID    map[int][]string
	racyDirs []string
}

// NewRawSessionFileIndex wraps a precomputed search-root slice with all roots
// marked unsettled so every lookup probes them directly (used when callers
// inject a raw directory list without scanning sessions subdirectories).
func NewRawSessionFileIndex(dirs []string) *SessionFileIndex {
	cloned := slices.Clone(dirs)
	return &SessionFileIndex{dirs: cloned, racyDirs: cloned}
}

// BuildSessionFileIndex enumerates each root's sessions directory once using
// listSessions (which returns the *.json filenames and whether the directory's
// modification time has settled past the racily-clean window).
func BuildSessionFileIndex(dirs []string, listSessions func(sessionsDir string) (names []string, settled bool)) *SessionFileIndex {
	if listSessions == nil {
		return NewRawSessionFileIndex(dirs)
	}
	idx := &SessionFileIndex{
		dirs:  slices.Clone(dirs),
		byPID: make(map[int][]string),
	}
	for _, dir := range idx.dirs {
		names, settled := listSessions(filepath.Join(dir, "sessions"))
		if !settled {
			idx.racyDirs = append(idx.racyDirs, dir)
		}
		for _, name := range names {
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSuffix(name, ".json"))
			if err != nil || pid <= 0 {
				continue
			}
			idx.byPID[pid] = append(idx.byPID[pid], dir)
		}
	}
	return idx
}

// Dirs returns a fresh clone of the indexed search roots.
func (idx *SessionFileIndex) Dirs() []string {
	if idx == nil {
		return nil
	}
	return slices.Clone(idx.dirs)
}

// CandidateDirs returns the config roots that may hold sessions/<pid>.json:
// every root whose cached listing contained <pid>.json plus any root whose
// sessions directory was not settled when the index was built.
func (idx *SessionFileIndex) CandidateDirs(pid int) []string {
	if idx == nil {
		return nil
	}
	hits := idx.byPID[pid]
	if len(idx.racyDirs) == 0 {
		return hits
	}
	if len(hits) == 0 {
		return idx.racyDirs
	}
	out := make([]string, 0, len(hits)+len(idx.racyDirs))
	out = append(out, hits...)
	for _, dir := range idx.racyDirs {
		if !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}
