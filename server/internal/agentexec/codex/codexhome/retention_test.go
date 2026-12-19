package codexhome

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestTemporaryHomeUsesTheTempRootAndSymlinks(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "fixture", ".codex")
	if !TemporaryHome(home, root) {
		t.Fatalf("home below temp root was not recognized: %s", home)
	}
	if TemporaryHome(filepath.Join(root+"-other", ".codex"), root) {
		t.Fatal("a sibling path outside the temp root was recognized")
	}
	link := filepath.Join(t.TempDir(), "linked-temp")
	if err := os.Symlink(root, link); err == nil {
		if !TemporaryHome(filepath.Join(link, "fixture", ".codex"), root) {
			t.Fatal("a home below a linked temp root was not recognized")
		}
	}
}

func TestStaleDiscoveredHomesKeepsDefaultLiveAndRecentHomes(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-30 * 24 * time.Hour)
	mk := func(name string, modTime time.Time) string {
		home := filepath.Join(root, name)
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(home, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		return home
	}
	old := mk("old", now.Add(-25*time.Hour))
	recent := mk("recent", now)
	withRollout := mk("with-rollout", now.Add(-30*24*time.Hour))
	rollout := filepath.Join(withRollout, "sessions", "2026", "rollout-recent.jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rollout, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(withRollout, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	live := mk("live", now.Add(-30*24*time.Hour))
	withAppDB := mk("with-app-db", now.Add(-30*24*time.Hour))
	if err := os.WriteFile(filepath.Join(withAppDB, "state_1.sqlite"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(withAppDB, "state_1.sqlite"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(withAppDB, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	def := mk("default", now.Add(-30*24*time.Hour))
	configuredOnly := mk("configured-only", now.Add(-30*24*time.Hour))
	missing := filepath.Join(root, "missing", ".codex")
	legacy := filepath.Join(root, "legacy-missing")
	found := []string{old, recent, withRollout, withAppDB, live, def, legacy}
	discovered := append(append([]string{}, found...), missing, configuredOnly)
	configured := map[string]bool{configuredOnly: true}
	got := StaleDiscoveredHomes(discovered, map[string]int{live: 1}, configured, def, legacy, now)
	sort.Strings(got)
	want := []string{missing, old}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stale homes = %v, want %v", got, want)
	}
}

func TestCheckTempFixturesFailsOnlyForThisProcessPrefix(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "cxbus-other-process")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := CheckTempFixtures(0, root, "cxbus"); code != 0 {
		t.Fatalf("another process's fixture changed exit code to %d", code)
	}
	leftover := filepath.Join(root, TempFixturePrefix("cxbus")+"leftover")
	if err := os.Mkdir(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := CheckTempFixtures(0, root, "cxbus"); code == 0 {
		t.Fatal("a leftover fixture did not fail the test process")
	}
	if code := CheckTempFixtures(7, root, "cxbus"); code != 7 {
		t.Fatalf("existing failure code was replaced with %d", code)
	}
}

func TestStaleDiscoveredHomesFollowsSessionsSymlink(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	home := filepath.Join(root, "home")
	target := filepath.Join(root, "sessions-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(target, "rollout-fresh.jsonl")
	if err := os.WriteFile(rollout, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(rollout, now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, "sessions")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	old := now.Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(home, old, old); err != nil {
		t.Fatal(err)
	}
	got := StaleDiscoveredHomes([]string{home}, nil, map[string]bool{}, "", "", now)
	if len(got) != 0 {
		t.Fatalf("fresh rollout through a symlinked sessions directory looked idle: %v", got)
	}
}

func TestRemoveStaleTempDirsOnlyRemovesOldMatchingDirectories(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := filepath.Join(root, "cxbus-old")
	fresh := filepath.Join(root, "cxbus-fresh")
	unrelated := filepath.Join(root, "other-old")
	for _, dir := range []string{old, fresh, unrelated} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := now.Add(-25 * time.Hour)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(unrelated, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if removed := RemoveStaleTempDirs(root, "cxbus", now); removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old fixture still exists: %v", err)
	}
	for _, dir := range []string{fresh, unrelated} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("unexpected removal of %s: %v", dir, err)
		}
	}
	if removed := RemoveStaleTempDirs(root, "../", now); removed != 0 {
		t.Fatalf("invalid prefix removed %d directories", removed)
	}
}
