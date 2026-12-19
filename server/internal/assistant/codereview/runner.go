package codereview

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	methodGitReview        = "git.review"
	methodSessionClose     = "session.close"
	methodSessionStop      = "session.stop"
	methodSessionItems     = "session.items"
	methodWorktreeRemove   = "worktree.remove"
	methodWorktreeStatus   = "worktree.status"
	methodWorkspaceResolve = "workspace.resolve"
	methodFsTaskList       = "fs.task.list"
	methodFsList           = "fs.list"
	methodFsStat           = "fs.stat"
)

// RunnerHost is the narrow host interface codereview's runner and repo helpers need from assistant.Service.
type RunnerHost interface {
	Call(ctx context.Context, machine, method string, params, out any) error
	EndSessionCards(machine, sessionID string)
	Logf(format string, args ...any)
}

type blockedStreak struct {
	sessionID string
	since     time.Time
}

type flightBinding struct {
	flight   *Flight
	waiterID uint64
}

// Coordinator owns in-memory runtime coordination for independent code reviews across #2173 automatic review and
// #1808 explicit session review: Singleflight deduplication, incremental BudgetTracker accounting, hidden-reviewer
// blocked streaks, run-to-flight bindings, and manager-lifetime cleanup dedup. All locks inside Coordinator are leaf
// locks; callers perform RPCs and store operations outside Coordinator.
type Coordinator struct {
	mu           sync.Mutex
	flights      *Singleflight
	budgets      *BudgetTracker
	blockedSince map[string]blockedStreak
	cleaned      map[string]bool
	runFlights   map[string]flightBinding
}

// NewCoordinator constructs a ready-to-use code review runtime coordinator.
func NewCoordinator() *Coordinator {
	return &Coordinator{
		flights:      NewSingleflight(),
		budgets:      NewBudgetTracker(),
		blockedSince: map[string]blockedStreak{},
		cleaned:      map[string]bool{},
		runFlights:   map[string]flightBinding{},
	}
}

// Flights returns the cross-path Singleflight deduplicator.
func (c *Coordinator) Flights() *Singleflight { return c.flights }

// Budgets returns the incremental per-reviewer BudgetTracker.
func (c *Coordinator) Budgets() *BudgetTracker { return c.budgets }

// BindFlight associates a review run ID (#2173 auto-review ID or #1808 session review ID) with its flight and waiterID.
func (c *Coordinator) BindFlight(runID string, fl *Flight, waiterID uint64) {
	if c == nil || runID == "" || fl == nil {
		return
	}
	c.mu.Lock()
	if c.runFlights == nil {
		c.runFlights = map[string]flightBinding{}
	}
	c.runFlights[runID] = flightBinding{flight: fl, waiterID: waiterID}
	c.mu.Unlock()
}

// FlightOf returns the flight and waiterID bound to runID, if any.
func (c *Coordinator) FlightOf(runID string) (*Flight, uint64, bool) {
	if c == nil || runID == "" {
		return nil, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.runFlights[runID]
	return b.flight, b.waiterID, ok
}

// FlightResult returns the terminal result of runID's bound flight once that flight has finished.
func (c *Coordinator) FlightResult(runID string) (assistantwire.CodeReviewResult, bool) {
	fl, _, ok := c.FlightOf(runID)
	if !ok || !fl.IsDone() {
		return assistantwire.CodeReviewResult{}, false
	}
	return fl.Result(), true
}

// UnbindFlight removes and returns the flight binding for runID.
func (c *Coordinator) UnbindFlight(runID string) (*Flight, uint64, bool) {
	if c == nil || runID == "" {
		return nil, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.runFlights[runID]
	if ok {
		delete(c.runFlights, runID)
	}
	return b.flight, b.waiterID, ok
}

// NoteBlocked records or advances a continuous blocked/stalled streak for runID/sessionID and returns its elapsed duration.
func (c *Coordinator) NoteBlocked(runID, sessionID string, now time.Time) time.Duration {
	if c == nil || runID == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blockedSince == nil {
		c.blockedSince = map[string]blockedStreak{}
	}
	cur, ok := c.blockedSince[runID]
	if !ok || cur.sessionID != sessionID || now.Before(cur.since) {
		c.blockedSince[runID] = blockedStreak{sessionID: sessionID, since: now}
		return 0
	}
	return now.Sub(cur.since)
}

// ClearBlocked clears any tracked blocked streak for runID.
func (c *Coordinator) ClearBlocked(runID string) {
	if c == nil || runID == "" {
		return
	}
	c.mu.Lock()
	delete(c.blockedSince, runID)
	c.mu.Unlock()
}

// HasBlocked reports whether runID currently has a tracked blocked streak.
func (c *Coordinator) HasBlocked(runID string) bool {
	if c == nil || runID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.blockedSince[runID]
	return ok
}

// BlockedCount returns the number of runs currently tracked as blocked/stalled.
func (c *Coordinator) BlockedCount() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.blockedSince)
}

