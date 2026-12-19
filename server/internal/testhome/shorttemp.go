package testhome

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
)

// RequireContains fails when values lacks want.
func RequireContains[T comparable](t testing.TB, values []T, want T) {
	t.Helper()
	if !slices.Contains(values, want) {
		t.Fatalf("missing %v", want)
	}
}

// RequireNotContains fails when values contains want.
func RequireNotContains[T comparable](t testing.TB, values []T, want T) {
	t.Helper()
	if slices.Contains(values, want) {
		t.Fatalf("unexpected %v", want)
	}
}

// RequireTrue fails when got is false.
func RequireTrue(t testing.TB, got bool, message string) {
	t.Helper()
	if !got {
		t.Fatal(message)
	}
}

// RequireFalse fails when got is true.
func RequireFalse(t testing.TB, got bool, message string) {
	t.Helper()
	if got {
		t.Fatal(message)
	}
}

// RequireMapKey fails when key is absent from values.
func RequireMapKey[V any](t testing.TB, values map[string]V, key string) {
	t.Helper()
	if _, ok := values[key]; !ok {
		t.Fatalf("missing map key %q", key)
	}
}

// RequireNoMapKey fails when key remains in values.
func RequireNoMapKey[V any](t testing.TB, values map[string]V, key string) {
	t.Helper()
	if _, ok := values[key]; ok {
		t.Fatalf("unexpected map key %q", key)
	}
}

// OldDir creates a directory and sets its mtime to at, for stale-retention fixtures.
func OldDir(t *testing.T, root, name string, at time.Time) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, at, at); err != nil {
		t.Fatal(err)
	}
	return dir
}

// ShortHome gives a test a short-lived HOME and clears the explicit persona location.
func ShortHome(t *testing.T) string {
	t.Helper()
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = ""
	}
	home, err := os.MkdirTemp(base, "jn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ClearPersonaHome(t)
	return home
}

// ClearPersonaHome empties both spellings of the explicit persona data directory for a test.
func ClearPersonaHome(t *testing.T) {
	t.Helper()
	current, legacy := compat.EnvNames("PERSONA_HOME")
	t.Setenv(current, "")
	t.Setenv(legacy, "")
}

// ShortTempDir is a temporary directory under /tmp, short enough for the Unix sockets a runner binds under it
// (<home>/.persona/run/runners/<conversation id>.sock.boot, and the mirror under <HOME>/.cache when that is too long).
// sun_path holds 108 bytes on Linux and Windows and 104 on macOS; t.TempDir() carries the test's name and sits under
// TMPDIR, which is long on macOS and under the server test runner (/tmp/pst-…/tmp). Windows has no /tmp: there it is
// %TEMP%\pn<digits>, which leaves a socket a few levels down under 108 bytes with a default %TEMP% (C:\Users\<name>\
// AppData\Local\Temp), where t.TempDir() with a long test name does not (#32723). Like t.TempDir(), its removal must
// succeed: a process still writing there when the test ends is a failure, not a leftover.
//
// Like t.TempDir() too, every directory a test gets is removed by one cleanup, registered at the test's first call:
// cleanups run last-registered first, and the node fixture calls it before it registers its stop, so the removal runs
// after the node's conversations have stopped, even for a directory the test asks for later (a second fakeClaudeHome
// once the node exists). One cleanup per directory removed such a later one first, while the runner of a conversation
// stopping in it was still writing its exit record there (TestAssistantNewPrivateProfileMustBeSignedIn).
func ShortTempDir(t testing.TB) string {
	t.Helper()
	root := "/tmp"
	if runtime.GOOS == "windows" {
		root = "" // os.TempDir()
	}
	dir, err := os.MkdirTemp(root, "pn")
	if err != nil {
		t.Fatal(err)
	}
	v, registered := shortTempDirs.LoadOrStore(t, &shortDirs{})
	dirs := v.(*shortDirs)
	dirs.mu.Lock()
	dirs.list = append(dirs.list, dir)
	dirs.mu.Unlock()
	if !registered {
		t.Cleanup(func() {
			shortTempDirs.Delete(t)
			dirs.mu.Lock()
			list := dirs.list
			dirs.mu.Unlock()
			for _, dir := range list {
				if err := removeShortTempDir(dir); err != nil {
					t.Errorf("shortTempDir cleanup: %v", err)
				}
			}
		})
	}
	return dir
}

// removeShortTempDir removes a ShortTempDir directory. On Windows it retries for up to two seconds, as t.TempDir()'s
// removal does there: a file that a process ending with the test still holds open can't be removed until it has gone.
func removeShortTempDir(dir string) error {
	err := os.RemoveAll(dir)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	retry := time.NewTicker(50 * time.Millisecond)
	defer retry.Stop()
	deadline := time.After(2 * time.Second)
	for err != nil {
		select {
		case <-deadline:
			return err
		case <-retry.C:
			err = os.RemoveAll(dir)
		}
	}
	return nil
}

// shortTempDirs holds each running test's ShortTempDir directories (testing.TB → *shortDirs) until its cleanup.
var shortTempDirs sync.Map

type shortDirs struct {
	mu   sync.Mutex
	list []string
}
