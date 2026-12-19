package osproc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// BashCommand's program (#33131), looked up and never started here. On macOS and Linux it is exec.Command's "bash"
// from PATH, as a gated skill tool's script ran before. On Windows a bare "bash" is WSL's launcher, System32\bash.exe,
// which comes first on a service's PATH and would run the script in a Linux distro: the program must be Git for
// Windows' bin\bash.exe, or, without one, no program and an error that names Git for Windows.
func TestBashCommandProgram(t *testing.T) {
	cmd := BashCommand(context.Background(), "gate.sh", "GET", "/me")
	MSYSCmdLine(cmd)
	if runtime.GOOS != "windows" {
		want := exec.Command("bash", "gate.sh", "GET", "/me")
		if cmd.Path != want.Path || !slices.Equal(cmd.Args, want.Args) || (cmd.Err == nil) != (want.Err == nil) || cmd.SysProcAttr != nil {
			t.Fatalf("BashCommand = %q %q (err %v, attr %v), want exec.Command's %q %q (err %v)", cmd.Path, cmd.Args, cmd.Err, cmd.SysProcAttr, want.Path, want.Args, want.Err)
		}
		return
	}
	if cmd.Err != nil {
		if cmd.Path != "" || !strings.Contains(cmd.Err.Error(), "Git for Windows") {
			t.Fatalf("no Git Bash: program %q, error %v; want none and an error naming Git for Windows", cmd.Path, cmd.Err)
		}
		t.Skipf("no Git for Windows on this machine: %v", cmd.Err)
	}
	if underWindowsDir(cmd.Path) {
		t.Fatalf("BashCommand starts %s, under %%SystemRoot%%: WSL's bash.exe, not Git Bash", cmd.Path)
	}
	if !filepath.IsAbs(cmd.Path) || !strings.EqualFold(filepath.Base(cmd.Path), "bash.exe") || !strings.EqualFold(filepath.Base(filepath.Dir(cmd.Path)), "bin") {
		t.Fatalf("BashCommand starts %q, want Git for Windows' absolute ...\\bin\\bash.exe", cmd.Path)
	}
	if !slices.Equal(cmd.Args[1:], []string{"gate.sh", "GET", "/me"}) {
		t.Fatalf("arguments %q, want the script and its words", cmd.Args)
	}
	t.Logf("BashCommand starts %s", cmd.Path)
}

// underWindowsDir: path is in Windows' own directory (System32\bash.exe, WSL's launcher) or is the WindowsApps alias
// that also starts WSL.
func underWindowsDir(path string) bool {
	clean := strings.ToLower(filepath.Clean(path))
	for _, dir := range []string{os.Getenv("SystemRoot"), os.Getenv("windir"), `C:\Windows`} {
		if dir != "" && strings.HasPrefix(clean, strings.ToLower(filepath.Clean(dir))+`\`) {
			return true
		}
	}
	return strings.Contains(clean, `\microsoft\windowsapps\`)
}
