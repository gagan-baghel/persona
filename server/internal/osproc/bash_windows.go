package osproc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// gitBashMissing is BashCommand's error on a Windows computer without Git Bash.
const gitBashMissing = "Windows runs bash scripts in Git Bash, never WSL's bash.exe: install Git for Windows, or set PERSONA_BASH to its bin\\bash.exe"

// gitBash is Git for Windows' bin\bash.exe, chosen as scripts/host_bash.py and the tests' fakeexe choose it (#32453):
// PERSONA_BASH when set, else the one installed with the first git.exe on PATH, else the default install directory.
// Never a bare "bash", which is WSL's launcher in System32.
func gitBash() (string, error) { return gitBashFrom(os.Getenv, exec.LookPath) }

func gitBashFrom(getenv func(string) string, lookPath func(string) (string, error)) (string, error) {
	if configured := strings.TrimSpace(getenv("PERSONA_BASH")); configured != "" {
		if !isRegularFile(configured) {
			return "", fmt.Errorf("PERSONA_BASH is %q, which is not a file", configured)
		}
		return filepath.Abs(configured)
	}
	var candidates []string
	if git, err := lookPath("git"); err == nil {
		// Git for Windows keeps git.exe in cmd\, bin\ or mingw64\bin\ and bash.exe in bin\ of the same install.
		dir := filepath.Dir(git)
		for range 3 {
			candidates = append(candidates, filepath.Join(dir, "bin", "bash.exe"))
			dir = filepath.Dir(dir)
		}
	}
	for _, base := range []string{getenv("ProgramW6432"), getenv("ProgramFiles")} {
		if base != "" && filepath.IsAbs(base) {
			candidates = append(candidates, filepath.Join(base, "Git", "bin", "bash.exe"))
		}
	}
	for _, candidate := range candidates {
		if isRegularFile(candidate) {
			return filepath.Abs(candidate)
		}
	}
	return "", errors.New(gitBashMissing)
}

func isRegularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// MSYSCmdLine writes the command line of a BashCommand the way Git Bash splits it; call it after cmd.SysProcAttr is
// set. Go quotes for the MSVC runtime, whose \" outside quotes MSYS reads as a literal \ that opens a quote, so a JSON
// argument ran together with the next ones (#6418), and MSYS expands an unquoted * against the working directory. Each
// argument is quoted whole, with \ and " escaped. A command whose program is not a bash.exe keeps Go's quoting.
func MSYSCmdLine(cmd *exec.Cmd) {
	if cmd.Err != nil || !strings.EqualFold(filepath.Base(cmd.Path), "bash.exe") {
		return
	}
	parts := make([]string, len(cmd.Args))
	for i, a := range cmd.Args {
		if i == 0 {
			parts[i] = syscall.EscapeArg(a)
			continue
		}
		parts[i] = `"` + msysEscapes.Replace(a) + `"`
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = strings.Join(parts, " ")
}

var msysEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
