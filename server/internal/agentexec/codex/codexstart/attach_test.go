package codexstart

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestTerminalUpdateDefault(t *testing.T) {
	const endpoint = "unix:///example.sock"
	for _, argv := range [][]string{
		AttachArgs([]string{"codex"}, endpoint, "thread"),
		AttachArgs([]string{filepath.Join("bin", "codex"), "--no-alt-screen"}, endpoint, "thread"),
		{"codex", "resume", "--remote", endpoint, "thread"},
	} {
		got := terminalArgs(slices.Clone(argv))
		if got[1] != noStartupUpdate || !slices.Equal(got[2:], argv[1:]) || !slices.Equal(terminalArgs(got), got) {
			t.Fatalf("remote argv changed: %q", got)
		}
		if ep, id := AttachedThread(got[1:]); ep != endpoint || id != "thread" {
			t.Fatalf("update inventory lost %q: %q %q", got, ep, id)
		}
	}
	for _, argv := range [][]string{
		{"codex"}, {"codex", "resume", "thread"}, {"codex", "--", "--remote"},
		{"custom-launcher", "--remote", endpoint},
	} {
		if got := terminalArgs(slices.Clone(argv)); !slices.Equal(got, argv) {
			t.Fatalf("changed local route or custom launcher: %q", got)
		}
	}
	for _, argv := range [][]string{
		{noStartupUpdate, noStartupUpdate, "--remote", endpoint, "resume", "thread"},
		{"--config=model=other", "--remote", endpoint, "resume", "thread"},
		{noStartupUpdate, "--remote", endpoint, "resume", "thread", "prompt"},
		{noStartupUpdate, "--remote", endpoint, "--no-alt-screen", "resume"},
	} {
		if ep, id := AttachedThread(argv); ep != "" || id != "" {
			t.Fatalf("ambiguous resume accepted: %q", argv)
		}
	}
}
