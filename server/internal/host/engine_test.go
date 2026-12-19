package host

import (
	"runtime"
	"testing"
)

func TestShellProgram(t *testing.T) {
	for _, tc := range []struct {
		name           string
		windows, posix bool
	}{
		{"-zsh", true, true},
		{"/bin/bash", true, true},
		{"/bin/-fish", true, true},
		{"bash", true, true},
		{`C:\Program Files\Git\bin\-BASH.EXE`, true, false},
		{"C:/Program Files/Git/usr/bin/Sh.Exe", true, false},
		{`C:\Fixture/PowerShell\PWSH.EXE`, true, false},
		{"BASH", true, false},
		{"bash.exe", true, false},
		{`foo\bash`, true, false},
		{`/tmp/foo\bash`, true, false},
		{"/tmp/BASH", true, false},
		{"/tmp/bash.exe", true, false},
		{"/tmp/-bash.exe", true, false},
		{"", false, false},
		{`C:\Fixture\bash.exe.old`, false, false},
		{`C:\Fixture\node.EXE`, false, false},
		{`C:\Fixture\cmd.exe`, false, false},
	} {
		for _, windows := range []bool{false, true} {
			want := tc.posix
			if windows {
				want = tc.windows
			}
			if got := shellProgram(tc.name, windows); got != want {
				t.Errorf("shellProgram(%q, windows=%t) = %t, want %t", tc.name, windows, got, want)
			}
		}
		want := tc.posix
		if runtime.GOOS == "windows" {
			want = tc.windows
		}
		if got := ShellProgram(tc.name); got != want {
			t.Errorf("ShellProgram(%q) on %s = %t, want %t", tc.name, runtime.GOOS, got, want)
		}
	}
}
