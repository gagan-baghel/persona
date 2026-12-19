package osproc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// gitBash's choice (#33131), on files made for each case: PERSONA_BASH, else the install of the first git.exe on PATH
// (cmd\, bin\ or mingw64\bin\), else %ProgramFiles%\Git; never a bare bash, so a PATH whose only bash is System32's
// finds none.
func TestGitBashChoice(t *testing.T) {
	root := t.TempDir()
	touch := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	custom := touch(`custom\bash.exe`)
	installed := touch(`Git\bin\bash.exe`)
	touch(`Git\cmd\git.exe`)
	touch(`Git\mingw64\bin\git.exe`)
	touch(`Git\bin\git.exe`)
	defaultBash := touch(`Program Files\Git\bin\bash.exe`)
	touch(`Scoop\shims\git.exe`)
	wsl := touch(`Windows\System32\bash.exe`)
	for _, c := range []struct {
		name, git, want, wantErr string
		env                      map[string]string
	}{
		{name: "PERSONA_BASH", env: map[string]string{"PERSONA_BASH": custom}, git: `Git\cmd\git.exe`, want: custom},
		{name: "PERSONA_BASH missing", env: map[string]string{"PERSONA_BASH": filepath.Join(root, "none.exe")}, git: `Git\cmd\git.exe`, wantErr: "PERSONA_BASH"},
		{name: "git in cmd", git: `Git\cmd\git.exe`, want: installed},
		{name: "git in mingw64", git: `Git\mingw64\bin\git.exe`, want: installed},
		{name: "git in bin", git: `Git\bin\git.exe`, want: installed},
		{name: "git elsewhere", git: `Scoop\shims\git.exe`, env: map[string]string{"ProgramFiles": filepath.Join(root, "Program Files")}, want: defaultBash},
		{name: "no git", env: map[string]string{"ProgramW6432": filepath.Join(root, "Program Files")}, want: defaultBash},
		{name: "only WSL's bash", env: map[string]string{"SystemRoot": filepath.Dir(filepath.Dir(wsl))}, wantErr: "Git for Windows"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lookPath := func(name string) (string, error) {
				if name == "git" && c.git != "" {
					return filepath.Join(root, c.git), nil
				}
				return "", exec.ErrNotFound
			}
			got, err := gitBashFrom(func(k string) string { return c.env[k] }, lookPath)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("gitBash = %q, %v; want an error naming %s", got, err, c.wantErr)
				}
				return
			}
			if err != nil || !strings.EqualFold(got, c.want) {
				t.Fatalf("gitBash = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// A gated tool's arguments reach the script in Git Bash as they were given: JSON with quotes, a native path, a
// space, a * that must not be expanded, an empty word and a $ (#6418, #33131). The program is checked before it
// starts: never anything under %SystemRoot%.
func TestBashCommandArgumentsReachGitBash(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "gate.sh")
	if err := os.WriteFile(script, []byte("printf '%s|' \"$OSTYPE\" \"$#\" \"$@\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{`{"text":"a b"}`, `C:\dir\file`, `x"y`, `*`, ``, `$HOME`, `trail\`}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := BashCommand(ctx, append([]string{script}, args...)...)
	if errors.Is(cmd.Err, exec.ErrNotFound) || cmd.Err != nil {
		t.Skipf("no Git Bash here: %v", cmd.Err)
	}
	if underWindowsDir(cmd.Path) {
		t.Fatalf("refusing to start %s: under %%SystemRoot%%, WSL's bash.exe", cmd.Path)
	}
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} // as killGroupOnCancel replaces it before
	MSYSCmdLine(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", cmd.Path, err, out)
	}
	want := "msys|7|" + strings.Join(args, "|") + "|"
	if string(out) != want {
		t.Fatalf("Git Bash got %q\nwant         %q", out, want)
	}
}
