package nodekit

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestIsCleanUnixAbsPathAndPollParentDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix path equivalence test")
	}
	cases := []string{
		"",
		"/",
		"//",
		"///",
		".",
		"..",
		"a",
		"a/b",
		"/a",
		"/a/",
		"/a/b",
		"/a/b/",
		"/a//b",
		"/a/./b",
		"/a/../b",
		"/a/.",
		"/a/..",
		"/.",
		"/..",
		"/a/.hidden",
		"/a/..hidden",
		"/a/foo.bar/baz..qux",
		"/Users/example/.codex/sessions/2026/12/15/rollout-123.jsonl.zst",
	}
	for _, p := range cases {
		want := filepath.IsAbs(p) && filepath.Clean(p) == p
		got := IsCleanUnixAbsPath(p)
		if got != want {
			t.Errorf("IsCleanUnixAbsPath(%q) = %v, want %v (Clean=%q)", p, got, want, filepath.Clean(p))
		}
		if got {
			if dir, wantDir := PollParentDir(p), filepath.Dir(p); dir != wantDir {
				t.Errorf("PollParentDir(%q) = %q, want %q", p, dir, wantDir)
			}
		}
	}
}

func TestStaleZstDirCache(t *testing.T) {
	if !PollExistsOn {
		t.Skip("stale zst dir cache requires Unix directory change times")
	}
	dir := t.TempDir()
	oldZst := filepath.Join(dir, "rollout-old.jsonl.zst")
	recentZst := filepath.Join(dir, "rollout-recent.jsonl.zst")
	oldPlain := filepath.Join(dir, "rollout-old.jsonl")
	linkZst := filepath.Join(dir, "rollout-link.jsonl.zst")
	target := filepath.Join(t.TempDir(), "target.jsonl.zst")

	for _, p := range []string{oldZst, recentZst, oldPlain, target} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, linkZst); err != nil {
		t.Fatal(err)
	}

	window := 14 * 24 * time.Hour
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	dirStamp := dirInfo.ModTime()
	if ct := FileChangeTime(dirInfo); ct.After(dirStamp) {
		dirStamp = ct
	}
	// Choose a pass timestamp comfortably after dir/file ctime settles.
	passNow := dirStamp.Add(PollExistsSettle + time.Minute)
	oldTime := passNow.Add(-window - time.Hour)
	recentTime := passNow.Add(-time.Hour)
	for _, p := range []string{oldZst, oldPlain, target} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(recentZst, recentTime, recentTime); err != nil {
		t.Fatal(err)
	}
	// Reset dir mtime after Chtimes just in case and re-read settled pass time.
	dirInfo, err = os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	passNow = dirInfo.ModTime().Add(PollExistsSettle + time.Minute)
	if ct := FileChangeTime(dirInfo); ct.Add(PollExistsSettle + time.Minute).After(passNow) {
		passNow = ct.Add(PollExistsSettle + time.Minute)
	}
	// Ensure file ctime also settled before passNow.
	for _, p := range []string{oldZst, recentZst, oldPlain} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if ct := FileChangeTime(fi); ct.Add(PollExistsSettle + time.Minute).After(passNow) {
			passNow = ct.Add(PollExistsSettle + time.Minute)
		}
	}

	var cache StaleZstDirCache

	// Unsettled pass (before PollExistsSettle) must not cache anything.
	unsettledPass := cache.NewPass(FileChangeTime(dirInfo).Add(PollExistsSettle/2), window)
	unsettledPass.Record(oldZst)
	if cache.Len() != 0 {
		t.Fatalf("unsettled dir cached %d entries, want 0", cache.Len())
	}

	// Settled pass records only old regular .jsonl.zst; plain .jsonl, recent .jsonl.zst, and symlinks are ignored.
	p1 := cache.NewPass(passNow, window)
	p1.Record(oldZst)
	p1.Record(recentZst)
	p1.Record(oldPlain)
	p1.Record(linkZst)
	if cache.Len() != 1 {
		t.Fatalf("cache.Len() = %d, want 1", cache.Len())
	}

	// Next pass skips oldZst with only 1 dir stat and does not skip recentZst, oldPlain, or linkZst.
	p2 := cache.NewPass(passNow.Add(5*time.Second), window)
	dirStats := 0
	p2.stat = func(path string) (os.FileInfo, error) {
		if path == dir {
			dirStats++
		}
		return os.Stat(path)
	}
	if !p2.Skip(oldZst) {
		t.Fatal("expected oldZst to be skipped on warm pass")
	}
	if p2.Skip(recentZst) {
		t.Fatal("recentZst should not be skipped")
	}
	if p2.Skip(oldPlain) {
		t.Fatal("uncompressed .jsonl should never be skipped")
	}
	if p2.Skip(linkZst) {
		t.Fatal("symlink .jsonl.zst should never be skipped")
	}
	if dirStats != 1 {
		t.Fatalf("dir stat count = %d, want 1", dirStats)
	}

	// Expiry at PollExistsMaxAge forces re-check.
	pExpired := cache.NewPass(passNow.Add(PollExistsMaxAge), window)
	if pExpired.Skip(oldZst) {
		t.Fatal("expected cache entry to expire at PollExistsMaxAge")
	}

	// Re-populate and verify directory modification invalidates immediately.
	p3 := cache.NewPass(passNow.Add(PollExistsMaxAge+time.Second), window)
	p3.Record(oldZst)
	if err := os.WriteFile(filepath.Join(dir, "trigger.tmp"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Ensure dir mtime visibly advances in case the clock tick matches.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(dir, future, future); err != nil {
		t.Fatal(err)
	}
	p4 := cache.NewPass(future.Add(PollExistsSettle+time.Minute), window)
	if p4.Skip(oldZst) {
		t.Fatal("expected directory mutation to invalidate stale zst cache")
	}

	// Prune removes directories no longer present.
	p4.Record(oldZst)
	if cache.Len() != 1 {
		t.Fatalf("cache.Len() before prune = %d, want 1", cache.Len())
	}
	cache.Prune(map[string]bool{})
	if cache.Len() != 0 {
		t.Fatalf("cache.Len() after prune = %d, want 0", cache.Len())
	}
}

func TestPollExistsCacheArchiveStatHitExpiryAndInvalidation(t *testing.T) {
	if !PollExistsOn {
		t.Skip("the poll cache requires directory change times")
	}
	var cache PollExistsCache
	dir := t.TempDir()
	zstPath := filepath.Join(dir, "rollout-a.jsonl.zst")
	if err := os.WriteFile(zstPath, []byte("initial-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{zstPath, dir} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(time.Hour)
	statDir := func() os.FileInfo {
		t.Helper()
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	counted := func() (map[string]int, func(string) (os.FileInfo, error), func(string) (os.FileInfo, error)) {
		calls := map[string]int{}
		return calls,
			func(p string) (os.FileInfo, error) { calls[p]++; return os.Lstat(p) },
			func(p string) (os.FileInfo, error) { calls[p]++; return os.Stat(p) }
	}

	// Cold PathPresence populates settled FileInfo; warm ArchiveStat hits with 0 calls.
	calls, lstat, stat := counted()
	if isDir, err := cache.PathPresence(zstPath, statDir(), at, lstat, stat, nil); err != nil || isDir || calls[zstPath] != 1 {
		t.Fatalf("cold PathPresence = (%v, %v) calls=%d", isDir, err, calls[zstPath])
	}
	calls, lstat, stat = counted()
	st1, err := cache.ArchiveStat(zstPath, statDir(), at.Add(time.Second), lstat, stat)
	if err != nil || st1.Size() != int64(len("initial-bytes")) || calls[zstPath] != 0 {
		t.Fatalf("warm ArchiveStat = (%v, %v) calls=%d, want 0 calls", st1, err, calls[zstPath])
	}

	// Expiry at PollExistsMaxAge re-probes once.
	calls, lstat, stat = counted()
	if _, err := cache.ArchiveStat(zstPath, statDir(), at.Add(PollExistsMaxAge), lstat, stat); err != nil || calls[zstPath] != 1 {
		t.Fatalf("expired ArchiveStat calls=%d, want 1", calls[zstPath])
	}

	// Atomic replacement bumps parent dir and invalidates immediately.
	staged := filepath.Join(t.TempDir(), "staged.zst")
	const replacement = "replaced-archive-payload"
	if err := os.WriteFile(staged, []byte(replacement), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, zstPath); err != nil {
		t.Fatal(err)
	}
	bump := old.Add(time.Minute)
	if err := os.Chtimes(dir, bump, bump); err != nil {
		t.Fatal(err)
	}
	calls, lstat, stat = counted()
	st2, err := cache.ArchiveStat(zstPath, statDir(), at.Add(PollExistsMaxAge+time.Second), lstat, stat)
	if err != nil || st2.Size() != int64(len(replacement)) || calls[zstPath] != 1 {
		t.Fatalf("post-replace ArchiveStat = (%v, %v) calls=%d, want size %d", st2, err, calls[zstPath], len(replacement))
	}

	// Replacing with a symlink never caches FileInfo.
	target := filepath.Join(t.TempDir(), "real.zst")
	if err := os.WriteFile(target, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(zstPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, zstPath); err != nil {
		t.Fatal(err)
	}
	bump = bump.Add(time.Minute)
	if err := os.Chtimes(dir, bump, bump); err != nil {
		t.Fatal(err)
	}
	_, lstat, stat = counted()
	if st, err := cache.ArchiveStat(zstPath, statDir(), at.Add(PollExistsMaxAge+2*time.Second), lstat, stat); err != nil || st.Size() != 2 {
		t.Fatalf("symlink ArchiveStat = (%v, %v), want size 2", st, err)
	}
	if err := os.WriteFile(target, []byte("v1-grown"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls, lstat, stat = counted()
	if st, err := cache.ArchiveStat(zstPath, statDir(), at.Add(PollExistsMaxAge+3*time.Second), lstat, stat); err != nil || st.Size() != int64(len("v1-grown")) || calls[zstPath] == 0 {
		t.Fatalf("symlink target growth: st=%v err=%v calls=%d", st, err, calls[zstPath])
	}
}

func TestPollExistsCacheUnsettledFileNotCached(t *testing.T) {
	if !PollExistsOn {
		t.Skip("the poll cache requires directory change times")
	}
	var cache PollExistsCache
	dir := t.TempDir()
	zstPath := filepath.Join(dir, "rollout-fresh.jsonl.zst")
	if err := os.WriteFile(zstPath, []byte("part1"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	settledDirTime := FileChangeTime(dirInfo)
	if dirInfo.ModTime().After(settledDirTime) {
		settledDirTime = dirInfo.ModTime()
	}
	passAt := settledDirTime.Add(PollExistsSettle + time.Minute)
	unsettledFileTime := passAt.Add(-PollExistsSettle / 2)
	if err := os.Chtimes(zstPath, unsettledFileTime, unsettledFileTime); err != nil {
		t.Fatal(err)
	}
	oldDir := passAt.Add(-time.Hour)
	if err := os.Chtimes(dir, oldDir, oldDir); err != nil {
		t.Fatal(err)
	}
	settledDir, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	lstat := func(p string) (os.FileInfo, error) { calls++; return os.Lstat(p) }
	stat := func(p string) (os.FileInfo, error) { calls++; return os.Stat(p) }

	if _, err := cache.PathPresence(zstPath, settledDir, passAt, lstat, stat, nil); err != nil || calls != 1 {
		t.Fatalf("cold PathPresence err=%v calls=%d", err, calls)
	}
	if err := os.WriteFile(zstPath, []byte("part1-and-part2"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls = 0
	st, err := cache.ArchiveStat(zstPath, settledDir, passAt.Add(10*time.Second), lstat, stat)
	if err != nil || st.Size() != int64(len("part1-and-part2")) || calls != 1 {
		t.Fatalf("unsettled archive was cached: st=%v err=%v calls=%d", st, err, calls)
	}
}
