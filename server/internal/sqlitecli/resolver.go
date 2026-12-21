package sqlitecli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ProgramTTL bounds how long a lookup result is reused. A node started at login can retain an older PATH
// after SQLite is installed, so a missing sqlite3 is not cached forever: once this passes, PATH and the fallback
// directories are looked at again and a newly installed executable is picked up.
const ProgramTTL = time.Minute

// Resolver caches both successful and missing lookups for one PATH and fallback list.
type Resolver struct {
	mu     sync.Mutex
	cached programEntry
}

// A node started at login can retain an older PATH after SQLite is installed. Keep PATH's explicit choice first, then
// use the platform's installed locations. The resolved program and a missing-sqlite3 verdict are cached for at most
// ProgramTTL: listing many sessions otherwise ran LookPath (and scanned every PATH directory) repeatedly.
func (r *Resolver) Resolve(dirs []string, now time.Time, lookPath func(string) (string, error)) (string, error) {
	key := lookupKey(dirs)

	r.mu.Lock()
	cached := r.cached
	fresh := cached.key == key && now.Sub(cached.at) < ProgramTTL
	if fresh {
		r.mu.Unlock()
		if cached.notFound {
			return "", notFound()
		}
		return cached.path, nil
	}
	r.mu.Unlock()

	path, err := lookup(dirs, lookPath)
	r.mu.Lock()
	r.cached = programEntry{
		key:      key,
		at:       now,
		path:     path,
		notFound: errors.Is(err, exec.ErrNotFound),
	}
	r.mu.Unlock()
	return path, err
}

// lookupKey names exactly what lookup consults, so a test (or the user) changing PATH or the
// fallback directories starts from a fresh lookup instead of reading a verdict cached for different inputs.
func lookupKey(dirs []string) string {
	return os.Getenv("PATH") + "\x00" + strings.Join(dirs, "\x00")
}

type programEntry struct {
	key      string
	at       time.Time
	path     string
	notFound bool
}

// Reset clears the cached lookup; tests that replace the clock or LookPath hook call it first.
func (r *Resolver) Reset() {
	r.mu.Lock()
	r.cached = programEntry{}
	r.mu.Unlock()
}

func notFound() error {
	return &exec.Error{Name: "sqlite3", Err: exec.ErrNotFound}
}

func lookup(dirs []string, lookPath func(string) (string, error)) (string, error) {
	if path, err := lookPath("sqlite3"); err == nil {
		return path, nil
	}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if !filepath.IsAbs(dir) {
			continue // Neither an empty PATH entry nor the current directory is a fallback.
		}
		if path, err := lookPath(filepath.Join(dir, "sqlite3")); err == nil {
			return path, nil
		}
	}
	return "", notFound()
}
