// Package fakeexe writes fake tools for tests that start on every OS: Write makes a fake `gh`, `agy` or `tmux` a program
// Windows starts too. It is scripts/test/fake_exe.py (#32687) for Go tests (#32726).
//
// A test puts a fake tool first on PATH, or names it in a launcher, so the code under test runs it instead of the real
// one. On macOS and Linux a fake is a script with a #! line and the executable bit, as tests wrote it by hand before.
// Windows can't start that file. Go's os/exec doesn't find it (executable file not found in %PATH%), and PowerShell,
// which a Windows node runs launchers, model lists and probes in, hands a file it can't run to the shell: with no
// extension it has no program, and Windows opens its "Choose an app" dialog on the desktop, once per call. So on
// Windows Write writes
//
//   - <name>.fake: the script, its #! line replaced by the Windows command that runs it (Git Bash's sh or bash, or
//     node for #!/usr/bin/env node), and
//   - <name>.exe: the launcher (testdata/launcher, built once per computer with the go tool the tests run under and kept
//     in the temporary directory), which runs <name>.fake with its own arguments, passes on its standard streams and
//     the script's exit status, and ends the script's processes when it is killed (a test's timeout),
//
// and never <name> itself, so nothing can hand an extensionless script to the shell. Go and PowerShell find
// <name>.exe for `name` on PATH and for the path <dir>/<name> alike, so the code under test needs no change; Write
// returns the path that starts the fake for a test that compares or lists it. `$0` is <dir>/<name>.fake, in the
// directory the test wrote it to, as on the other systems.
//
// The script keeps the line ends it was given: sh refuses "\r\n".
//
//persona:layer testkit
package fakeexe

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

//go:embed testdata/launcher/main.go
var launcherSource []byte

// startEnv is the environment the test binary started with, on Windows: tests move PATH, HOME and the profile
// directories (t.Setenv), and the go tool, Git Bash and node are looked up and the launcher built as that environment
// has them, not in a test's fake home.
var startEnv = func() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	return os.Environ()
}()

// Write writes the fake tool path (bin/gh) running script, which starts with a #! line, and returns the path that
// starts it: path itself, mode 0o755, on macOS and Linux; <path>.exe on Windows. On Windows a test whose script has
// no program there (#!/bin/zsh) or that runs without Git Bash or the go tool is skipped, saying why.
func Write(t testing.TB, path, script string) string {
	t.Helper()
	return WriteMode(t, path, script, 0o755)
}

