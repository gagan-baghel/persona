package runtimesdk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultSocketPathHonorsPersonaHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_RUNTIME_SOCKET", "")

	got := DefaultSocketPath()
	want := filepath.Join(home, "runtime.sock")
	if got != want {
		t.Fatalf("DefaultSocketPath = %q, want %q", got, want)
	}
}

func TestDefaultSocketPathOverridePrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_RUNTIME_SOCKET", "/custom/runtime.sock")

	if got := DefaultSocketPath(); got != "/custom/runtime.sock" {
		t.Fatalf("PERSONA_RUNTIME_SOCKET must win, got %q", got)
	}
}

func TestDefaultSocketPathFallsBackToDotPersona(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("PERSONA_HOME", "")
	t.Setenv("PERSONA_RUNTIME_SOCKET", "")

	got := DefaultSocketPath()
	want := filepath.Join(home, ".persona", "runtime.sock")
	if got != want {
		t.Fatalf("DefaultSocketPath = %q, want %q", got, want)
	}
}

// setTestHome pins the directory that os.UserHomeDir resolves on each GOOS.
// Unix reads HOME while Windows reads USERPROFILE; setting only HOME leaves
// the Windows test pointing at the real profile. HOMEDRIVE/HOMEPATH are not
// consulted by os.UserHomeDir, so they need no override.
func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func TestNormalizePersonaHomeMatchesNodeResolver(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	if got := normalizePersonaHome("~"); got != home {
		t.Fatalf("~ => %q, want %q", got, home)
	}
	if got := normalizePersonaHome("~/custom"); got != filepath.Join(home, "custom") {
		t.Fatalf("~/custom => %q", got)
	}
	if got := normalizePersonaHome("relative-home"); got != filepath.Join(home, "relative-home") {
		t.Fatalf("relative => %q", got)
	}
	abs := filepath.Join(t.TempDir(), "persona-home")
	if got := normalizePersonaHome(abs); got != filepath.Clean(abs) {
		t.Fatalf("absolute => %q, want %q", got, filepath.Clean(abs))
	}
}

// TestWindowsPipeResolution exercises the Windows endpoint logic on every
// platform because the helper is build-tag-free; the windows-tagged test in
// transport_windows_test.go covers DefaultSocketPath itself under GOOS=windows.
func TestWindowsPipeResolution(t *testing.T) {
	dir := t.TempDir()

	// No endpoint file: the runtime.sock fallback.
	if got := defaultWindowsSocketPath(dir); got != filepath.Join(dir, "runtime.sock") {
		t.Fatalf("missing pipe file: %q", got)
	}

	pipeName := `\\.\pipe\persona-runtime-` + strings.Repeat("a", 32)
	if err := os.WriteFile(filepath.Join(dir, "runtime.pipe"), []byte(pipeName), 0o600); err != nil {
		t.Fatalf("write runtime.pipe: %v", err)
	}
	if got := readRuntimePipeEndpoint(dir); got != pipeName {
		t.Fatalf("readRuntimePipeEndpoint = %q, want %q", got, pipeName)
	}
	if got := defaultWindowsSocketPath(dir); got != pipeName {
		t.Fatalf("defaultWindowsSocketPath = %q, want pipe %q", got, pipeName)
	}

	// A malformed or newline-terminated file is ignored.
	for _, bad := range []string{`\\.\pipe\other-name`, pipeName + "\n", "not-a-pipe"} {
		if err := os.WriteFile(filepath.Join(dir, "runtime.pipe"), []byte(bad), 0o600); err != nil {
			t.Fatalf("write bad runtime.pipe: %v", err)
		}
		if got := readRuntimePipeEndpoint(dir); got != "" {
			t.Fatalf("bad pipe content %q accepted as %q", bad, got)
		}
		if got := defaultWindowsSocketPath(dir); got != filepath.Join(dir, "runtime.sock") {
			t.Fatalf("bad pipe content %q must fall back to runtime.sock, got %q", bad, got)
		}
	}
}
