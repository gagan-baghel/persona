//go:build windows

package osproctest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/osproc/osproctest"
)

// The config HerdrTerminalShell writes is the one herdr and the node read (osproc.HerdrConfigValue), in a temporary
// APPDATA, and names a PowerShell 7 that passes the node's check. The node's guard refusing a terminal without it is
// TestPowerShell7ClassicGuardBeforePaneCreation (internal/node).
func TestHerdrTerminalShellConfiguresPowerShell7(t *testing.T) {
	if _, err := osproc.PowerShell(""); err != nil {
		t.Skipf("no PowerShell 7 to configure: %v", err)
	}
	t.Setenv("HERDR_CONFIG_PATH", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	before := os.Getenv("APPDATA")
	osproctest.HerdrTerminalShell(t)
	if appData := os.Getenv("APPDATA"); appData == before || !strings.HasSuffix(appData, "Roaming") {
		t.Fatalf("APPDATA = %q, want a temporary one", appData)
	}
	shell := osproc.HerdrConfigValue(t.TempDir(), "terminal", "default_shell")
	if !filepath.IsAbs(shell) || !strings.EqualFold(filepath.Base(shell), "pwsh.exe") {
		t.Fatalf("[terminal] default_shell = %q, want an absolute pwsh.exe", shell)
	}
	if _, err := osproc.CheckPowerShell(shell); err != nil {
		t.Fatal(err)
	}
}
