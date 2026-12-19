package fakeexe

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// What a test may hand a fake: spaces, nothing, quotes, backslashes, and what a shell or cmd.exe would expand.
var arguments = []string{"one argument", "", "--flag", "a;$b", `quote"inside`, `back\slash\`, `\`, "*.go", "~", "$HOME",
	"%PATH%", "a&b|c", "'single'", "中文"}

// bin is a directory for fakes with a space in its path, as in a Windows profile's, first on PATH.
func bin(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fake exe", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestAShellFakeGetsItsArgumentsStdinAndExitStatus(t *testing.T) {
	program := Write(t, filepath.Join(bin(t), "tool"), "#!/bin/sh\nprintf '[%s]\\n' \"$@\"\ncat\nexit 4\n")
	cmd := exec.Command(program, arguments...)
	cmd.Stdin = strings.NewReader("piped\n")
	out, err := cmd.Output()
	var want strings.Builder
	for _, arg := range arguments {
		want.WriteString("[" + arg + "]\n")
	}
	want.WriteString("piped\n")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 4 || string(out) != want.String() {
		t.Fatalf("fake = %q, %v; want %q and exit status 4", out, err, want.String())
	}
}

func TestCodeUnderTestFindsTheFakeByNameAndByPath(t *testing.T) {
	dir := bin(t)
	program := Write(t, filepath.Join(dir, "tool"), "#!/bin/bash\necho \"fake tool $1\"\n")
	for _, name := range []string{"tool", filepath.Join(dir, "tool")} {
		out, err := exec.Command(name, "x").Output()
		if err != nil || string(out) != "fake tool x\n" {
			t.Fatalf("%s = %q, %v", name, out, err)
		}
	}
	if found, err := exec.LookPath("tool"); err != nil || !strings.EqualFold(found, program) {
		t.Fatalf("LookPath = %q, %v; want %q", found, err, program)
	}
}

func TestTheScriptSitsInTheDirectoryItWasWrittenTo(t *testing.T) {
	dir := bin(t)
	program := Write(t, filepath.Join(dir, "tool"), "#!/bin/sh\ncat \"$(dirname \"$0\")/data.txt\"\n")
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("next to the fake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(program).Output(); err != nil || string(out) != "next to the fake\n" {
		t.Fatalf("fake = %q, %v", out, err)
	}
}

func TestAFakeWrittenAgainRunsItsNewScript(t *testing.T) {
	path := filepath.Join(bin(t), "tool")
	Write(t, path, "#!/bin/sh\necho one\n")
	program := Write(t, path, "#!/bin/sh\necho two\n")
	if out, err := exec.Command(program).Output(); err != nil || string(out) != "two\n" {
		t.Fatalf("fake = %q, %v", out, err)
	}
}

func TestAFakesScriptCanBeEditedInPlace(t *testing.T) {
	program := Write(t, filepath.Join(bin(t), "tool"), "#!/bin/sh\necho one\n")
	b, err := os.ReadFile(Script(program))
	if err != nil || !strings.Contains(string(b), "echo one") {
		t.Fatalf("script of %s = %q, %v", program, b, err)
	}
	if err := os.WriteFile(Script(program), []byte(strings.Replace(string(b), "echo one", "echo two", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(program).Output(); err != nil || string(out) != "two\n" {
		t.Fatalf("fake after the edit = %q, %v", out, err)
	}
}

func TestAFakeStartsWithTheLineThatNamesWhatRunsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	if got := commandLine([]string{`C:\Program Files\Git\bin\sh.exe`, "-e", `a\"b\`}); got != `"C:\Program Files\Git\bin\sh.exe" "-e" "a\\\"b\\"` {
		t.Fatalf("command line = %s", got)
	}
	if runtime.GOOS != "windows" {
		program := WriteMode(t, path, "#!/bin/sh\nexit 0\n", 0o700)
		st, err := os.Stat(program)
		if err != nil || program != path || st.Mode().Perm() != 0o700 {
			t.Fatalf("fake %s: %v, %v", program, st, err)
		}
		return
	}
	for line, want := range map[string]string{"/bin/sh": "sh.exe", "/usr/bin/env bash": "bash.exe", "/bin/bash -eu": "bash.exe"} {
		command, err := windowsCommand(line)
		if err != nil || !strings.EqualFold(filepath.Base(command[0]), want) || !filepath.IsAbs(command[0]) {
			t.Fatalf("#!%s = %q, %v; want Git Bash's %s", line, command, err, want)
		}
		if strings.HasSuffix(line, "-eu") && (len(command) != 2 || command[1] != "-eu") {
			t.Fatalf("#!%s kept no options: %q", line, command)
		}
	}
	if _, err := windowsCommand("/bin/zsh"); err == nil {
		t.Fatal("a zsh script has a Windows program")
	}
}

// Windows: no file without an extension is left for PowerShell or the shell to open, and PowerShell 7 runs the fake by
// name and by its path without .exe, as a Windows node runs launchers.
func TestPowerShellRunsTheFakeByNameAndByPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows: the fake's program is <name>.exe")
	}
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		t.Skip("no PowerShell 7:", err)
	}
	dir := bin(t)
	path := filepath.Join(dir, "tool")
	Write(t, path, "#!/bin/sh\necho \"fake tool $*\"\n")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("an extensionless %s exists: %v", path, err)
	}
	// A script written by hand before at the same path goes, or PowerShell would take it for the path.
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho stale\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	Write(t, path, "#!/bin/sh\necho \"fake tool $*\"\n")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the hand-written %s is still there: %v", path, err)
	}
	for _, command := range []string{"tool 'a b'", "& '" + path + "' 'a b'"} {
		out, err := exec.Command(pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command).Output()
		if err != nil || strings.TrimSpace(string(out)) != "fake tool a b" {
			t.Fatalf("pwsh -Command %s = %q, %v", command, out, err)
		}
	}
}

// Killing the fake (a test's timeout) ends what its script started, as killing the script's process group would.
func TestKillingTheFakeEndsWhatItStarted(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows: the launcher's job; elsewhere the fake is the script itself")
	}
	dir := bin(t)
	pidFile := filepath.Join(dir, "child.pid")
	program := Write(t, filepath.Join(dir, "tool"), "#!/bin/sh\nsleep 60 &\necho $! > \"$1\"\nwait\n")
	cmd := exec.Command(program, filepath.ToSlash(pidFile))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if !eventually(30*time.Second, func() bool { return fileHas(pidFile) }) {
		_ = cmd.Process.Kill()
		t.Fatal("the script never started its child")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	// The sleep's MSYS pid is not a Windows pid: ask Git Bash's ps whether it is still there.
	ps := filepath.Join(filepath.Dir(mustGitBash(t)), "..", "usr", "bin", "ps.exe")
	pid, _ := os.ReadFile(pidFile)
	gone := eventually(30*time.Second, func() bool {
		out, err := exec.Command(ps, "-p", strings.TrimSpace(string(pid))).CombinedOutput()
		return err != nil || !bytes.Contains(out, []byte("sleep"))
	})
	if !gone {
		t.Fatal("the script's sleep outlived the killed fake")
	}
}

// eventually says whether ok holds within d, asking it again every 50 ms.
func eventually(d time.Duration, ok func() bool) bool {
	retry := time.NewTicker(50 * time.Millisecond)
	defer retry.Stop()
	deadline := time.After(d)
	for !ok() {
		select {
		case <-deadline:
			return ok()
		case <-retry.C:
		}
	}
	return true
}

func fileHas(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

func mustGitBash(t *testing.T) string {
	t.Helper()
	bash, err := gitBash()
	if err != nil {
		t.Skip(err)
	}
	return bash
}
