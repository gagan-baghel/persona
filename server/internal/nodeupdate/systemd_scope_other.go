//go:build !linux

package nodeupdate

// currentSystemdScope is only consulted on Linux (systemd is detected there via INVOCATION_ID).
var currentSystemdScope = func() string { return systemdScopeUnknown }

// currentEuid is only consulted in the Linux systemd branch.
var currentEuid = func() int { return -1 }
