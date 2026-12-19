package profile_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/agy/profile"
)

func privateFile(t *testing.T, contents string, mode os.FileMode) string {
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

func TestReadPrivateFileReadsOnlyAPrivateRegularFile(t *testing.T) {
	const token = `{"token":{"refresh_token":"fixture-refresh"},"id_token_email":"fixture@example.com"}`
	got, err := profile.ReadPrivateFile(privateFile(t, token, 0o600))
	if err != nil || string(got) != token {
		t.Fatalf("read %q, %v", got, err)
	}
	cases := map[string]func(t *testing.T) string{
		"relative path": func(*testing.T) string { return "snapshot.json" },
		"missing file":  func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.json") },
		"directory":     func(t *testing.T) string { return t.TempDir() },
		"too large": func(t *testing.T) string {
			return privateFile(t, strings.Repeat(" ", profile.MaxTokenFileSize+1), 0o600)
		},
	}
	if runtime.GOOS != "windows" {
		cases["group readable"] = func(t *testing.T) string { return privateFile(t, token, 0o640) }
		cases["world readable"] = func(t *testing.T) string { return privateFile(t, token, 0o604) }
		cases["symlink"] = func(t *testing.T) string {
			link := filepath.Join(t.TempDir(), "link.json")
			if err := os.Symlink(privateFile(t, token, 0o600), link); err != nil {
				t.Fatal(err)
			}
			return link
		}
		cases["fifo"] = func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "fifo")
			if err := mkfifo(path); err != nil {
				t.Skip(err)
			}
			return path
		}
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := profile.ReadPrivateFile(source(t)); err == nil {
				t.Fatalf("read %d bytes from an unsafe source", len(got))
			}
		})
	}
}

func TestReplaceFileIsAtomicAndNeverFollowsASymlink(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if runtime.GOOS != "windows" {
		elsewhere := filepath.Join(t.TempDir(), "victim")
		if err := os.WriteFile(elsewhere, []byte("untouched"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(dir, "token")); err != nil {
			t.Fatal(err)
		}
		if err := profile.ReplaceFile(root, "token", []byte("new")); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(elsewhere); string(got) != "untouched" {
			t.Fatal("ReplaceFile wrote through a symlink")
		}
		if info, err := os.Lstat(filepath.Join(dir, "token")); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("replaced file: %v %v", info, err)
		}
	}

	versions := []string{strings.Repeat("a", 4096), strings.Repeat("b", 8192), strings.Repeat("c", 2048)}
	var wg sync.WaitGroup
	var mu, writers sync.Mutex // writers: the sign-in lock a caller holds
	var torn []string
	for i := range 24 {
		wg.Go(func() {
			if i%2 == 0 {
				writers.Lock()
				defer writers.Unlock()
				if err := profile.ReplaceFile(root, "token", []byte(versions[i%len(versions)])); err != nil {
					t.Error(err)
				}
				return
			}
			got, err := os.ReadFile(filepath.Join(dir, "token"))
			if err != nil {
				return
			}
			whole := false
			for _, v := range versions {
				whole = whole || string(got) == v
			}
			if !whole && string(got) != "new" {
				mu.Lock()
				torn = append(torn, string(got[:min(len(got), 16)]))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(torn) > 0 {
		t.Fatalf("a reader saw a partly written file: %q", torn)
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".import") {
			t.Fatalf("a staging file was left behind: %s", entry.Name())
		}
	}
}
