package node

import "golang.org/x/sys/unix"

// From <sys/resource.h>: setpriority(PRIO_DARWIN_THREAD, 0, PRIO_DARWIN_BG) puts the calling thread in the background
// band (lowest CPU and disk I/O priority, the background QoS class); x/sys/unix does not name them.
const (
	prioDarwinThread = 3
	prioDarwinBG     = 0x1000
)

// lowerThreadPriority moves the calling OS thread, which the caller has locked and never unlocks, to the background
// band; false when the system refused.
func lowerThreadPriority() bool {
	return unix.Setpriority(prioDarwinThread, 0, prioDarwinBG) == nil
}
