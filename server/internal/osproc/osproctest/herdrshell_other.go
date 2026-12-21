//go:build !windows

package osproctest

import "testing"

// HerdrTerminalShell does nothing off Windows: herdr reads home's .config/herdr there, and only a Windows terminal
// needs [terminal] default_shell (herdrshell_windows.go).
func HerdrTerminalShell(testing.TB) {}
