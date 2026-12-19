package local

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

// ProcessCwdInside: some process other than this one has its working directory at dir or under it. macOS asks lsof,
// Linux reads /proc; elsewhere the node cannot tell, an error.
func ProcessCwdInside(ctx context.Context, dir string) (bool, error) {
	d := realPath(filepath.Clean(dir))
	var cwds []string
	var err error
	switch runtime.GOOS {
	case "darwin":
		cwds, err = lsofCwds(ctx)
	case "linux":
		cwds, err = managedworkspace.ProcCwds()
	default:
		return false, errors.New("no process listing on " + runtime.GOOS)
	}
	for _, cwd := range cwds {
		if Within(realPath(filepath.Clean(cwd)), d) {
			return true, nil
		}
	}
	return false, err
}

// lsofCwds returns observed working directories and reports incomplete scans.
func lsofCwds(ctx context.Context) ([]string, error) {
	cmd := exec.CommandContext(ctx, "lsof", "-n", "-w", "-a", "-d", "cwd", "-Fpn")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	cwds := ParseLsofCwds(out.Bytes(), os.Getpid())
	if len(cwds) == 0 {
		if runErr == nil {
			runErr = errors.New("lsof listed no working directories")
		}
		return nil, runErr
	}
	return cwds, runErr
}

// ParseLsofCwds reads lsof -Fpn output: p<pid> then n<path> lines; self's are left out.
func ParseLsofCwds(out []byte, self int) []string {
	var cwds []string
	pid := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid != self && len(line) > 1:
			cwds = append(cwds, line[1:])
		}
	}
	return cwds
}
