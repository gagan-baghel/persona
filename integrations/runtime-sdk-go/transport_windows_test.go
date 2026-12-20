//go:build windows

package runtimesdk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDefaultSocketPathWindowsPersonaHome runs only under GOOS=windows and
// verifies the platform DefaultSocketPath honors PERSONA_HOME and the pipe file.
func TestDefaultSocketPathWindowsPersonaHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_RUNTIME_SOCKET", "")

	if got := DefaultSocketPath(); got != filepath.Join(home, "runtime.sock") {
		t.Fatalf("fallback path = %q, want %q", got, filepath.Join(home, "runtime.sock"))
	}

	pipeName := `\\.\pipe\persona-runtime-` + strings.Repeat("b", 20)
	if err := os.WriteFile(filepath.Join(home, "runtime.pipe"), []byte(pipeName), 0o600); err != nil {
		t.Fatalf("write runtime.pipe: %v", err)
	}
	if got := DefaultSocketPath(); got != pipeName {
		t.Fatalf("pipe path = %q, want %q", got, pipeName)
	}

	t.Setenv("PERSONA_RUNTIME_SOCKET", `\\.\pipe\persona-override`)
	if got := DefaultSocketPath(); got != `\\.\pipe\persona-override` {
		t.Fatalf("override path = %q", got)
	}
}
