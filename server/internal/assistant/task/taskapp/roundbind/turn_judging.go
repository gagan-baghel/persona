package roundbind

import "sync"

// Judging counts, by task, the turn ends being handled (a receipt and the judgment after it), so that the sweep leaves
// them alone, and so that a service that stops waits until none is (Wait); once it is stopped for good (Stop), a
// judgment that ends applies nothing: it must not write after the next service has read the store. Its lock is a
// leaf. The zero value is ready to use.
type Judging struct {
	mu      sync.Mutex
	n       map[string]int
	idle    chan struct{} // closed once none is handled (Wait)
	stopped bool
}

// Stop says that no judgment ending from now on is applied (Stopped).
func (j *Judging) Stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.stopped = true
}

// Stopped says whether Stop was called.
func (j *Judging) Stopped() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stopped
}

// Add counts n more turn ends of task todo being handled (-1: one is done).
func (j *Judging) Add(todo string, n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.n == nil {
		j.n = map[string]int{}
	}
	if j.n[todo] += n; j.n[todo] <= 0 {
		delete(j.n, todo)
	}
	if len(j.n) == 0 && j.idle != nil {
		close(j.idle)
		j.idle = nil
	}
}

// Has says whether a turn end of task todo is being handled.
func (j *Judging) Has(todo string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.n[todo] > 0
}

// Wait returns once no turn end is being handled.
func (j *Judging) Wait() {
	j.mu.Lock()
	if len(j.n) == 0 {
		j.mu.Unlock()
		return
	}
	if j.idle == nil {
		j.idle = make(chan struct{})
	}
	idle := j.idle
	j.mu.Unlock()
	<-idle
}
