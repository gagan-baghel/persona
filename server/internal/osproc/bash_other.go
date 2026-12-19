//go:build !windows

package osproc

import "os/exec"

// gitBash is Windows' (bash_windows.go); BashCommand runs "bash" from PATH elsewhere.
func gitBash() (string, error) { return "bash", nil }

// MSYSCmdLine: only Windows hands a program its arguments as one command line (bash_windows.go).
func MSYSCmdLine(*exec.Cmd) {}
