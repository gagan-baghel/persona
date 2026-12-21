package codexstart

import (
	"os"
	"path/filepath"
	"slices"
)

// AttachArgs builds the terminal argv that resumes a prepared app-server
// thread through its remote endpoint: the launcher binary, --remote, the
// preserved --no-alt-screen switch, then "resume <thread>".
func AttachArgs(argv []string, endpoint, threadID string) []string {
	args := []string{argv[0], "--remote", endpoint}
	if slices.Contains(argv, "--no-alt-screen") {
		args = append(args, "--no-alt-screen")
	}
	return append(args, "resume", threadID)
}

// noStartupUpdate is the one extra option the native update inventory can
// recognize on a Persona terminal without weakening its exact resume match.
const noStartupUpdate = "--config=check_for_update_on_startup=false"

// A remote terminal can wait for an update even after its server has started
// the turn. Apply the default at exec, before any explicit launcher overrides.
// Plain local starts must keep their shared daemon: -c would opt them out.
func terminalArgs(argv []string) []string {
	options := argv
	if i := slices.Index(options, "--"); i >= 0 {
		options = options[:i]
	}
	if !OnRemote(options) || filepath.Base(argv[0]) != "codex" || slices.Contains(options, noStartupUpdate) {
		return argv
	}
	return slices.Insert(argv, 1, noStartupUpdate)
}

// AttachedThread matches only the exact remote resume emitted by AttachArgs,
// with or without the terminal default. The caller checks the executable,
// observed endpoint and thread identity before using it for update inventory.
func AttachedThread(args []string) (endpoint, thread string) {
	if len(args) > 0 && args[0] == noStartupUpdate {
		args = args[1:]
		if len(args) == 4 && args[0] == "resume" && args[1] == "--remote" {
			return args[2], args[3]
		}
	}
	if len(args) < 4 || args[0] != "--remote" {
		return "", ""
	}
	endpoint, rest := args[1], args[2:]
	if rest[0] == "--no-alt-screen" {
		rest = rest[1:]
	}
	if len(rest) != 2 || rest[0] != "resume" {
		return "", ""
	}
	return endpoint, rest[1]
}

// RolloutExists reports whether path is a non-empty regular rollout file.
func RolloutExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}
