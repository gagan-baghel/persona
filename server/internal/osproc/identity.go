package osproc

import "github.com/nwverse/persona/server/internal/procinfo"

// ProcIdentity is a platform-exact identity of one process instance, taken once
// and matched later, so a pid a new process has reused is never mistaken for
// the process that was recorded. Start uses procinfo.StartMark's canonical
// format at the platform's full resolution: "linux:<ticks>" on Linux,
// "darwin:<sec>.<usec>" on macOS, and "windows:<ticks>" on Windows. The zero
// value matches nothing, so a platform that gives no reading safely degrades
// to whatever weaker check the caller keeps on its own.
type ProcIdentity struct {
	Start string
}

// Canonical returns id normalized into procinfo.StartMark's canonical format,
// translating legacy persisted "ticks:", "usec:", and "ft:" identities from
// pre-upgrade processes. Empty or malformed identities return the zero value.
func (id ProcIdentity) Canonical() ProcIdentity {
	if mark, ok := procinfo.CanonicalStartMark(id.Start); ok {
		return ProcIdentity{Start: mark}
	}
	return ProcIdentity{}
}

// Matches reports whether id and other refer to the same canonical process
// start mark. Empty or malformed identities never match.
func (id ProcIdentity) Matches(other ProcIdentity) bool {
	a, b := id.Canonical(), other.Canonical()
	return a.Start != "" && a == b
}

// Identify takes the identity of pid. A process that does not exist, or one
// whose start time the platform cannot read, gives the zero value. On Linux,
// exited but unreaped processes also give the zero value.
func Identify(pid int) ProcIdentity {
	if pid < 1 {
		return ProcIdentity{}
	}
	return identify(pid)
}

// IdentifyKnown also reports whether the platform gave a conclusive reading:
// a nonzero identity names a process instance; a zero identity with known=true
// means it is gone (including a Linux zombie). known=false means unavailable,
// so callers may use a weaker check. Identify alone loses that distinction.
func IdentifyKnown(pid int) (id ProcIdentity, known bool) {
	if pid < 1 {
		return ProcIdentity{}, true
	}
	return identifyKnown(pid)
}

// StillIs says whether pid is still running and is still that exact process
// instance. A pid reused by another process starts at another time and fails.
func (id ProcIdentity) StillIs(pid int) bool {
	want := id.Canonical()
	if pid < 1 || want.Start == "" {
		return false
	}
	return identify(pid) == want
}

// KillIfStill ends the process pid, but only when it is still the exact
// instance this identity was taken from. Where the platform can pin an
// instance (a pidfd on Linux, a process handle on Windows) the check and the
// kill act on that one instance, so a pid reused between the two is never hit.
// The process being gone, or no longer that instance, is not an error.
func (id ProcIdentity) KillIfStill(pid int) error {
	want := id.Canonical()
	if pid < 1 || want.Start == "" {
		return nil
	}
	if handled, err := want.killPinned(pid); handled {
		return err
	}
	// No pinning here: verify the identity, then kill by pid — the window
	// between the two one syscall wide.
	if !want.StillIs(pid) {
		return nil
	}
	return Kill(pid)
}
