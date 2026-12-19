package selfprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clock is a time the test moves by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// files lists the directory's entries other than "start", by name.
func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != startFile {
			out = append(out, e.Name())
		}
	}
	return out
}

// Nothing is recorded without "start"; with it a CPU profile is recorded until it goes, then the CPU, heap and
// goroutine files are there (readable by the user alone); a "start" left in place records once, for at most
// maxProfile, and a new one records again.
func TestWatcherRecordsWhileStartIsThere(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)}
	w := &watcher{dir: dir, name: fileName("node", 42), now: c.now}
	start := filepath.Join(dir, startFile)

	w.step()
	if w.cpu != nil || len(files(t, dir)) != 0 {
		t.Fatalf("recording without %q: %v", startFile, files(t, dir))
	}

	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.step()
	if w.cpu == nil {
		t.Fatal("no profile after start")
	}
	c.t = c.t.Add(time.Minute)
	w.step()
	if w.cpu == nil {
		t.Fatal("stopped while start is there")
	}
	if err := os.Remove(start); err != nil {
		t.Fatal(err)
	}
	w.step()
	got := strings.Join(files(t, dir), " ")
	want := "node-42-20261201T030000Z.cpu.pprof node-42-20261201T030000Z.goroutines.txt node-42-20261201T030000Z.heap.pprof"
	if w.cpu != nil || got != want {
		t.Fatalf("after stop: recording %v, files %q, want %q", w.cpu != nil, got, want)
	}
	for _, name := range files(t, dir) {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.Size() == 0 || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", name, st, err)
		}
	}

	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Hour)
	w.step()
	if w.cpu == nil {
		t.Fatal("second start did not record")
	}
	c.t = c.t.Add(maxProfile)
	w.step()
	if w.cpu != nil {
		t.Fatal("still recording past maxProfile")
	}
	w.step()
	if w.cpu != nil || len(files(t, dir)) != 6 {
		t.Fatalf("a start left in place recorded again: %v", files(t, dir))
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(start, later, later); err != nil { // put there again
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Hour)
	w.step()
	if w.cpu == nil {
		t.Fatal("a new start did not record")
	}
	w.end()
}

func TestWatcherRecordsAgainWhenRecreatedWithSameModTime(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)}
	w := &watcher{dir: dir, name: fileName("node", 43), now: c.now}
	start := filepath.Join(dir, startFile)

	sameTime := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(start, sameTime, sameTime); err != nil {
		t.Fatal(err)
	}
	w.step()
	if w.cpu == nil {
		t.Fatal("first start did not record")
	}
	if err := os.Remove(start); err != nil {
		t.Fatal(err)
	}
	w.step()
	if w.cpu != nil || len(files(t, dir)) != 3 {
		t.Fatalf("after first stop: recording=%v files=%v", w.cpu != nil, files(t, dir))
	}

	// Recreate "start" with the exact same mtime (simulating coarse filesystem tick granularity).
	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(start, sameTime, sameTime); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute)
	w.step()
	if w.cpu == nil {
		t.Fatal("recreated start with identical mtime did not record")
	}
	w.end()
	if len(files(t, dir)) != 6 {
		t.Fatalf("after second stop: files=%v, want 6", files(t, dir))
	}
}

func TestFileName(t *testing.T) {
	for role, want := range map[string]string{"node": "node-7", "Assistant": "assistant-7", "": "process-7", "a/b c": "a_b_c-7"} {
		if got := fileName(role, 7); got != want {
			t.Errorf("fileName(%q) = %q, want %q", role, got, want)
		}
	}
}
