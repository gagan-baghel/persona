//go:build linux

package nodeupdate

import "os"

// currentSystemdScope classifies the running process's own cgroup. It is a var so tests can exercise the system-level
// branch without running as root or inside a system unit.
var currentSystemdScope = func() string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return systemdScopeUnknown
	}
	return classifySystemdScope(string(b))
}

// currentEuid reports the process's effective user id.
var currentEuid = os.Geteuid