// PruneBlocked removes blocked streaks for runs not present in active.
func (c *Coordinator) PruneBlocked(active map[string]bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	for id := range c.blockedSince {
		if !active[id] {
			delete(c.blockedSince, id)
		}
	}
	c.mu.Unlock()
}

// ClearBlockedAndCheckCleaned deletes runID's blocked streak and reports whether cleanup key already finished.
func (c *Coordinator) ClearBlockedAndCheckCleaned(runID, key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.blockedSince, runID)
	return c.cleaned[key]
}

// MarkCleaned marks cleanup key as completed for this manager lifetime.
func (c *Coordinator) MarkCleaned(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if c.cleaned == nil {
		c.cleaned = map[string]bool{}
	}
	c.cleaned[key] = true
	c.mu.Unlock()
}

// IsAutoDegradedEmptyStall reports whether an AutoDegraded hidden reviewer is online in an idle/done state
// without any explicit non-permission error.
func IsAutoDegradedEmptyStall(c proto.Session) bool {
	if !c.AutoDegraded {
		return false
	}
	if c.Status != proto.StatusIdle && c.Status != proto.StatusDone {
		return false
	}
	return c.TurnError == "" && c.TurnErrorCode == "" && c.StartError == "" && c.FailureReason == ""
}

// EvalBudgetBreach evaluates hard budgets and maps any breach to an AutoReviewOutcome, supervisor message, and code.
func EvalBudgetBreach(startedAt, now time.Time, usage assistantwire.CodeReviewBudgetUsage, limits assistantwire.CodeReviewBudgetLimits) (breached bool, outcome assistantwire.AutoReviewOutcome, msg, code string) {
	breach, text := CheckBudget(startedAt, now, usage, limits)
	if breach == assistantwire.BudgetBreachNone {
		return false, "", "", ""
	}
	if breach == assistantwire.BudgetBreachDuration {
		return true, assistantwire.AutoReviewOutcomeTimedOut, text, "timeout"
	}
	return true, assistantwire.AutoReviewOutcomeBudgetExceeded, text, "budget_exceeded"
}

// ReviewChange calls git.review (branch scope, falling back to uncommitted when no default branch or merge-base exists).
func ReviewChange(ctx context.Context, host RunnerHost, machine, cwd string, timeout time.Duration) (*proto.GitReview, string, error) {
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out proto.GitReview
	call := func(scope string) error {
		out = proto.GitReview{}
		return host.Call(qctx, machine, methodGitReview, proto.GitReviewRequest{Cwd: cwd, Scope: scope}, &out)
	}
	if err := call(proto.ReviewBranch); err != nil {
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != proto.CodeNoDefaultBranch && re.Code != proto.CodeNoMergeBase {
			return nil, "", err
		}
		if err := call(proto.ReviewUncommitted); err != nil {
			return nil, "", err
		}
	}
	return &out, ScopeLine(out), nil
}

