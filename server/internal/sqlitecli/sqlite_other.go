//go:build !windows

package sqlitecli

import "os/exec"

func FallbackDirs() []string { return nil }

func HideWindow(*exec.Cmd) {}
