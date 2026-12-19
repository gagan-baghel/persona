package repomirrors

import "sync"

// Syncs share the Node's single-flight logic. Removal takes exclusive access
// from the configuration read through the Node call and the store write.
type activity struct {
	mu     sync.Mutex
	active map[[2]string]int // positive: users of a pair, -1: removal
}

func (a *activity) begin(machineID, repoID string, remove bool) (release func()) {
	key := [2]string{machineID, repoID}
	a.mu.Lock()
	defer a.mu.Unlock()
	count := a.active[key]
	if count < 0 || remove && count != 0 {
		return nil
	}
	if a.active == nil {
		a.active = make(map[[2]string]int)
	}
	if remove {
		a.active[key] = -1
	} else {
		a.active[key] = count + 1
	}
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.active[key] > 1 {
			a.active[key]--
		} else {
			delete(a.active, key)
		}
	}
}
