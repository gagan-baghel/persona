//go:build windows

package node

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Legacy fixtures may still locate Bash; production code never does.
func gitBash() string {
	exists := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	if p := os.Getenv("CLAUDE_CODE_GIT_BASH_PATH"); p != "" && exists(p) {
		return p
	}
	var cands []string
	if git, err := exec.LookPath("git"); err == nil {
		// <Git>\cmd\git.exe, <Git>\bin\git.exe or <Git>\mingw64\bin\git.exe
		dir := filepath.Dir(filepath.Dir(git))
		cands = append(cands, filepath.Join(dir, "bin", "bash.exe"), filepath.Join(filepath.Dir(dir), "bin", "bash.exe"))
	}
	for _, base := range []string{os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
		if base != "" {
			cands = append(cands, filepath.Join(base, "Git", "bin", "bash.exe"))
		}
	}
	for _, c := range cands {
		if exists(c) {
			return c
		}
	}
	return ""
}
