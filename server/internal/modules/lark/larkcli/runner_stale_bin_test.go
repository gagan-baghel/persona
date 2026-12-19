package larkcli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A manager.json restored from another computer keeps that computer's absolute lark-cli path. When the path is not
// on this machine, the runner finds lark-cli by its name instead of reporting it not installed (#21482).
func TestStaleAbsoluteBinFallsBackToCommandName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX PATH lookup test")
	}
	fake, err := filepath.Abs(filepath.Join("testdata", "fake-lark-cli.sh"))
	if err != nil {
		t.Fatal(err)
	}
	pathDir := t.TempDir()
	onPath := filepath.Join(pathDir, "lark-cli")
	if err := os.Symlink(fake, onPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("LARKCLI_FAKE_SCENARIO", "success")
	stale := filepath.Join(t.TempDir(), "elsewhere", ".npm-global", "bin", "lark-cli")

	r := New(Config{Bin: stale, Timeout: 2 * time.Second})
	got, err := r.binary(context.Background())
	if err != nil || got != onPath {
		t.Fatalf("binary() = (%q, %v), want the lark-cli on PATH %q", got, err, onPath)
	}
	if _, err := New(Config{Bin: stale, Timeout: 2 * time.Second}).Version(context.Background()); err != nil {
		t.Fatalf("Version() with a stale absolute bin = %v, want the lark-cli on PATH to answer", err)
	}
}

// The fallback looks up the configured name only: with no such command on PATH or in the login shell, it is still
// not installed, and nothing is cached.
func TestStaleAbsoluteBinWithoutCommandIsNotInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX PATH lookup test")
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("SHELL", writeHardeningScript(t, "exit 1\n"))
	r := New(Config{Bin: filepath.Join(t.TempDir(), "missing", "lark-cli"), Timeout: 2 * time.Second})
	if got, err := r.binary(context.Background()); KindOf(err) != KindNotInstalled || got != "" {
		t.Fatalf("binary() = (%q, %v), want KindNotInstalled", got, err)
	}
	if r.path != "" {
		t.Fatalf("r.path cached %q after a failed lookup", r.path)
	}
}