// WriteMode is Write with the file mode the script gets on macOS and Linux.
func WriteMode(t testing.TB, path, script string, mode os.FileMode) string {
	t.Helper()
	if !strings.HasPrefix(script, "#!") {
		t.Fatalf("fakeexe: a fake tool starts with a #! line naming what runs it: %s", path)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte(script), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil { // WriteFile keeps an existing file's mode and applies the umask
			t.Fatal(err)
		}
		return path
	}
	first, body, _ := strings.Cut(script, "\n")
	command, err := windowsCommand(strings.TrimSpace(strings.TrimSuffix(first[2:], "\r")))
	if err != nil {
		t.Skipf("fakeexe: %v", err)
	}
	program, err := launcher()
	if err != nil {
		t.Skipf("fakeexe: %v", err)
	}
	stem := path
	if strings.EqualFold(filepath.Ext(stem), ".exe") {
		stem = strings.TrimSuffix(stem, filepath.Ext(stem))
	}
	if err := os.WriteFile(stem+".fake", []byte("#!"+commandLine(command)+"\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	// A script written by hand at the same path goes: PowerShell takes <dir>\<name> for `& '<dir>\<name>'` before
	// <name>.exe, and would hand it to the dialog.
	if head, err := os.ReadFile(stem); err == nil && bytes.HasPrefix(head, []byte("#!")) {
		if err := os.Remove(stem); err != nil {
			t.Fatal(err)
		}
	}
	exe := stem + ".exe"
	if err := copyLauncher(program, exe); err != nil {
		t.Fatal(err)
	}
	return exe
}

// Script is the file that holds the script of the fake tool at path (what Write returned, or the path given to it):
// <name>.fake on Windows, the fake itself elsewhere. A test that edits a fake's script in place reads and writes it.
func Script(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	if strings.EqualFold(filepath.Ext(path), ".exe") {
		path = strings.TrimSuffix(path, filepath.Ext(path))
	}
	return path + ".fake"
}

// windowsCommand is the Windows command (a list) for a script whose first line is #!<line>: Git Bash's sh or bash for
// a shell script, node for #!/usr/bin/env node, with the line's own options after the program.
func windowsCommand(line string) ([]string, error) {
	program, args, _ := strings.Cut(line, " ")
	fields := strings.Fields(args)
	name := program[strings.LastIndexAny(program, `/\`)+1:]
	if name == "env" {
		fields = slicesDelete(fields, "-S")
		if len(fields) == 0 {
			return nil, fmt.Errorf("#!%s names no program", line)
		}
		name, fields = fields[0], fields[1:]
	}
	switch name {
	case "sh", "bash":
		bash, err := gitBash()
		if err != nil {
			return nil, err
		}
		if sh := filepath.Join(filepath.Dir(bash), "sh.exe"); name == "sh" && isFile(sh) {
			bash = sh
		}
		return append([]string{bash}, fields...), nil
	case "node":
		node, err := lookStart("node")
		if err != nil {
			return nil, fmt.Errorf("#!%s: no node on PATH: %v", line, err)
		}
		return append([]string{node}, fields...), nil
	}
	return nil, fmt.Errorf("Windows has no program for #!%s here: write the fake for sh, bash or node", line)
}

func slicesDelete(list []string, drop string) []string {
	out := list[:0:0]
	for _, s := range list {
		if s != drop {
			out = append(out, s)
		}
	}
	return out
}

// gitBash is Git for Windows' bin\bash.exe, chosen as scripts/host_bash.py chooses it (#32453): PERSONA_BASH when set,
// else the one installed with the first git.exe on PATH, else the default install directory. Never a bare bash: on
// Windows that is WSL's launcher in System32, which runs the script in a Linux distro.
func gitBash() (string, error) {
	if configured := strings.TrimSpace(startGetenv("PERSONA_BASH")); configured != "" {
		if !isFile(configured) {
			return "", fmt.Errorf("PERSONA_BASH is %q, which is not a file", configured)
		}
		return filepath.Abs(configured)
	}
	var candidates []string
	if git, err := lookStart("git"); err == nil {
		// Git for Windows keeps git.exe in cmd\, bin\ or mingw64\bin\ and bash.exe in bin\ of the same install.
		dir := filepath.Dir(git)
		for range 3 {
			candidates = append(candidates, filepath.Join(dir, "bin", "bash.exe"))
			dir = filepath.Dir(dir)
		}
	}
	for _, base := range []string{startGetenv("ProgramW6432"), startGetenv("ProgramFiles")} {
		if base != "" {
			candidates = append(candidates, filepath.Join(base, "Git", "bin", "bash.exe"))
		}
	}
	for _, candidate := range candidates {
		if isFile(candidate) {
			return filepath.Abs(candidate)
		}
	}
	return "", errors.New("Windows runs fake tools' shell scripts in Git Bash, never WSL's bash.exe: install Git for Windows, or set PERSONA_BASH to its bin\\bash.exe")
}

// startGetenv is os.Getenv as the test binary started (Windows names variables without regard to case).
func startGetenv(key string) string {
	for _, entry := range startEnv {
		if name, value, ok := strings.Cut(entry, "="); ok && strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

// lookStart is exec.LookPath on the PATH the test binary started with.
func lookStart(name string) (string, error) {
	for _, dir := range filepath.SplitList(startGetenv("PATH")) {
		dir = strings.Trim(dir, `"`)
		if dir == "" || strings.Contains(strings.ToLower(dir), `\windowsapps`) { // the Store's app aliases
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return filepath.Abs(path)
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// commandLine joins a command as a Windows command line: each word in double quotes, backslashes doubled before a
// quote and at the end, which the C runtime and Git Bash read back the same (the launcher quotes its arguments so).
func commandLine(command []string) string {
	quoted := make([]string, len(command))
	for i, word := range command {
		var b strings.Builder
		b.WriteByte('"')
		backslashes := 0
		for _, c := range word {
			if c == '\\' {
				backslashes++
				continue
			}
			if c == '"' {
				backslashes = backslashes*2 + 1
			}
			b.WriteString(strings.Repeat(`\`, backslashes))
			b.WriteRune(c)
			backslashes = 0
		}
		b.WriteString(strings.Repeat(`\`, backslashes*2))
		b.WriteByte('"')
		quoted[i] = b.String()
	}
	return strings.Join(quoted, " ")
}

var built struct {
	sync.Mutex
	path string
}

// launcher is the launcher program, built from testdata/launcher once into the temporary directory and reused by
// every later test and test binary on this computer.
func launcher() (string, error) {
	built.Lock()
	defer built.Unlock()
	if built.path != "" {
		return built.path, nil
	}
	sum := sha256.Sum256(append([]byte(runtime.GOARCH+"\n"), launcherSource...))
	temp := startGetenv("TMP")
	if temp == "" {
		temp = startGetenv("TEMP")
	}
	if temp == "" {
		temp = os.TempDir()
	}
	path := filepath.Join(temp, "persona-fake-exe", "go-launcher-"+hex.EncodeToString(sum[:8])+".exe")
	if isFile(path) {
		built.path = path
		return path, nil
	}
	goTool, err := lookStart("go")
	if err != nil {
		if goTool, err = exec.LookPath(filepath.Join(runtime.GOROOT(), "bin", "go")); err != nil {
			return "", fmt.Errorf("no go tool to build the fake tool launcher: %v", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(filepath.Dir(path), "build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if err := os.WriteFile(filepath.Join(work, "go.mod"), []byte("module example.com/fakeexelauncher\n\ngo 1.21\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(work, "main.go"), launcherSource, 0o644); err != nil {
		return "", err
	}
	out := filepath.Join(work, "launcher.exe")
	cmd := exec.Command(goTool, "build", "-buildvcs=false", "-trimpath", "-o", out, ".")
	cmd.Dir = work
	cmd.Env = append(withoutGoTarget(startEnv), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build of the fake tool launcher: %v\n%s", err, b)
	}
	if err := os.Rename(out, path); err != nil && !isFile(path) { // another test binary built it at the same time
		return "", err
	}
	built.path = path
	return path, nil
}

func withoutGoTarget(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "GOOS", "GOARCH", "GOFLAGS", "GOWORK", "CGO_ENABLED", "GOTOOLCHAIN":
			continue
		}
		out = append(out, entry)
	}
	return out
}

// copyLauncher puts the launcher at exe. A fake written again is a new file, as a script written again is elsewhere
// (code that remembers a program until its file changes sees the change), unless it is running: Windows can't replace
// a running program, and it already is the launcher, the same for every fake.
func copyLauncher(program, exe string) error {
	want, err := os.ReadFile(program)
	if err != nil {
		return err
	}
	err = os.WriteFile(exe, want, 0o755)
	if have, readErr := os.ReadFile(exe); err != nil && readErr == nil && bytes.Equal(have, want) {
		return nil
	}
	return err
}