// SessionReviewAsks reads the source session's recent user asks for an explicit session review prompt.
func SessionReviewAsks(ctx context.Context, host RunnerHost, machine, sid string) string {
	var res struct {
		Items []proto.Item `json:"items"`
	}
	qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := host.Call(qctx, machine, methodSessionItems, map[string]any{"session_id": sid, "turns": AskTurns, "lazy_images": true}, &res); err != nil {
		host.Logf("session review %s/%s: user asks could not be read: %v", machine, textfmt.Short(sid), err)
		return ""
	}
	return ExtractUserAsks(res.Items)
}

// ReadReplyAndBudget fetches the reviewer's latest turn items, updates BudgetTracker, and extracts the last assistant text.
func (c *Coordinator) ReadReplyAndBudget(ctx context.Context, host RunnerHost, machine, sid string) (string, assistantwire.CodeReviewBudgetUsage, bool) {
	var res struct {
		Items []proto.Item `json:"items"`
	}
	qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := host.Call(qctx, machine, methodSessionItems, map[string]any{"session_id": sid, "turns": 1, "lazy_images": true}, &res); err != nil {
		host.Logf("review: the reviewer %s/%s could not be read: %v", machine, textfmt.Short(sid), err)
		return "", c.budgets.Usage(machine, sid), false
	}
	usage := c.budgets.Observe(machine, sid, res.Items)
	for i := len(res.Items) - 1; i >= 0; i-- {
		if it := res.Items[i]; it.Kind == proto.KindText && it.Role == "assistant" && strings.TrimSpace(it.Text) != "" {
			return strings.TrimSpace(it.Text), usage, true
		}
	}
	return "", usage, true
}

// SampleBudget incrementally polls transcript items from after_seq (including 0 on the first poll so nodes use
// forward pagination instead of tail-page truncation), following MoreAfter up to a bounded page cap.
// On transient RPC error on the first page it returns readOK=false so callers skip budget enforcement without misclassifying failure.
func (c *Coordinator) SampleBudget(ctx context.Context, host RunnerHost, machine, sid string) (assistantwire.CodeReviewBudgetUsage, bool) {
	const maxSamplePages = 4
	readAny := false
	for range maxSamplePages {
		after := c.budgets.AfterSeq(machine, sid)
		params := map[string]any{"session_id": sid, "after_seq": after, "lazy_images": true}
		var res struct {
			Items     []proto.Item `json:"items"`
			MoreAfter bool         `json:"more_after"`
		}
		qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := host.Call(qctx, machine, methodSessionItems, params, &res)
		cancel()
		if err != nil {
			return c.budgets.Usage(machine, sid), readAny
		}
		readAny = true
		usage := c.budgets.Observe(machine, sid, res.Items)
		if !res.MoreAfter || usage.LastSeq <= after {
			return usage, true
		}
	}
	return c.budgets.Usage(machine, sid), readAny
}

// CleanResources tears down one flight's shared reviewer session (honoring CloseAction) and snapshot worktree,
// then records the outcome on fl so transient failures remain retryable.
func (c *Coordinator) CleanResources(ctx context.Context, host RunnerHost, fl *Flight, info assistantwire.CodeReviewStartInfo) bool {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	machine, sid := string(info.MachineID), string(info.ReviewerSessionID)
	stopFailed := false
	if sid != "" {
		method := methodSessionClose
		if info.CloseAction == assistantwire.CodeReviewCloseSessionStop {
			method = methodSessionStop
		}
		if err := host.Call(cctx, machine, method, map[string]any{"session_id": sid}, nil); err != nil {
			host.Logf("review cleanup: %s %s: %v", method, textfmt.Short(sid), err)
			if info.CloseAction == assistantwire.CodeReviewCloseSessionStop {
				stopFailed = true
			}
		}
		host.EndSessionCards(machine, sid)
	}
	ok := !stopFailed
	if info.Worktree != "" {
		err := host.Call(cctx, machine, methodWorktreeRemove, map[string]any{"path": info.Worktree, "force": true}, nil)
		var re *rpc.Error
		if err != nil && !(errors.As(err, &re) && re.Code == "not_our_worktree") {
			host.Logf("review cleanup: remove copy: %v", err)
			ok = false
		}
	}
	if fl != nil {
		c.flights.MarkCleanupResult(fl, ok)
	}
	return ok
}

