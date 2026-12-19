// Package commandport registers local commands for personad and persona-node.
//
// The composition root registers a Go function or an Executable at init time,
// under the provider's build constraint. Neither needs to import this package.
// An omitted command has no usage entry and cannot be discovered via PATH.
package commandport

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Command receives the arguments after its name unchanged, owns flag and help
// handling, and returns the process exit code. The caller owns the streams.
type Command func(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int

// Executable adapts a trusted absolute path without a shell or argument parsing.
func Executable(path string) Command {
	if !filepath.IsAbs(path) {
		panic("commandport: executable path must be absolute")
	}
	return func(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		if err := cmd.Run(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() >= 0 {
				return exit.ExitCode()
			}
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
}

type command struct {
	run   Command
	usage string
}

var commands = map[string]command{}

// AddCommand provides the device command name and its lines in the usage text, written as the other device commands'
// lines are ("  personad <name> …" and its indented explanation, without a trailing newline). Init only.
func AddCommand(name, usage string, run Command) {
	if name == "" || strings.ContainsFunc(name, unicode.IsSpace) || strings.TrimSpace(usage) == "" || run == nil {
		panic("commandport: a command needs a single name, usage and runner")
	}
	if _, dup := commands[name]; dup {
		panic("commandport: command " + name + " provided twice")
	}
	commands[name] = command{run, usage}
}

// LookupCommand is the command name runs, if a module in this build provides one.
func LookupCommand(name string) (Command, bool) {
	c, ok := commands[name]
	return c.run, ok
}

// CommandUsage is the usage lines of the provided commands, by name, each ending in a newline ("" without any).
func CommandUsage() string {
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		b.WriteString(strings.TrimRight(commands[name].usage, "\n"))
		b.WriteByte('\n')
	}
	return b.String()
}
