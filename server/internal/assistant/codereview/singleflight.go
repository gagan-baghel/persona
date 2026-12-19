package codereview

import (
	"cmp"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Singleflight deduplicates concurrent code-review runs sharing the same (repo, base, head, diffDigest, reviewer)
// across #2173 automatic review and #1808 explicit session review. Its mutex is a strict leaf lock: callers perform
// all RPCs, store writes, and channel waits outside Singleflight.
type Singleflight struct {
	mu         sync.Mutex
	nextWaiter uint64
	flights    map[assistantwire.CodeReviewKey]*Flight
	byReviewer map[[2]string]*Flight
}

// Flight represents one shared in-flight code review execution and its physical cleanup ownership.
type Flight struct {
	owner           *Singleflight
	key             assistantwire.CodeReviewKey
	started         chan struct{}
	done            chan struct{}
	startedOnce     bool
	doneOnce        bool
	startInfo       assistantwire.CodeReviewStartInfo
	result          assistantwire.CodeReviewResult
	waiters         map[uint64]struct{}
	cleanupInFlight int
	cleanupFailed   bool
	cleanupDone     bool
}

// NewSingleflight creates an empty Singleflight coordinator.
func NewSingleflight() *Singleflight {
	return &Singleflight{
		flights:    map[assistantwire.CodeReviewKey]*Flight{},
		byReviewer: map[[2]string]*Flight{},
	}
}

func (sf *Singleflight) initLocked() {
	if sf.flights == nil {
		sf.flights = map[assistantwire.CodeReviewKey]*Flight{}
	}
	if sf.byReviewer == nil {
		sf.byReviewer = map[[2]string]*Flight{}
	}
}

// Acquire joins an active flight for key or creates a new leader flight when none is running.
// Every caller that acquires a flight must eventually release its waiterID via ReleaseWaiter or finish via Complete.
func (sf *Singleflight) Acquire(key assistantwire.CodeReviewKey) (fl *Flight, waiterID uint64, isLeader bool) {
	sf.mu.Lock()
	defer sf.mu.Unlock()
	sf.initLocked()
	sf.nextWaiter++
	waiterID = sf.nextWaiter
	if existing, ok := sf.flights[key]; ok && !existing.doneOnce && len(existing.waiters) > 0 {
		existing.waiters[waiterID] = struct{}{}
		return existing, waiterID, false
	}
	fl = &Flight{
		owner:   sf,
		key:     key,
		started: make(chan struct{}),
		done:    make(chan struct{}),
		waiters: map[uint64]struct{}{waiterID: {}},
	}
	sf.flights[key] = fl
	return fl, waiterID, true
}

// Started returns a channel closed once the leader publishes physical resources (or a start failure).
func (fl *Flight) Started() <-chan struct{} { return fl.started }

// Done returns a channel closed once the shared review produces a terminal result or all waiters leave.
func (fl *Flight) Done() <-chan struct{} { return fl.done }

// Key returns the deduplication key bound to this flight.
func (fl *Flight) Key() assistantwire.CodeReviewKey { return fl.key }

// StartInfo returns the published physical resource metadata for this flight.
func (fl *Flight) StartInfo() assistantwire.CodeReviewStartInfo {
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return fl.startInfo
}

// Result returns the terminal result published to this flight.
func (fl *Flight) Result() assistantwire.CodeReviewResult {
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return fl.result
}

// IsStarted reports whether PublishStart has already run for fl.
func (fl *Flight) IsStarted() bool {
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return fl.startedOnce
}

// IsDone reports whether fl has reached a terminal state.
func (fl *Flight) IsDone() bool {
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return fl.doneOnce
}

// ActiveWaiters reports the number of live waiters still attached to fl.
func (fl *Flight) ActiveWaiters() int {
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return len(fl.waiters)
}

// IsCleanupDone reports whether all claimed physical cleanup for fl has succeeded.
func (fl *Flight) IsCleanupDone() bool {
	if fl == nil {
		return false
	}
	fl.owner.mu.Lock()
	defer fl.owner.mu.Unlock()
	return fl.cleanupDone && fl.cleanupInFlight == 0
}

func (sf *Singleflight) evictLocked(fl *Flight) {
	if sf.flights[fl.key] == fl {
		delete(sf.flights, fl.key)
	}
	if fl.startInfo.ReviewerSessionID != "" {
		revKey := [2]string{string(fl.startInfo.MachineID), string(fl.startInfo.ReviewerSessionID)}
		if sf.byReviewer[revKey] == fl {
			delete(sf.byReviewer, revKey)
		}
	}
}

func hasPhysicalResources(info assistantwire.CodeReviewStartInfo) bool {
	return info.ReviewerSessionID != "" || info.Worktree != ""
}

// SetWorktree records the leader's disposable snapshot worktree immediately after worktree.snapshot succeeds,
// before PublishStart, so any early Complete/cancellation between snapshot creation and session start cleans it once.
// If the flight already reached a terminal state while worktree.snapshot was running, SetWorktree claims cleanup now.
func (sf *Singleflight) SetWorktree(fl *Flight, machineID wireids.MachineID, worktree string, closeAction assistantwire.CodeReviewCloseAction) (cleanup assistantwire.CodeReviewStartInfo, shouldClean bool) {
	if sf == nil || fl == nil || worktree == "" {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	newWorktree := fl.startInfo.Worktree == ""
	if fl.startInfo.MachineID == "" {
		fl.startInfo.MachineID = machineID
	}
	if newWorktree {
		fl.startInfo.Worktree = worktree
	}
	if fl.startInfo.CloseAction == "" {
		fl.startInfo.CloseAction = closeAction
	}
	if !fl.doneOnce {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(fl.startInfo) {
		fl.cleanupInFlight = 1
		fl.cleanupFailed = false
		return fl.startInfo, true
	}
	if newWorktree {
		delta := assistantwire.CodeReviewStartInfo{
			MachineID:   cmp.Or(machineID, fl.startInfo.MachineID),
			Worktree:    worktree,
			CloseAction: cmp.Or(closeAction, fl.startInfo.CloseAction),
		}
		if fl.cleanupDone {
			fl.cleanupDone = false
			fl.cleanupInFlight = 1
			fl.cleanupFailed = false
		} else {
			fl.cleanupInFlight++
		}
		return delta, true
	}
	return assistantwire.CodeReviewStartInfo{}, false
}

// PublishStart publishes the leader's physical snapshot/reviewer session (or start failure) to all waiters.
// If start failed after creating a partial resource (e.g. snapshot created, session start failed) or if every waiter
// already cancelled while the leader was starting, PublishStart claims physical cleanup and returns shouldClean=true.
func (sf *Singleflight) PublishStart(fl *Flight, info assistantwire.CodeReviewStartInfo) (cleanup assistantwire.CodeReviewStartInfo, shouldClean bool) {
	if sf == nil || fl == nil {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	sf.initLocked()
	if fl.startedOnce {
		var delta assistantwire.CodeReviewStartInfo
		newSession := fl.startInfo.ReviewerSessionID == "" && info.ReviewerSessionID != ""
		newWorktree := fl.startInfo.Worktree == "" && info.Worktree != ""
		if fl.startInfo.MachineID == "" {
			fl.startInfo.MachineID = info.MachineID
		}
		if fl.startInfo.CloseAction == "" {
			fl.startInfo.CloseAction = info.CloseAction
		}
		if newSession {
			fl.startInfo.ReviewerSessionID = info.ReviewerSessionID
			delta.ReviewerSessionID = info.ReviewerSessionID
		}
		if newWorktree {
			fl.startInfo.Worktree = info.Worktree
			delta.Worktree = info.Worktree
		}
		if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(fl.startInfo) {
			fl.cleanupInFlight = 1
			fl.cleanupFailed = false
			return fl.startInfo, true
		}
		if newSession || newWorktree {
			delta.MachineID = cmp.Or(info.MachineID, fl.startInfo.MachineID)
			delta.CloseAction = cmp.Or(info.CloseAction, fl.startInfo.CloseAction)
			if fl.cleanupDone {
				fl.cleanupDone = false
				fl.cleanupInFlight = 1
				fl.cleanupFailed = false
			} else {
				fl.cleanupInFlight++
			}
			return delta, true
		}
		return assistantwire.CodeReviewStartInfo{}, false
	}
	info.MachineID = cmp.Or(info.MachineID, fl.startInfo.MachineID)
	info.Worktree = cmp.Or(info.Worktree, fl.startInfo.Worktree)
	info.ReviewerSessionID = cmp.Or(info.ReviewerSessionID, fl.startInfo.ReviewerSessionID)
	info.CloseAction = cmp.Or(info.CloseAction, fl.startInfo.CloseAction)
	fl.startInfo = info
	fl.startedOnce = true
	close(fl.started)
	if info.FailureText != "" {
		sf.evictLocked(fl)
		if !fl.doneOnce {
			fl.result = assistantwire.CodeReviewResult{
				FailureText: info.FailureText,
				Outcome:     cmp.Or(info.Outcome, assistantwire.AutoReviewOutcomeFailed),
			}
			fl.doneOnce = true
			close(fl.done)
		}
		if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(info) {
			fl.cleanupInFlight = 1
			fl.cleanupFailed = false
			return info, true
		}
		return assistantwire.CodeReviewStartInfo{}, false
	}
	if info.ReviewerSessionID != "" {
		revKey := [2]string{string(info.MachineID), string(info.ReviewerSessionID)}
		sf.byReviewer[revKey] = fl
	}
	if len(fl.waiters) == 0 {
		sf.evictLocked(fl)
		if !fl.doneOnce {
			fl.result = assistantwire.CodeReviewResult{
				Cancelled: "cancelled",
				Outcome:   assistantwire.AutoReviewOutcomeCancelled,
			}
			fl.doneOnce = true
			close(fl.done)
		}
		if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(info) {
			fl.cleanupInFlight = 1
			fl.cleanupFailed = false
			return info, true
		}
	}
	return assistantwire.CodeReviewStartInfo{}, false
}

// Complete finishes fl with res, wakes every waiter listening on Done(), evicts fl from active maps (only if still
// current), and claims physical cleanup at most once across all callers.
func (sf *Singleflight) Complete(fl *Flight, res assistantwire.CodeReviewResult) (cleanup assistantwire.CodeReviewStartInfo, shouldClean bool) {
	if sf == nil || fl == nil {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	return sf.completeLocked(fl, res)
}

func (sf *Singleflight) completeLocked(fl *Flight, res assistantwire.CodeReviewResult) (assistantwire.CodeReviewStartInfo, bool) {
	sf.initLocked()
	sf.evictLocked(fl)
	if !fl.startedOnce {
		fl.startInfo.FailureText = cmp.Or(res.FailureText, res.Cancelled, "review ended before start")
		fl.startInfo.Outcome = cmp.Or(res.Outcome, assistantwire.AutoReviewOutcomeFailed)
		fl.startedOnce = true
		close(fl.started)
	}
	if !fl.doneOnce {
		fl.result = res
		fl.doneOnce = true
		close(fl.done)
	}
	if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(fl.startInfo) {
		fl.cleanupInFlight = 1
		fl.cleanupFailed = false
		return fl.startInfo, true
	}
	return assistantwire.CodeReviewStartInfo{}, false
}

// CompleteByReviewer locates the active flight running reviewer session (machineID, sessionID) and completes it.
func (sf *Singleflight) CompleteByReviewer(machineID, sessionID string, res assistantwire.CodeReviewResult) (cleanup assistantwire.CodeReviewStartInfo, shouldClean bool, found bool) {
	if sf == nil || sessionID == "" {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	sf.initLocked()
	fl := sf.byReviewer[[2]string{machineID, sessionID}]
	if fl == nil {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	info, clean := sf.completeLocked(fl, res)
	return info, clean, true
}

// ReleaseWaiter detaches one waiter from fl. While any other waiter remains active, ReleaseWaiter NEVER claims
// cleanup or stops the shared reviewer. When the last waiter leaves an already-started flight, ReleaseWaiter evicts
// fl and claims cleanup exactly once (handing cleanup safely from a cancelled leader to the final departing waiter).
func (sf *Singleflight) ReleaseWaiter(fl *Flight, waiterID uint64) (cleanup assistantwire.CodeReviewStartInfo, shouldClean bool) {
	if sf == nil || fl == nil {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	sf.initLocked()
	delete(fl.waiters, waiterID)
	if len(fl.waiters) > 0 {
		return assistantwire.CodeReviewStartInfo{}, false
	}
	sf.evictLocked(fl)
	if !fl.startedOnce {
		// Leader is still executing start; PublishStart will observe len(fl.waiters)==0 and claim cleanup once ready.
		return assistantwire.CodeReviewStartInfo{}, false
	}
	if !fl.doneOnce {
		fl.result = assistantwire.CodeReviewResult{
			Cancelled: "cancelled",
			Outcome:   assistantwire.AutoReviewOutcomeCancelled,
		}
		fl.doneOnce = true
		close(fl.done)
	}
	if fl.cleanupInFlight == 0 && !fl.cleanupDone && hasPhysicalResources(fl.startInfo) {
		fl.cleanupInFlight = 1
		fl.cleanupFailed = false
		return fl.startInfo, true
	}
	return assistantwire.CodeReviewStartInfo{}, false
}

// MarkCleanupResult records whether a claimed physical cleanup succeeded. Any failure across concurrent
// primary/delta cleanups keeps cleanupDone false once all in-flight cleanups drain so the next tick retries full cleanup.
func (sf *Singleflight) MarkCleanupResult(fl *Flight, ok bool) {
	if sf == nil || fl == nil {
		return
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	if fl.cleanupInFlight == 0 {
		return
	}
	if !ok {
		fl.cleanupFailed = true
	}
	fl.cleanupInFlight--
	if fl.cleanupInFlight == 0 {
		if fl.cleanupFailed {
			fl.cleanupFailed = false
		} else {
			fl.cleanupDone = true
		}
	}
}

// ClaimCleanup attempts to claim physical cleanup for an ended flight (for example on a retry tick after a transient
// stop/remove error). Returns alreadyDone=true when another waiter already finished cleaning this flight's resources,
// and shouldClean=false, alreadyDone=false when another waiter is still active or cleanup is currently in flight.
func (sf *Singleflight) ClaimCleanup(fl *Flight) (info assistantwire.CodeReviewStartInfo, shouldClean bool, alreadyDone bool) {
	if sf == nil || fl == nil {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	if fl.cleanupDone {
		return assistantwire.CodeReviewStartInfo{}, false, true
	}
	if !fl.startedOnce {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	if !fl.doneOnce && len(fl.waiters) > 0 {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	if !hasPhysicalResources(fl.startInfo) {
		fl.cleanupDone = true
		return assistantwire.CodeReviewStartInfo{}, false, true
	}
	if fl.cleanupInFlight > 0 {
		return assistantwire.CodeReviewStartInfo{}, false, false
	}
	fl.cleanupInFlight = 1
	fl.cleanupFailed = false
	return fl.startInfo, true, false
}

// ByReviewer returns the active flight currently owned by reviewer session (machineID, sessionID), or nil.
func (sf *Singleflight) ByReviewer(machineID, sessionID string) *Flight {
	if sf == nil || sessionID == "" {
		return nil
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	if sf.byReviewer == nil {
		return nil
	}
	return sf.byReviewer[[2]string{machineID, sessionID}]
}

// HasActiveWaiters reports whether any active flight with live waiters currently uses (machineID, sessionID) or
// (machineID, worktree), preventing premature teardown while another follower still relies on those resources.
func (sf *Singleflight) HasActiveWaiters(machineID, sessionID, worktree string) bool {
	if sf == nil || (sessionID == "" && worktree == "") {
		return false
	}
	sf.mu.Lock()
	defer sf.mu.Unlock()
	for _, fl := range sf.flights {
		if len(fl.waiters) == 0 || fl.doneOnce || string(fl.startInfo.MachineID) != machineID {
			continue
		}
		if sessionID != "" && string(fl.startInfo.ReviewerSessionID) == sessionID {
			return true
		}
		if worktree != "" && fl.startInfo.Worktree == worktree {
			return true
		}
	}
	if sessionID != "" {
		if fl := sf.byReviewer[[2]string{machineID, sessionID}]; fl != nil && len(fl.waiters) > 0 && !fl.doneOnce {
			return true
		}
	}
	return false
}
