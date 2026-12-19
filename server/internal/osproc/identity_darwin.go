//go:build darwin

package osproc

import "github.com/nwverse/persona/server/internal/procinfo"

// identify asks the kernel for the process's start time via procinfo.StartMark
// (kern.proc.pid), exact to the microsecond — far past what a pid reused within
// the same second can dodge.
func identify(pid int) ProcIdentity {
	return ProcIdentity{Start: procinfo.StartMark(pid)}
}

// killPinned cannot pin a process instance on macOS; the unpinned path checks
// the exact identity and kills by pid, its window one syscall wide.
func (ProcIdentity) killPinned(int) (bool, error) { return false, nil }
