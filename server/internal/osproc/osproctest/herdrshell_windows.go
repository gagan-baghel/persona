//go:build windows

package osproctest

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/osproc"
)

// HerdrTerminalShell sets a test up the way a Windows herdr is configured: %APPDATA%\herdr\config.toml names this
// machine's PowerShell 7 as [terminal] default_shell, which the node requires before it opens a Windows terminal in
// herdr (#23497, #32732). APPDATA becomes a temporary directory of the test's, so a developer's own herdr config never
// reaches the test. Without a PowerShell 7 the config stays unset and the test logs why; a start then stops at the
// node's guard, which says what to install.
func HerdrTerminalShell(t testing.TB) {
	t.Helper()
	appData := filepath.Join(t.TempDir(), "Roaming")
	t.Setenv("APPDATA", appData)
	pwsh, err := osproc.PowerShell("")
	if err != nil {
		t.Logf("herdr without [terminal] default_shell: %v", err)
		return
	}
	dir := filepath.Join(appData, "herdr")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := "[terminal]\ndefault_shell = " + strconv.Quote(pwsh) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}
