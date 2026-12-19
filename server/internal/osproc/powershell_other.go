//go:build !windows

package osproc

import "errors"

// PowerShell is used only by Windows process branches.
func PowerShell(string) (string, error) {
	return "", errors.New("PowerShell 7 carrier is Windows-only")
}

// CheckPowerShell is used only by Windows process branches.
func CheckPowerShell(string) (string, error) { return PowerShell("") }

// PowerShellEnvironment leaves other platforms' environments unchanged.
func PowerShellEnvironment(_ string, env []string) []string { return append([]string(nil), env...) }