// ReleaseOrClean detaches runID's waiter from its flight and executes physical cleanup only when it was the final waiter.
func (c *Coordinator) ReleaseOrClean(ctx context.Context, host RunnerHost, runID, machine, sid, worktree string) bool {
	fl, wid, ok := c.UnbindFlight(runID)
	if !ok {
		return false
	}
	if info, clean := c.flights.ReleaseWaiter(fl, wid); clean {
		c.CleanResources(ctx, host, fl, info)
	}
	if !c.flights.HasActiveWaiters(machine, sid, worktree) {
		c.budgets.Forget(machine, sid)
	}
	return true
}

// CompleteAndClean finishes runID's bound flight (if not already done), runs physical cleanup once if claimed,
// and reports whether this call attempted physical cleanup and whether that cleanup succeeded.
func (c *Coordinator) CompleteAndClean(ctx context.Context, host RunnerHost, runID, machine, sid, worktree string, res assistantwire.CodeReviewResult) (attempted, cleaned bool) {
	if fl, _, ok := c.FlightOf(runID); ok && !fl.IsDone() {
		if info, clean := c.flights.Complete(fl, res); clean {
			attempted = true
			if c.CleanResources(ctx, host, fl, info) {
				c.UnbindFlight(runID)
				cleaned = true
			}
		}
	}
	if !c.flights.HasActiveWaiters(machine, sid, worktree) {
		c.budgets.Forget(machine, sid)
	}
	return attempted, cleaned
}

// CleanEnded cleans an ended #2173 auto-review or #1808 session review while honoring Singleflight ownership.
// Returns true once physical cleanup has completed (or was already completed by another waiter).
func (c *Coordinator) CleanEnded(ctx context.Context, host RunnerHost, runID, machine, sid, worktree string, closeAction assistantwire.CodeReviewCloseAction, dedupKey string) bool {
	if dedupKey != "" && c.ClearBlockedAndCheckCleaned(runID, dedupKey) {
		return true
	}
	if fl, _, hasFlight := c.FlightOf(runID); hasFlight {
		info, shouldClean, alreadyDone := c.flights.ClaimCleanup(fl)
		if alreadyDone {
			c.UnbindFlight(runID)
			if dedupKey != "" {
				c.MarkCleaned(dedupKey)
			}
			if !c.flights.HasActiveWaiters(machine, sid, worktree) {
				c.budgets.Forget(machine, sid)
			}
			return true
		}
		if !shouldClean {
			return false
		}
		if c.CleanResources(ctx, host, fl, info) {
			c.UnbindFlight(runID)
			if dedupKey != "" {
				c.MarkCleaned(dedupKey)
			}
			if !c.flights.HasActiveWaiters(machine, sid, worktree) {
				c.budgets.Forget(machine, sid)
			}
			return true
		}
		return false
	}
	if c.flights.HasActiveWaiters(machine, sid, worktree) {
		return false
	}
	ok := c.CleanResources(ctx, host, nil, assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID(machine),
		ReviewerSessionID: wireids.SessionID(sid),
		Worktree:          worktree,
		CloseAction:       closeAction,
	})
	if ok {
		if dedupKey != "" {
			c.MarkCleaned(dedupKey)
		}
		if !c.flights.HasActiveWaiters(machine, sid, worktree) {
			c.budgets.Forget(machine, sid)
		}
	}
	return ok
}
