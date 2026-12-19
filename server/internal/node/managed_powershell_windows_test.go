package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentExecutableFindsPowerShellOnlyPath(t *testing.T) {
	powerShell7ForTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	hideMachineAgents(t)
	// Restore a shell-only PATH just as a profile would, without changing the user's profile.
	dir := filepath.Join(t.TempDir(), "profile bin ' $[x]")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]string{"PATH": dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERSONA_PWSH_RESTORE_ENV", string(raw))
	for _, ext := range []string{".exe", ".cmd"} {
		t.Run(ext, func(t *testing.T) {
			name := "persona-profile-only-" + ext[1:]
			want := writeExecutable(t, filepath.Join(dir, name+ext), "@echo off\r\n")
			if got := agentExecutableOnDisk(name); got != "" {
				t.Fatalf("service unexpectedly found the shell-only executable: %q", got)
			}
			if got, err := agentExecutable(name); err != nil || got != want {
				t.Fatalf("shell lookup got %q, %v; want %q", got, err, want)
			}
		})
	}
	if got, settled := shellAgentPath(t.Context(), "persona-profile-only-missing"); got != "" || !settled {
		t.Fatalf("missing command returned %q, settled %v; want a settled miss", got, settled)
	}
}
