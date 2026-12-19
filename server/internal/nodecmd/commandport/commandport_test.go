package commandport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func emptyRegistry(t *testing.T) {
	t.Helper()
	saved := commands
	t.Cleanup(func() { commands = saved })
	commands = map[string]command{}
}

func TestCommands(t *testing.T) {
	emptyRegistry(t)
	if CommandUsage() != "" {
		t.Fatal("usage without commands")
	}
	if _, ok := LookupCommand("x"); ok {
		t.Fatal("x without a module")
	}
	AddCommand("y", "  personad y   the y command\n", func(context.Context, []string, io.Reader, io.Writer, io.Writer) int { return 2 })
	AddCommand("x", "  personad x   the x command", func(context.Context, []string, io.Reader, io.Writer, io.Writer) int { return 1 })
	run, ok := LookupCommand("x")
	if !ok || run(context.Background(), nil, nil, io.Discard, io.Discard) != 1 {
		t.Fatal("x is not the provided command")
	}
	if got, want := CommandUsage(), "  personad x   the x command\n  personad y   the y command\n"; got != want {
		t.Fatalf("usage %q, want %q", got, want)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a command provided twice does not panic")
		}
	}()
	AddCommand("x", "  personad x", run)
}

func TestInvalidCommands(t *testing.T) {
	emptyRegistry(t)
	run := func(context.Context, []string, io.Reader, io.Writer, io.Writer) int { return 0 }
	for name, invalid := range map[string]func(){
		"empty name":     func() { AddCommand("", "usage", run) },
		"multiple words": func() { AddCommand("two words", "usage", run) },
		"empty usage":    func() { AddCommand("empty", "\n", run) },
		"nil runner":     func() { AddCommand("nil", "usage", nil) },
		"relative path":  func() { Executable("from-path") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("accepted an invalid command")
				}
			}()
			invalid()
		})
	}
	if CommandUsage() != "" {
		t.Fatal("invalid command published usage")
	}
}

func TestExecutable(t *testing.T) {
	if len(os.Args) > 2 && os.Args[2] == "--" {
		if len(os.Args) == 3 {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "%q\n", os.Args[3:])
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			t.Fatal(err)
		}
		os.Exit(37)
	}
	emptyRegistry(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	AddCommand("echo", "  personad echo", Executable(self))
	run, ok := LookupCommand("echo")
	if !ok || CommandUsage() != "  personad echo\n" {
		t.Fatal("executable not discoverable")
	}
	args := []string{"-test.run=^TestExecutable$", "--", "--help", "two words", "", "$HOME;*"}
	var stdout, stderr bytes.Buffer
	input := "a\x00b\n" + strings.Repeat("data", 65536)
	code := run(t.Context(), args, strings.NewReader(input), &stdout, &stderr)
	if code != 37 || stdout.String() != input || stderr.String() != `["--help" "two words" "" "$HOME;*"]`+"\n" {
		t.Fatalf("exit %d, stdout %d bytes, stderr %q", code, stdout.Len(), stderr.String())
	}
	if code := run(t.Context(), args[:2], nil, io.Discard, io.Discard); code != 0 {
		t.Fatalf("success returned %d", code)
	}
}

func TestExecutableStartFailure(t *testing.T) {
	run := Executable(filepath.Join(t.TempDir(), "missing"))
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), nil, nil, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "missing") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
