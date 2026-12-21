//go:build windows

package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsTargetCacheLockAndContention(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), ".lock-cargo-test")
	unlock, err := acquireTargetCacheLock(lockPath)
	if err != nil {
		t.Fatalf("acquireTargetCacheLock failed: %v", err)
	}
	unlock2, locked, err := tryAcquireTargetCacheLock(lockPath)
	if err != nil || locked || unlock2 != nil {
		if unlock2 != nil {
			unlock2()
		}
		unlock()
		t.Fatalf("expected non-blocking contention to report locked=false err=nil, got locked=%t err=%v", locked, err)
	}
	unlock()

	unlock3, locked, err := tryAcquireTargetCacheLock(lockPath)
	if err != nil || !locked || unlock3 == nil {
		t.Fatalf("expected lock acquirable after release, got locked=%t err=%v", locked, err)
	}
	unlock3()
}

func TestWindowsTargetCacheDeviceDiskStatAndLinkCount(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.rlib")
	f2 := filepath.Join(dir, "b.rlib")
	if err := os.WriteFile(f1, []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !sameFilesystemDevice(dir, f1) {
		t.Fatalf("expected %s and %s to share volume serial number", dir, f1)
	}
	avail, err := availableDiskBytes(dir)
	if err != nil || avail == 0 {
		t.Fatalf("expected non-zero available disk bytes, got %d err=%v", avail, err)
	}
	info1, err := os.Stat(f1)
	if err != nil {
		t.Fatal(err)
	}
	dev1, ino1, ok := pathDevIno(f1, info1)
	if !ok {
		t.Fatal("expected pathDevIno to succeed on Windows")
	}
	_, _, nlink1, size1, ok := pathDiskStat(f1, info1)
	if !ok || nlink1 != 1 || size1 != 11 {
		t.Fatalf("unexpected initial pathDiskStat: ok=%t nlink=%d size=%d", ok, nlink1, size1)
	}
	if err := os.Link(f1, f2); err != nil {
		t.Fatalf("os.Link failed: %v", err)
	}
	info2, err := os.Stat(f2)
	if err != nil {
		t.Fatal(err)
	}
	dev2, ino2, nlink2, size2, ok := pathDiskStat(f2, info2)
	if !ok || dev2 != dev1 || ino2 != ino1 || nlink2 != 2 || size2 != 11 {
		t.Fatalf("unexpected linked pathDiskStat: dev=%d/%d ino=%d/%d nlink=%d size=%d ok=%t", dev2, dev1, ino2, ino1, nlink2, size2, ok)
	}
}

func TestWindowsRemoveTreeForcedReadOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ro-tree")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	roFile := filepath.Join(sub, "ro.bin")
	if err := os.WriteFile(roFile, []byte("ro"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := removeTreeForced(root); err != nil {
		t.Fatalf("removeTreeForced failed on read-only file: %v", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected read-only tree removed, err=%v", err)
	}
}

func TestWindowsExtendedPath(t *testing.T) {
	if got := winExtendedPath(`C:\short\path`); got != `C:\short\path` {
		t.Fatalf("short path changed unexpectedly: %q", got)
	}
	if got := winExtendedPath(`\\?\C:\already\verbatim`); got != `\\?\C:\already\verbatim` {
		t.Fatalf("verbatim path changed unexpectedly: %q", got)
	}
	longDrive := `C:\` + strings.Repeat("a", 260)
	if got := winExtendedPath(longDrive); got != `\\?\`+longDrive {
		t.Fatalf("long drive path = %q, want %q", got, `\\?\`+longDrive)
	}
	longUNC := `\\server\share\` + strings.Repeat("b", 260)
	if got := winExtendedPath(longUNC); got != `\\?\UNC\server\share\`+strings.Repeat("b", 260) {
		t.Fatalf("long UNC path = %q", got)
	}
}
