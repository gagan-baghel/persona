package codexhome

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	discoveredHomeIdleAge = 24 * time.Hour
	staleTempFixtureAge   = 24 * time.Hour
)

// TemporaryHome reports whether home is tempRoot or lies below it. Both paths are cleaned and, when they exist,
// resolved through symlinks so a linked temporary directory is recognized too.
func TemporaryHome(home, tempRoot string) bool {
	if home == "" {
		return false
	}
	if tempRoot == "" {
		tempRoot = os.TempDir()
	}
	if pathWithinHome(home, tempRoot) {
		return true
	}
	resolvedHome, resolvedRoot := resolveExistingHome(home), resolveExistingHome(tempRoot)
	return resolvedHome != "" && resolvedRoot != "" && pathWithinHome(resolvedHome, resolvedRoot)
}

// resolveExistingHome resolves the deepest existing ancestor and appends the missing tail, so a home that has not
// been created yet is still compared through a linked temp root.
func resolveExistingHome(path string) string {
	current := filepath.Clean(path)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func pathWithinHome(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if runtime.GOOS == "windows" {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// InSystemTemp reports whether home is below the process temp directory or the conventional short /tmp root.
// macOS keeps TMPDIR under /var/folders while socket-short test fixtures may use /tmp directly.
func InSystemTemp(home string) bool {
	return TemporaryHome(home, os.TempDir()) || TemporaryHome(home, "/tmp")
}

// StaleDiscoveredHomes returns automatically discovered homes that should no longer be polled. Explicitly configured
// homes are never candidates, including when missing, unmounted or idle; the default/legacy homes and homes with a
// live Codex process are protected too. A discovered home is stale when it no longer exists, is not a directory, or
// its rollout/App database activity has been idle for a day.
func StaleDiscoveredHomes(discovered []string, live map[string]int, configured map[string]bool, defaultHome, legacyHome string, now time.Time) []string {
	seen := map[string]bool{}
	var stale []string
	for _, home := range discovered {
		if home == "" || seen[home] || configured[home] {
			continue
		}
		seen[home] = true
		if sameDiscoveredHome(home, defaultHome) || sameDiscoveredHome(home, legacyHome) || live[home] > 0 {
			continue
		}
		info, err := os.Stat(home)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				stale = append(stale, home)
			}
			continue
		}
		if !info.IsDir() || now.Sub(latestHomeActivity(home, info.ModTime(), now)) >= discoveredHomeIdleAge {
			stale = append(stale, home)
		}
	}
	return stale
}

// IsDefaultHome reports whether canon is the default or legacy home.
func IsDefaultHome(canon, def, legacy string) bool {
	return canon != "" && (def != "" && sameDiscoveredHome(canon, def) || legacy != "" && sameDiscoveredHome(canon, legacy))
}

func sameDiscoveredHome(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if pathWithinHome(a, b) && pathWithinHome(b, a) {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

const activityScanEntryBudget = 20000

func latestHomeActivity(home string, fallback, now time.Time) time.Time {
	latest := fallback
	if entries, err := os.ReadDir(home); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() && strings.Contains(entry.Name(), ".sqlite") {
				if info, statErr := entry.Info(); statErr == nil && info.ModTime().After(latest) {
					latest = info.ModTime()
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return now
	}
	sessions := filepath.Join(home, "sessions")
	if info, statErr := os.Stat(sessions); statErr == nil {
		if !info.IsDir() {
			return now
		}
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return now
	}
	if resolved, resolveErr := filepath.EvalSymlinks(sessions); resolveErr == nil {
		sessions = resolved
	} else if !errors.Is(resolveErr, fs.ErrNotExist) {
		return now
	}
	visited := 0
	incomplete := false
	_ = filepath.WalkDir(sessions, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				incomplete = true
				return fs.SkipAll
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		visited++
		if visited > activityScanEntryBudget {
			incomplete = true
			return fs.SkipAll
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") && !strings.HasSuffix(name, ".jsonl.zst") {
			return nil
		}
		if info, statErr := entry.Info(); statErr == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	if incomplete {
		return now // an unbounded scan must not make a large active home look idle
	}
	return latest
}

// ProtectHome marks a home explicitly configured and removes any auto-discovery marker.
func ProtectHome(configured, discovered map[string]bool, home string) {
	configured[home] = true
	delete(discovered, home)
}

// SetDiag records or clears an endpoint diagnostic.
func SetDiag[D ~string](values map[string]D, endpoint string, diag, none D) {
	if diag == none {
		delete(values, endpoint)
		return
	}
	values[endpoint] = diag
}

// DropHomeKeys deletes map entries whose key selects a removed home.
func DropHomeKeys[V any](values map[string]V, remove func(string) bool) {
	for home := range values {
		if remove(home) {
			delete(values, home)
		}
	}
}

// TempFixturePrefix names this test process's fixture directories so concurrent test binaries cannot confuse each other.
func TempFixturePrefix(prefix string) string {
	return fmt.Sprintf("%s-%d-", prefix, os.Getpid())
}

// CheckTempFixtures fails a test process exit when its own matching temp directories remain. A missing temp root is
// not evidence of a leak. It returns the original failure code when tests already failed.
func CheckTempFixtures(code int, tempRoot, prefix string) int {
	if tempRoot == "" {
		tempRoot = "/tmp"
		if _, err := os.Stat(tempRoot); err != nil {
			tempRoot = os.TempDir()
		}
	}
	entries, err := os.ReadDir(tempRoot)
	if err != nil {
		return code
	}
	count := 0
	processPrefix := TempFixturePrefix(prefix)
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), processPrefix) {
			count++
		}
	}
	if count == 0 {
		return code
	}
	fmt.Fprintf(os.Stderr, "codex temp fixture directories left after tests: %d\n", count)
	if code == 0 {
		return 1
	}
	return code
}

// CountRolloutFiles counts direct archived rollout files below a home's three-level session date tree.
func CountRolloutFiles(home string) int {
	sessions := filepath.Join(home, "sessions")
	if _, err := os.Stat(sessions); err != nil {
		return 0
	}
	matches, _ := filepath.Glob(filepath.Join(sessions, "*", "*", "*", "rollout-*.jsonl*"))
	count := 0
	for _, path := range matches {
		if strings.HasSuffix(path, ".jsonl") || strings.HasSuffix(path, ".jsonl.zst") {
			count++
		}
	}
	return count
}

// RemoveStaleTempDirs removes directories below tempRoot whose base name starts with prefix and whose mtime is older
// than a day. The age bound keeps a concurrently running test's fixtures untouched; it is intended for test startup
// cleanup after a killed run. prefix must be a single path component.
func RemoveStaleTempDirs(tempRoot, prefix string, now time.Time) int {
	if tempRoot == "" || prefix == "" || prefix == "." || prefix == ".." || filepath.Base(prefix) != prefix {
		return 0
	}
	entries, err := os.ReadDir(tempRoot)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, prefix) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || now.Sub(info.ModTime()) < staleTempFixtureAge {
			continue
		}
		if os.RemoveAll(filepath.Join(tempRoot, name)) == nil {
			removed++
		}
	}
	return removed
}
