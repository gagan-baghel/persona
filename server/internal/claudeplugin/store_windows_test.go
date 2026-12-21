package claudeplugin

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/proto"
)

// onBusyPause makes f each pause of retryBusy instead of a wait, for the test; the count is how many pauses there were.
func onBusyPause(t *testing.T, f func()) *int {
	t.Helper()
	old := pauseBusy
	pauses := 0
	pauseBusy = func(int) {
		pauses++
		f()
	}
	t.Cleanup(func() { pauseBusy = old })
	return &pauses
}

// holdOpen opens path as a reader that is not the store's does (os.Open shares read and write, never delete) and
// returns its release.
func holdOpen(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { f.Close() })
	t.Cleanup(release)
	return release
}

// holdExclusive opens path sharing nothing (as another program may) and returns its release.
func holdExclusive(t *testing.T, path string) func() {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { windows.CloseHandle(h) })
	t.Cleanup(release)
	return release
}

func writeVersion(t *testing.T, dir, version string) error {
	t.Helper()
	return writeStatus(dir, proto.ClaudePlugin{State: proto.ClaudePluginInstalled, Version: version})
}

func statusVersion(t *testing.T, dir string) string {
	t.Helper()
	st, err := ReadStatus(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st.Version
}

// The store's own readers (the keeper's poll, a node that is not resident, the doctor) never hold up a replace: it
// takes the name at once, as rename(2) does, and a reader that opened the file before it reads the file it opened.
// Also in a directory past MAX_PATH, which os.Open and os.Rename reach.
func TestReplaceDoesNotWaitForTheStoresReaders(t *testing.T) {
	long := t.TempDir()
	for len(long) < 300 {
		long = filepath.Join(long, strings.Repeat("d", 40))
	}
	for name, dir := range map[string]string{"short": t.TempDir(), "long": long} {
		t.Run(name, func(t *testing.T) {
			if err := writeVersion(t, dir, "0.1.0"); err != nil {
				t.Fatal(err)
			}
			reader, err := openShared(filepath.Join(dir, StatusFile))
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			pauses := onBusyPause(t, func() {})
			if err := writeVersion(t, dir, "0.2.0"); err != nil {
				t.Fatalf("writeStatus with the store's reader: %v", err)
			}
			if *pauses != 0 {
				t.Fatalf("the replace waited %d times for the store's reader", *pauses)
			}
			if v := statusVersion(t, dir); v != "0.2.0" {
				t.Fatalf("status version %q, want 0.2.0", v)
			}
			b, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			var old proto.ClaudePlugin
			if err := json.Unmarshal(b, &old); err != nil || old.Version != "0.1.0" {
				t.Fatalf("the reader got %q (%v), want the status it opened (0.1.0)", b, err)
			}
		})
	}
}

// A reader that is not the store's (an older persona-link, a scanner) holds the status file while a check replaces it:
// the replace is tried again once the reader lets go, and the new status lands.
func TestWriteStatusWaitsForAnotherReader(t *testing.T) {
	dir := t.TempDir()
	if err := writeVersion(t, dir, "0.1.0"); err != nil {
		t.Fatal(err)
	}
	pauses := onBusyPause(t, holdOpen(t, filepath.Join(dir, StatusFile)))
	if err := writeVersion(t, dir, "0.2.0"); err != nil {
		t.Fatalf("writeStatus with another reader: %v", err)
	}
	if *pauses == 0 {
		t.Fatal("the replace never met the reader")
	}
	if v := statusVersion(t, dir); v != "0.2.0" {
		t.Fatalf("status version %q, want 0.2.0", v)
	}
}

// A reader that keeps the file: the replace gives up after replaceTries with Windows' error, the old status stays whole
// and no temporary file is left.
func TestWriteStatusGivesUpOnAReaderThatStays(t *testing.T) {
	dir := t.TempDir()
	if err := writeVersion(t, dir, "0.1.0"); err != nil {
		t.Fatal(err)
	}
	release := holdOpen(t, filepath.Join(dir, StatusFile))
	pauses := onBusyPause(t, func() {})
	err := writeVersion(t, dir, "0.2.0")
	if err == nil || !busy(err) {
		t.Fatalf("writeStatus with a reader that stays: %v, want a busy file", err)
	}
	if *pauses != replaceTries-1 {
		t.Fatalf("%d pauses, want %d", *pauses, replaceTries-1)
	}
	release()
	if v := statusVersion(t, dir); v != "0.1.0" {
		t.Fatalf("status version %q, want 0.1.0", v)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("left in the directory: %v", entries)
	}
}

// Another program has a file to itself for a moment: the store's reads are tried again.
func TestReadsWaitForAnExclusiveHolder(t *testing.T) {
	dir := t.TempDir()
	if err := writeVersion(t, dir, "0.1.0"); err != nil {
		t.Fatal(err)
	}
	if err := writeChoices(dir, choices{Dirs: map[string]dirRecord{"d": {Installed: true}}}); err != nil {
		t.Fatal(err)
	}

	t.Run("status", func(t *testing.T) {
		pauses := onBusyPause(t, holdExclusive(t, filepath.Join(dir, StatusFile)))
		if v := statusVersion(t, dir); v != "0.1.0" {
			t.Fatalf("status version %q, want 0.1.0", v)
		}
		if *pauses == 0 {
			t.Fatal("the read never met the holder")
		}
	})

	t.Run("choices", func(t *testing.T) {
		pauses := onBusyPause(t, holdExclusive(t, filepath.Join(dir, ChoicesFile)))
		c, err := readChoices(dir)
		if err != nil || !c.Dirs["d"].Installed {
			t.Fatalf("readChoices: %+v, %v", c, err)
		}
		if *pauses == 0 {
			t.Fatal("the read never met the holder")
		}
	})

	// A holder that stays: the read gives up after readTries, far sooner than a replace.
	t.Run("holder_stays", func(t *testing.T) {
		holdExclusive(t, filepath.Join(dir, StatusFile))
		pauses := onBusyPause(t, func() {})
		if _, err := ReadStatus(dir); err == nil || !busy(err) {
			t.Fatalf("ReadStatus with a holder that stays: %v, want a busy file", err)
		}
		if *pauses != readTries-1 {
			t.Fatalf("%d pauses, want %d", *pauses, readTries-1)
		}
	})
}
