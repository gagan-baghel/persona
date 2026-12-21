package node

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/herdrcore"
	"github.com/nwverse/persona/server/internal/host"
)

// agentForegrounds puts the agent in front where herdr-core names a program above it. On Windows herdr-core reports
// the first program its shell started (for example Git Bash running claude.exe, #11214). On Linux and macOS it
// reports the foreground process-group leader, so a non-exec shell wrapper (for example a bash script that sets up a
// temporary config and traps EXIT instead of exec'ing claude) or another launcher wrapper (node, env, python) hides
// the real agent beneath it (#18630). A terminal whose foreground is a wrapper gets the nearest supported agent below
// that program instead, with its own pid (the one Claude Code names ~/.claude/sessions/<pid>.json by). Plain
// interactive shells on Unix and nested classic herdr clients are left untouched so backgrounded or nested sessions
// are never claimed. The process table is read at most once per call, and only when some terminal needs it.
func agentForegrounds(ctx context.Context, ts []herdrcore.Terminal, readProcs func(context.Context) (map[int]proc, error)) {
	agentForegroundsForOS(ctx, ts, runtime.GOOS, readProcs)
}

func agentForegroundsForOS(ctx context.Context, ts []herdrcore.Terminal, goos string, readProcs func(context.Context) (map[int]proc, error)) {
	if readProcs == nil {
		readProcs = listProcs
	}
	var children map[int][]int
	var procs map[int]proc
	for i := range ts {
		fg := ts[i].Foreground
		if !shouldResolveAgentBelow(fg, goos) {
			continue
		}
		if procs == nil {
			var err error
			if procs, err = readProcs(ctx); err != nil {
				return
			}
			children = procChildren(procs)
		}
		if pid := agentBelow(procs, children, fg.Pid); pid > 0 {
			name := procs[pid].cmd
			ts[i].Foreground = &herdrcore.Foreground{Pid: pid, Name: name, Argv: []string{name}, Cwd: fg.Cwd}
		}
	}
}

// shouldResolveAgentBelow reports whether fg may be a wrapper hiding a coding agent process below it.
func shouldResolveAgentBelow(fg *herdrcore.Foreground, goos string) bool {
	if fg == nil || fg.Pid <= 0 || nestedHerdr(fg) {
		return false
	}
	if host.AgentProgram(fg.Name) != "" || len(fg.Argv) > 0 && host.AgentProgram(fg.Argv[0]) != "" {
		return false
	}
	// On Unix, an interactive shell at its prompt may own backgrounded or stopped (& / Ctrl+Z) agents in other
	// process groups: only descend from a shell when it was invoked to run a script or -c command.
	if goos != "windows" && isShell(fg) && !shellRunsCommand(fg) {
		return false
	}
	return true
}

// shellRunsCommand reports whether a shell foreground process is executing a script or -c command rather than running
// as an interactive prompt (for example "bash /path/to/wrapper" or "sh -c 'claude ...'").
func shellRunsCommand(fg *herdrcore.Foreground) bool {
	if fg == nil || len(fg.Argv) <= 1 {
		return false
	}
	args := fg.Argv[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		if arg == "--" || arg == "-" {
			return i+1 < len(args) && args[i+1] != ""
		}
		if arg == "-o" || arg == "+o" || arg == "-O" || arg == "+O" || arg == "--rcfile" || arg == "--init-file" {
			i++
			continue
		}
		if strings.HasPrefix(arg, "--") {
			continue
		}
		if arg[0] == '-' || arg[0] == '+' {
			if arg[0] == '-' {
				flags := arg[1:]
				if strings.ContainsRune(flags, 'c') {
					return true
				}
				if strings.ContainsRune(flags, 's') {
					return false
				}
			}
			continue
		}
		return true
	}
	return false
}

// procChildren is each process's children, in pid order.
func procChildren(procs map[int]proc) map[int][]int {
	children := map[int][]int{}
	for pid, p := range procs {
		if p.ppid > 0 && p.ppid != pid {
			children[p.ppid] = append(children[p.ppid], pid)
		}
	}
	for _, c := range children {
		slices.Sort(c)
	}
	return children
}

// agentBelow is the nearest supported agent process below pid, breadth first; 0 when there is none.
// It never descends through a nested classic herdr client.
func agentBelow(procs map[int]proc, children map[int][]int, pid int) int {
	seen := map[int]bool{pid: true}
	queue := slices.Clone(children[pid])
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		cmd := procs[p].cmd
		if strings.EqualFold(strings.TrimSuffix(filepath.Base(cmd), ".exe"), "herdr") {
			continue
		}
		if host.AgentProgram(cmd) != "" || host.ClaudeVersionName(cmd) {
			return p
		}
		queue = append(queue, children[p]...)
	}
	return 0
}
