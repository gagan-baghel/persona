package nodeupdate

import "strings"

// Systemd manager scopes that own a process's cgroup. These are plain string discriminants rather than named primitive
// types: nodeupdate is an application package whose domain-rule baseline permits no new app-named-primitive types.
const (
	systemdScopeUnknown = ""
	systemdScopeUser    = "user"
	systemdScopeSystem  = "system"
)

// Resolved rollback-watchdog isolation mechanisms.
const (
	// watchdogDetached is a session-detached child still in the node's cgroup. It is safe only when launchd or an
	// explicitly declared --supervised supervisor guarantees the node is restarted outside the cgroup teardown.
	watchdogDetached = "detached"
	// watchdogSystemdUser runs the watchdog in an independent transient unit of the user systemd manager.
	watchdogSystemdUser = "systemd-user"
	// watchdogSystemdSystem runs the watchdog in an independent transient unit of the system systemd manager.
	watchdogSystemdSystem = "systemd-system"
)

// classifySystemdScope maps /proc/self/cgroup text (cgroup v1 or v2) to the systemd manager that owns the process.
// A path under /user.slice belongs to a user service (user@<uid>.service or a user app slice). Any other named
// service or slice is a system-level unit, including an administrator's custom resource slice. The classifier is pure
// so the fail-closed policy is testable without systemd or root.
func classifySystemdScope(cgroup string) string {
	scope := systemdScopeUnknown
	for _, line := range strings.Split(cgroup, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		controller, path := parts[1], parts[2]
		// cgroup v1 repeats the path under every controller; only the systemd controller names the unit. The v2
		// unified line has an empty controller field.
		if controller != "" && controller != "name=systemd" {
			continue
		}
		path = strings.TrimSpace(path)
		if path == "" || path == "/" {
			continue
		}
		if path == "/user.slice" || strings.HasPrefix(path, "/user.slice/") {
			return systemdScopeUser
		}
		if strings.HasSuffix(path, ".service") || strings.Contains(path, ".service/") ||
			strings.HasSuffix(path, ".slice") || strings.Contains(path, ".slice/") ||
			strings.HasSuffix(path, ".scope") || strings.Contains(path, ".scope/") {
			scope = systemdScopeSystem
		}
	}
	return scope
}

// resolveSystemdWatchdog chooses the watchdog isolation for a Linux process systemd invoked (INVOCATION_ID set). The
// decision is made once from observed facts; it never retries another launcher after a failure. A system context that
// cannot create an independent system unit (an unprivileged account) and has no usable user manager is fail-closed: it
// returns a non-empty reason instead of silently spawning a child that a KillMode=control-group unit would kill with
// the node. An explicit --supervised declaration is the operator's opt-in to the detached-session watchdog.
func resolveSystemdWatchdog(scope string, euid int, supervised bool) (kind string, reason string) {
	switch scope {
	case systemdScopeUser:
		return watchdogSystemdUser, ""
	case systemdScopeSystem, systemdScopeUnknown:
		if euid == 0 {
			return watchdogSystemdSystem, ""
		}
		if supervised {
			return watchdogDetached, ""
		}
		return watchdogDetached, systemdSystemUnsupervised
	}
	return watchdogDetached, systemdSystemUnsupervised
}
