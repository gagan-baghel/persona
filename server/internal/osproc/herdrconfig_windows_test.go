package osproc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PersonaPowerShell asks for the shell herdr's config names before looking on PATH: a configured shell that is not
// PowerShell 7 is refused, not passed over for the pwsh.exe found on PATH.
func TestPersonaPowerShellUsesHerdrsConfiguredShell(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(config, []byte("[terminal]\ndefault_shell = 'C:\\Windows\\System32\\cmd.exe'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERSONA_PWSH", "")
	t.Setenv("HERDR_CONFIG_PATH", config)
	if _, err := PersonaPowerShell(); err == nil || !strings.Contains(err.Error(), "pwsh.exe") {
		t.Fatalf("a configured cmd.exe was not refused: %v", err)
	}
}
