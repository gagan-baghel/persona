package mcpcatalog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLiveIndexMatchesIdentityAndDedupes(t *testing.T) {
	home := t.TempDir()
	live := filepath.Join(home, "live")
	other := filepath.Join(home, "other")
	for _, d := range []string{live, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "live-link")
	if err := os.Symlink(live, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	idx := NewLiveIndex(map[int]string{1: live, 2: live, 3: live}, nil)
	if len(idx.spellings) != 1 || len(idx.raw) != 1 {
		t.Fatalf("expected one distinct live dir, got %d spellings %d raw", len(idx.spellings), len(idx.raw))
	}
	if !idx.HasSpelling(live) || idx.HasSpelling(other) {
		t.Fatalf("HasSpelling mismatch for live/other")
	}
	// Lexical match must not lazily build inode identities.
	if !idx.Live(live, "") || idx.infosDone {
		t.Fatal("lexical match should return live without building inode identities")
	}
	if !idx.Live(filepath.Join(live, "sub", ".."), live) {
		t.Fatal("cleaned parent traversal should match")
	}
	if !idx.Live(filepath.Join(home, "whatever"), live) {
		t.Fatal("canonical real path should match")
	}
	// Symlink alias misses spellings and resolves one inode identity lazily.
	if !idx.Live(link, "") {
		t.Fatal("symlink alias not detected via inode identity")
	}
	if len(idx.infos) != 1 {
		t.Fatalf("expected one lazily resolved identity, got %d", len(idx.infos))
	}
	if idx.Live(other, "") {
		t.Fatal("unrelated directory must not match")
	}
	if idx.Live(filepath.Join(home, "gone"), "") {
		t.Fatal("missing directory must not match")
	}
	var nilIdx *LiveIndex
	if nilIdx.HasSpelling(live) || nilIdx.Live(live, "") {
		t.Fatal("nil index must report false")
	}
}

func TestMemoizeResolverCallsEachSpellingOnce(t *testing.T) {
	calls := map[string]int{}
	errGone := errors.New("gone")
	memo := MemoizeResolver(func(dir string) (string, error) {
		calls[dir]++
		if dir == "/missing" {
			return "", errGone
		}
		return "/real" + dir, nil
	})
	for range 3 {
		if got, err := memo("/a"); err != nil || got != "/real/a" {
			t.Fatalf("memo(/a) = %q, %v", got, err)
		}
		if got, err := memo("/missing"); !errors.Is(err, errGone) || got != "" {
			t.Fatalf("memo(/missing) = %q, %v", got, err)
		}
	}
	if calls["/a"] != 1 || calls["/missing"] != 1 {
		t.Fatalf("expected 1 call per distinct spelling, got %v", calls)
	}
}

func TestSessionFileIndexSettledAndRacy(t *testing.T) {
	roots := []string{"/r0", "/r1", "/r2", "/racy"}
	idx := BuildSessionFileIndex(roots, func(sessionsDir string) ([]string, bool) {
		switch filepath.Dir(sessionsDir) {
		case "/r0":
			return []string{"100.json", "bad.json", "notes.txt", "0.json"}, true
		case "/r1":
			return []string{"100.json", "200.json"}, true
		case "/r2":
			return nil, true
		case "/racy":
			return []string{"300.json"}, false
		default:
			return nil, true
		}
	})

	// Dirs returns an isolated clone.
	dirs := idx.Dirs()
	if !slices.Equal(dirs, roots) {
		t.Fatalf("Dirs() = %v, want %v", dirs, roots)
	}
	dirs[0] = "/mutated"
	if again := idx.Dirs(); again[0] != "/r0" {
		t.Fatalf("Dirs() aliased internal slice: %v", again)
	}

	// Unknown PID only probes racy roots, not settled roots.
	if got := idx.CandidateDirs(999); !slices.Equal(got, []string{"/racy"}) {
		t.Fatalf("CandidateDirs(999) = %v, want [/racy]", got)
	}
	// Multi-root PID returns both matching roots plus racy roots (deduped).
	if got := idx.CandidateDirs(100); !slices.Equal(got, []string{"/r0", "/r1", "/racy"}) {
		t.Fatalf("CandidateDirs(100) = %v, want [/r0 /r1 /racy]", got)
	}
	// PID inside a racy root is not duplicated.
	if got := idx.CandidateDirs(300); !slices.Equal(got, []string{"/racy"}) {
		t.Fatalf("CandidateDirs(300) = %v, want [/racy]", got)
	}

	// Fully settled index returns zero candidates for unknown PIDs.
	settled := BuildSessionFileIndex([]string{"/r0", "/r1"}, func(sessionsDir string) ([]string, bool) {
		if filepath.Dir(sessionsDir) == "/r0" {
			return []string{"42.json"}, true
		}
		return nil, true
	})
	if got := settled.CandidateDirs(999); len(got) != 0 {
		t.Fatalf("settled CandidateDirs(999) = %v, want empty", got)
	}
	if got := settled.CandidateDirs(42); !slices.Equal(got, []string{"/r0"}) {
		t.Fatalf("settled CandidateDirs(42) = %v, want [/r0]", got)
	}

	// Nil index and nil lister fail safe.
	var nilIdx *SessionFileIndex
	if nilIdx.Dirs() != nil || nilIdx.CandidateDirs(1) != nil {
		t.Fatal("nil SessionFileIndex must return nil")
	}
	raw := BuildSessionFileIndex([]string{"/a", "/b"}, nil)
	if got := raw.CandidateDirs(1); !slices.Equal(got, []string{"/a", "/b"}) {
		t.Fatalf("nil lister should treat all dirs as racy, got %v", got)
	}
}

func TestHelpers(t *testing.T) {
	if !DirHasParent("/a/../b") || DirHasParent("/a/b..c") {
		t.Fatal("DirHasParent mismatch")
	}
	if got := ScannedConfigDir("darwin", "/a/b/"); got != "/a/b/" {
		t.Fatalf("darwin ScannedConfigDir = %q", got)
	}
	if !EnvFlag("TRUE") || EnvFlag("0") {
		t.Fatal("EnvFlag mismatch")
	}
	if got := SettingsFlag([]string{"claude", "--settings", "/a.json", "--", "--settings", "/b.json"}); got != "/a.json" {
		t.Fatalf("SettingsFlag = %q", got)
	}
	if got := PSSettingsFlag("claude --settings=/a.json FOO=1"); got != "/a.json" {
		t.Fatalf("PSSettingsFlag = %q", got)
	}
	if got := ResolveProcSettingsPath("rel.json", "/work"); got != filepath.Join("/work", "rel.json") {
		t.Fatalf("ResolveProcSettingsPath = %q", got)
	}
}

func BenchmarkSessionFileIndexLookup160Settled(b *testing.B) {
	roots := make([]string, 160)
	byDir := make(map[string][]string, 160)
	for i := range roots {
		roots[i] = fmt.Sprintf("/tmp/fleet/cfg-%03d", i)
		byDir[filepath.Join(roots[i], "sessions")] = []string{fmt.Sprintf("%d.json", 10000+i)}
	}
	idx := BuildSessionFileIndex(roots, func(sessionsDir string) ([]string, bool) {
		return byDir[sessionsDir], true
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if len(idx.CandidateDirs(999999)) != 0 {
			b.Fatal("unexpected hit")
		}
	}
}
