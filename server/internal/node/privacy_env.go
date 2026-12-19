package node

import (
	"os"
	"path/filepath"
	"sync"
)

// nodePrivacyEnv are the environment variables every node program gets about the macOS privacy attribution the node
// itself runs under (#16271). A package that takes over the built-in imessage program is a child of the node process;
// TCC's responsible-process attribution is inherited across fork/exec, so the node's existing Full Disk Access covers
// it, and the package's denial guide must name the same program the built-in reader names.
//
// PERSONA_NODE_VIA is how the node was started ("launchd" or "ssh"; omitted when unknown) and
// PERSONA_NODE_PRIVACY_PROGRAM is the program TCC holds the grant to (fullDiskAccessProgram: the LaunchAgent's
// program, the node binary, or the ssh responsible program's wording input). Both are set only on darwin and only
// when known; on Linux and Windows the slice is nil and the child environment is unchanged. The names carry the
// reserved PERSONA_ prefix (compat.ReservedEnv), so no manifest's env can set or override them: ph.run appends them
// after the manifest variables and skips reserved names from manifests.
func nodePrivacyEnv(goos, via, program string) []string {
	if goos != "darwin" {
		return nil
	}
	var env []string
	if via != "" {
		env = append(env, "PERSONA_NODE_VIA="+via)
	}
	if program != "" {
		env = append(env, "PERSONA_NODE_PRIVACY_PROGRAM="+program)
	}
	return env
}

// nodePrivacy is the once-per-process macOS privacy attribution of the node.
type nodePrivacy struct {
	via     string // launchedVia(os.Getenv): "ssh", "launchd" or ""
	program string // fullDiskAccessProgram: the program to name in a Full Disk Access guide
}

// nodePrivacyValues computes the attribution once per process: the start way from the environment, the node's own
// executable with symlinks resolved (the update target), the home directory, and the TCC program for the launchd
// label (XPC_SERVICE_NAME). The same inputs the node doctor's preflight uses (preflight.go).
var nodePrivacyValues = sync.OnceValue(func() nodePrivacy {
	via := launchedVia(os.Getenv)
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	home, _ := os.UserHomeDir()
	return nodePrivacy{
		via:     via,
		program: fullDiskAccessProgram(via, home, os.Getenv("XPC_SERVICE_NAME"), exe),
	}
})
