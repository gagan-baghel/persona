package profile_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/agentexec/agy/profile"
)

// importTokenFixture is a file-storage token in the shape agy writes (and tools
// that keep copies of it save).
func importTokenFixture(email, refresh string) string {
	return `{"token":{"access_token":"fixture-access-` + refresh + `","refresh_token":"` + refresh +
		`","expiry":"2026-12-18T10:00:00Z"},"id_token_email":"` + email + `","auth_method":"oauth"}` + "\n"
}

func importSourceFixture(t *testing.T, contents string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func importRegistryDir(home, id string) string {
	return filepath.Join(home, ".persona", "agy-profiles")
}

func importDataDir(home, id string) string {
	return filepath.Join(importRegistryDir(home, id), id, "home", ".gemini", "antigravity-cli")
}

func importTokenPath(home, id string) string {
	return filepath.Join(importDataDir(home, id), agy.LegacyTokenFile)
}

// addImportProfileFixture builds the same on-disk profile a successful
// `agy-profile add` creates: a 0600 registry and 0700 private home/data dirs.
func addImportProfileFixture(t *testing.T, home, id string) {
	t.Helper()
	reg := importRegistryDir(home, id)
	for _, dir := range []string{reg, filepath.Join(reg, id), filepath.Join(reg, id, "home"),
		filepath.Join(reg, id, "home", ".gemini"), importDataDir(home, id)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	entry := map[string]any{
		"id": id, "display_name": "Profile " + id, "enabled": true, "priority": 10,
		"created_at": "2026-12-18T00:00:00Z",
	}
	data, err := json.Marshal([]any{entry})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reg, "profiles.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeImportFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImportTokenCopiesAPrivateTokenAndSignsIn(t *testing.T) {
	home := t.TempDir()
	addImportProfileFixture(t, home, "work")
	contents := importTokenFixture("fixture@example.com", "fixture-refresh-a")
	source := importSourceFixture(t, contents, 0o600)

	identity, err := profile.ImportToken(home, "work", source, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(identity, "account:") || strings.Contains(identity, "fixture") {
		t.Fatalf("identity %q is not a digest", identity)
	}
	dest := importTokenPath(home, "work")
	written, err := os.ReadFile(dest)
	if err != nil || string(written) != contents {
		t.Fatalf("profile token %q, %v", written, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(dest); info.Mode().Perm() != 0o600 {
			t.Fatalf("profile token mode %v, want 0600", info.Mode().Perm())
		}
	}
	if after, _ := os.ReadFile(source); string(after) != contents {
		t.Fatal("import changed the source file")
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".import") {
			t.Fatalf("a staging file was left behind: %s", entry.Name())
		}
	}

	// A second import replaces the sign-in only when asked to.
	other := importSourceFixture(t, importTokenFixture("other@example.com", "fixture-refresh-b"), 0o600)
	if _, err := profile.ImportToken(home, "work", other, false); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("overwrote a signed-in profile without --replace: %v", err)
	}
	replaced, err := profile.ImportToken(home, "work", other, true)
	if err != nil || replaced == identity {
		t.Fatalf("replace: %q, %v", replaced, err)
	}
}

func TestImportTokenRefusesWhereItCannotWriteSafely(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink semantics")
	}
	source := importSourceFixture(t, importTokenFixture("fixture@example.com", "fixture-refresh-a"), 0o600)

	home := t.TempDir()
	if _, err := profile.ImportToken(home, "work", importSourceFixture(t, importTokenFixture("fixture@example.com", "x"), 0o644), false); err == nil {
		t.Fatal("imported a file others can read")
	}
	if _, err := profile.ImportToken(home, "work", importSourceFixture(t, `{"hello":"world"}`, 0o600), false); err == nil {
		t.Fatal("imported a file that is not a sign-in")
	}
	if _, err := profile.ImportToken(home, "work", source, false); !errors.Is(err, profile.ErrNotFound) {
		t.Fatalf("no registry: %v", err)
	}
	addImportProfileFixture(t, home, "work")
	if _, err := profile.ImportToken(home, "spare", source, false); !errors.Is(err, profile.ErrNotFound) {
		t.Fatalf("unregistered profile: %v", err)
	}
	if _, err := profile.ImportToken(home, "../work", source, false); err == nil {
		t.Fatal("accepted a path as a profile ID")
	}

	// The profile's sign-in replaced by a symlink to a file elsewhere: never written through.
	elsewhere := filepath.Join(t.TempDir(), "victim")
	writeImportFixture(t, elsewhere, "untouched")
	if err := os.Symlink(elsewhere, importTokenPath(home, "work")); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.ImportToken(home, "work", source, true); err == nil {
		t.Fatal("wrote through a symlinked sign-in")
	}
	if got, _ := os.ReadFile(elsewhere); string(got) != "untouched" {
		t.Fatal("the symlink target was changed")
	}
	if err := os.Remove(importTokenPath(home, "work")); err != nil {
		t.Fatal(err)
	}

	// A profile on agy's unified sign-in reads another file: importing the legacy one would not take effect.
	writeImportFixture(t, filepath.Join(importDataDir(home, "work"), agy.UnifiedSessionFile), "{}")
	if _, err := profile.ImportToken(home, "work", source, true); err == nil || !strings.Contains(err.Error(), "agy-profile login") {
		t.Fatalf("unified sign-in: %v", err)
	}
}

// Imports into one profile take its sign-in lock, which a login holds too: one that finds it taken is refused at once
// rather than writing alongside, at least one goes through, and every reader sees a whole token, never a part.
func TestImportTokenConcurrentImportsLeaveOneWholeToken(t *testing.T) {
	home := t.TempDir()
	addImportProfileFixture(t, home, "work")
	var sources, contents []string
	for _, refresh := range []string{"fixture-refresh-a", "fixture-refresh-b", "fixture-refresh-c", "fixture-refresh-d"} {
		text := importTokenFixture(refresh+"@example.com", refresh)
		contents = append(contents, text)
		sources = append(sources, importSourceFixture(t, text, 0o600))
	}
	var wg sync.WaitGroup
	var imported atomic.Int32
	errs := make(chan error, 64)
	for i := range 16 {
		wg.Go(func() {
			if _, err := profile.ImportToken(home, "work", sources[i%len(sources)], true); err == nil {
				imported.Add(1)
			} else if !strings.Contains(err.Error(), "locked") {
				errs <- err
			}
		})
		wg.Go(func() {
			// A rename between the reader's look and its open is reported, as when agy refreshes the file itself.
			if _, err := os.ReadFile(importTokenPath(home, "work")); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs <- fmt.Errorf("read sign-in: %w", err)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if imported.Load() == 0 {
		t.Fatal("no import went through")
	}
	final, err := os.ReadFile(importTokenPath(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	whole := false
	for _, text := range contents {
		whole = whole || bytes.Equal(final, []byte(text))
	}
	if !whole {
		t.Fatalf("concurrent imports left a mixed token: %q", final)
	}
}
