package histguard

import (
	"sync"
	"time"
)

// AttentionScan is one conversation snapshot queued for asynchronous attention classification.
type AttentionScan struct {
	machine   string
	session   string
	rev       int64
	status    string
	lastText  string
	updatedAt time.Time
}

// NewAttentionScan constructs an AttentionScan from a session's revision and change-detection fields.
func NewAttentionScan(machine, session string, rev int64, status, lastText string, updatedAt time.Time) AttentionScan {
	return AttentionScan{
		machine:   machine,
		session:   session,
		rev:       rev,
		status:    status,
		lastText:  lastText,
		updatedAt: updatedAt,
	}
}

// Machine returns the target machine ID.
func (s AttentionScan) Machine() string { return s.machine }

// Session returns the target session ID.
func (s AttentionScan) Session() string { return s.session }

// Rev returns the session revision.
func (s AttentionScan) Rev() int64 { return s.rev }

type attentionOpenSig struct {
	rev       int64
	status    string
	lastText  string
	updatedAt int64
}

func (s AttentionScan) sig() attentionOpenSig {
	var updated int64
	if !s.updatedAt.IsZero() {
		updated = s.updatedAt.UnixNano()
	}
	return attentionOpenSig{rev: s.rev, status: s.status, lastText: s.lastText, updatedAt: updated}
}

// AttentionScans runs at most one classification per conversation at a time, always targeting the
// newest requested revision. Settled revisions are skipped, and persistently unsettled (open)
// silent rounds back off exponentially while the session snapshot remains unchanged.
type AttentionScans struct {
	mu      sync.Mutex
	nowFn   func() time.Time
	next    map[string]AttentionScan
	running map[string]bool
	settled map[string]int64
	open    OpenBackoff[attentionOpenSig]
}

// SetNowFunc overrides the clock used for open-round backoff (for deterministic tests).
func (a *AttentionScans) SetNowFunc(fn func() time.Time) {
	a.mu.Lock()
	a.nowFn = fn
	a.mu.Unlock()
}

func (a *AttentionScans) nowLocked() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

// Want enqueues scan for key and reports true when the caller should launch the worker goroutine.
func (a *AttentionScans) Want(key string, scan AttentionScan) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.settled[key] == scan.rev || !a.open.Allow(key, scan.sig(), a.nowLocked()) {
		return false
	}
	if a.next == nil {
		a.next, a.running, a.settled = map[string]AttentionScan{}, map[string]bool{}, map[string]int64{}
	}
	a.next[key] = scan
	if a.running[key] {
		return false
	}
	a.running[key] = true
	return true
}

// Take dequeues the newest requested scan for key, or clears running and returns false when done.
func (a *AttentionScans) Take(key string) (AttentionScan, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	scan, ok := a.next[key]
	if !ok {
		delete(a.running, key)
		return AttentionScan{}, false
	}
	delete(a.next, key)
	return scan, true
}

// Settle records that rev's verdict is cached and clears any open-round backoff state.
func (a *AttentionScans) Settle(key string, rev int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.settled == nil {
		a.settled = map[string]int64{}
	}
	a.settled[key] = rev
	a.open.Clear(key)
}

// NoteUnsettled records an unclosed silent round scan and backs off repeated unchanged retries.
func (a *AttentionScans) NoteUnsettled(key string, scan AttentionScan) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sig := scan.sig()
	if a.open.Note(key, sig, a.nowLocked()) {
		if pending, ok := a.next[key]; ok && pending.sig() == sig {
			delete(a.next, key)
		}
	}
}
