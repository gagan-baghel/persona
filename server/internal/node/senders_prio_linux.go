package node

import "golang.org/x/sys/unix"

// lowerThreadPriority gives the calling OS thread, which the caller has locked and never unlocks, the lowest nice;
// false when the system refused.
func lowerThreadPriority() bool {
	return unix.Setpriority(unix.PRIO_PROCESS, unix.Gettid(), 19) == nil
}
