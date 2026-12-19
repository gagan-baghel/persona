package osproc

import (
	"context"
	"os/exec"
	"runtime"
)

// BashCommand is exec.CommandContext(ctx, "bash", args...) for a bash script the node runs on its own machine, such as
// a gated skill tool's script (#33131). On macOS and Linux it is exactly that: "bash" found on PATH. On Windows a bare
// "bash" is WSL's launcher (System32\bash.exe: CreateProcess searches the system directory first, and a service's PATH
// lists System32 before Git), which runs the script in a Linux distro, without this computer's files and tools or the
// variables in cmd.Env. There it is Git for Windows' bin\bash.exe (gitBash); without one the command has no program and
// Start returns an error that names Git for Windows, never a fallback to a bare "bash". Call MSYSCmdLine once
// cmd.SysProcAttr is set.
func BashCommand(ctx context.Context, args ...string) *exec.Cmd {
	if runtime.GOOS != "windows" {
		return exec.CommandContext(ctx, "bash", args...)
	}
	bash, err := gitBash()
	cmd := exec.CommandContext(ctx, bash, args...)
	if err != nil {
		cmd.Path, cmd.Err = "", err
	}
	return cmd
}
