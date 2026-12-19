package node

import "strings"

// winProgName is progName on Windows (procs_windows.go). It splits the path itself rather than through path/filepath,
// so every platform's tests run it on Windows paths: the base name after the last \ or / (or a drive's colon), lower
// case, without ".exe", ".cmd" or ".bat". npm installs an Agent as a .cmd shim, and a launcher that names the shim
// leaves its word as argv[0] of the .exe it starts (personad codex-start), so the shim names the same program (#23170).
func winProgName(argv0 string) string {
	name := strings.TrimRight(argv0, `\/`)
	if i := strings.LastIndexAny(name, `\/:`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(name)
	for _, ext := range [...]string{".exe", ".cmd", ".bat"} {
		if base, ok := strings.CutSuffix(name, ext); ok {
			return base
		}
	}
	return name
}
