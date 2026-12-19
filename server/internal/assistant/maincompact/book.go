package maincompact

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Host is the minimal surface Book.TryCompact needs from the Assistant service.
type Host interface {
	ReadSession(ctx context.Context, ref Ref) (proto.Session, bool)
	SessionIdle(ref Ref, sess proto.Session, policy Policy, ignoreQueuedRelays bool) bool
	ProbeItems(ctx context.Context, ref Ref, limit int) ([]proto.Item, error)
	Compact(ctx context.Context, ref Ref) error
	Logf(format string, args ...any)
}

// StateSnapshot exposes read-only watermark fields of one tracked session (used by tests).
type StateSnapshot struct {
	baselineSeq          int64
	baselineOutputTokens int
	lastTokens           int
	peakTokens           int
	lastTokenChangeRev   int64
}

func (s StateSnapshot) BaselineSeq() int64        { return s.baselineSeq }
func (s StateSnapshot) BaselineOutputTokens() int { return s.baselineOutputTokens }
func (s StateSnapshot) LastTokens() int           { return s.lastTokens }
func (s StateSnapshot) PeakTokens() int           { return s.peakTokens }
func (s StateSnapshot) LastTokenChangeRev() int64 { return s.lastTokenChangeRev }

// maxTrackedSessions bounds the per-session watermark map now that the book tracks the main
// conversation and every current direction lead (not main alone). A switch of the main chat or
// leaders over time must not grow the map without limit; in-flight sessions are never evicted.
const maxTrackedSessions = 128

// Book tracks per-session watermarks, in-flight compaction state, cooldowns, and timing guards
// for automatic compaction of the main conversation and the direction lead conversations. Its
// zero value is ready to use.
type Book struct {
	mu        sync.Mutex
	bySession map[Ref]*state

	// Optional overrides for unit tests; zero values use defaults in policy.go.
	now             func() time.Time
	afterFunc       func(time.Duration, func()) *time.Timer
	cooldown        time.Duration
	failureCooldown time.Duration
	busyCooldown    time.Duration
	pendingTimeout  time.Duration
	inputQuiet      time.Duration
	delayedWindow   time.Duration
	callTimeout     time.Duration
	turnEndDelay    time.Duration
	relayWait       time.Duration
}

type seqOutput struct {
	seq    int64
	output int
}

type timeOutput struct {
	at     time.Time
	output int
}

type state struct {
	// Transcript Item.Seq watermarks (strictly from session.items probes; never mixed with Session.Rev).
	baselineSeq        int64
	baselineKnown      bool
	lastProbedSeq      int64
	lastTokenChangeSeq int64
	lastAttemptSeq     int64

	// Cumulative output-token watermarks and unit-separated attribution histories.
	baselineOutputTokens int
	lastOutputTokens     int
	seqOutputHistory     []seqOutput
	timeOutputHistory    []timeOutput

	// Opaque Session.Rev watermarks (change detection and attempt deduplication only; never subtracted as steps).
	observed           bool
	lastRev            int64
	probedOnce         bool
	lastProbeRev       int64
	lastTokenChangeRev int64
	lastTokenChangeAt  time.Time

	lastTokens               int
	lastContextWindow        int
	peakTokens               int
	tokensValidSinceBaseline bool
	seenCompactionAt         time.Time
	auditSince               time.Time
	auditPending             bool

	sawWork              bool
	pendingDelayedCheck  bool
	delayedScheduled     bool
	lastTurnEndAt        time.Time
	lastInputAt          time.Time
	inputPending         bool
	sawWorkingSinceInput bool

	inFlight          bool
	startedAt         time.Time
	cooldownUntil     time.Time
	hasAttempted      bool
	lastAttemptRev    int64
	lastAttemptTokens int
	unsupported       bool
}

// SetNow overrides the clock (used by tests).
func (b *Book) SetNow(fn func() time.Time) {
	b.mu.Lock()
	b.now = fn
	b.mu.Unlock()
}

// Now returns the current time from the configured clock or time.Now().
func (b *Book) Now() time.Time {
	b.mu.Lock()
	fn := b.now
	b.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

// SetAfterFunc overrides the timer constructor used by Schedule (used by tests).
func (b *Book) SetAfterFunc(fn func(time.Duration, func()) *time.Timer) {
	b.mu.Lock()
	b.afterFunc = fn
	b.mu.Unlock()
}

// SetTurnEndDelay overrides the opt-in turn-end settle cap (used by tests).
func (b *Book) SetTurnEndDelay(d time.Duration) {
	b.mu.Lock()
	b.turnEndDelay = d
	b.mu.Unlock()
}

// SetRelayWait overrides the pre-relay fallback retry delay (used by tests).
func (b *Book) SetRelayWait(d time.Duration) {
	b.mu.Lock()
	b.relayWait = d
	b.mu.Unlock()
}

// RelayWait returns the fallback retry delay used while holding a preemptible relay behind compaction.
func (b *Book) RelayWait() time.Duration {
	b.mu.Lock()
	d := b.relayWaitPeriodLocked()
	b.mu.Unlock()
	return d
}

// StateSnapshot returns a copy of ref's tracked watermarks, if present.
func (b *Book) StateSnapshot(ref Ref) (StateSnapshot, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.bySession[ref]
	if st == nil {
		return StateSnapshot{}, false
	}
	return StateSnapshot{
		baselineSeq:          st.baselineSeq,
		baselineOutputTokens: st.baselineOutputTokens,
		lastTokens:           st.lastTokens,
		peakTokens:           st.peakTokens,
		lastTokenChangeRev:   st.lastTokenChangeRev,
	}, true
}

func (b *Book) clockLocked() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *Book) cooldownPeriodLocked() time.Duration {
	if b.cooldown > 0 {
		return b.cooldown
	}
	return DefaultCooldown
}

func (b *Book) failureCooldownPeriodLocked() time.Duration {
	if b.failureCooldown > 0 {
		return b.failureCooldown
	}
	return DefaultFailureCooldown
}

func (b *Book) busyCooldownPeriodLocked() time.Duration {
	if b.busyCooldown > 0 {
		return b.busyCooldown
	}
	return DefaultBusyCooldown
}

func (b *Book) pendingTimeoutPeriodLocked() time.Duration {
	if b.pendingTimeout > 0 {
		return b.pendingTimeout
	}
	return DefaultPendingTimeout
}

func (b *Book) inputQuietPeriodLocked() time.Duration {
	if b.inputQuiet > 0 {
		return b.inputQuiet
	}
	return DefaultInputQuiet
}

func (b *Book) delayedWindowPeriodLocked() time.Duration {
	if b.delayedWindow > 0 {
		return b.delayedWindow
	}
	return DefaultDelayedWindow
}

func (b *Book) callTimeoutPeriodLocked() time.Duration {
	if b.callTimeout > 0 {
		return b.callTimeout
	}
	return DefaultCallTimeout
}

func (b *Book) turnEndDelayPeriodLocked() time.Duration {
	if b.turnEndDelay > 0 {
		return b.turnEndDelay
	}
	return DefaultTurnEndDelay
}

func (b *Book) relayWaitPeriodLocked() time.Duration {
	if b.relayWait > 0 {
		return b.relayWait
	}
	return DefaultRelayWait
}

func (b *Book) stateLocked(ref Ref) *state {
	if b.bySession == nil {
		b.bySession = map[Ref]*state{}
	}
	st := b.bySession[ref]
	if st == nil {
		st = &state{}
		b.bySession[ref] = st
		b.evictIdleLocked(ref)
	}
	return st
}

// evictIdleLocked drops finished, never-in-flight entries to keep the map bounded as the set of
// main and leader conversations changes. It never evicts the ref being created or a session whose
// compaction is in flight, so a tracked completion can still clear the latch.
func (b *Book) evictIdleLocked(keep Ref) {
	if len(b.bySession) <= maxTrackedSessions {
		return
	}
	for k, st := range b.bySession {
		if k == keep || st.inFlight {
			continue
		}
		delete(b.bySession, k)
		if len(b.bySession) <= maxTrackedSessions {
			return
		}
	}
	// Every other entry is in flight: drop the oldest non-essential one anyway to stay bounded.
	for k := range b.bySession {
		if k != keep {
			delete(b.bySession, k)
			return
		}
	}
}

// NoteInput records that new input was accepted for ref so a settled idle check
// racing an in-flight user or relayed send does not interrupt it.
func (b *Book) NoteInput(ref Ref) {
	b.mu.Lock()
	st := b.stateLocked(ref)
	at := b.clockLocked()
	if at.After(st.lastInputAt) {
		st.lastInputAt = at
	}
	st.inputPending = true
	st.sawWorkingSinceInput = false
	st.pendingDelayedCheck = false
	b.mu.Unlock()
}

// NoteTurnEnded records that a main-conversation turn finished so settled and delayed-export
// idle checks know when the turn ended.
func (b *Book) NoteTurnEnded(ref Ref) {
	b.mu.Lock()
	st := b.stateLocked(ref)
	st.sawWork = true
	st.lastTurnEndAt = b.clockLocked()
	st.inputPending = false
	st.sawWorkingSinceInput = false
	st.pendingDelayedCheck = true
	b.mu.Unlock()
}

// ClearDelayedScheduled clears the delayed-export schedule latch for ref before running the settled check.
func (b *Book) ClearDelayedScheduled(ref Ref) {
	b.mu.Lock()
	if st := b.bySession[ref]; st != nil {
		st.delayedScheduled = false
	}
	b.mu.Unlock()
}

// Activity returns whether compaction is in-flight for ref and the latest tracked input and turn-end times.
func (b *Book) Activity(ref Ref) (inFlight bool, lastInput, lastTurnEnd time.Time) {
	b.mu.Lock()
	st := b.bySession[ref]
	if st != nil {
		inFlight, lastInput, lastTurnEnd = st.inFlight, st.lastInputAt, st.lastTurnEndAt
	}
	b.mu.Unlock()
	return inFlight, lastInput, lastTurnEnd
}

// InFlight reports whether automatic compaction is currently tracked in-flight for ref.
func (b *Book) InFlight(ref Ref) bool {
	if ref.machine == "" || ref.session == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.bySession[ref]
	if st == nil || !st.inFlight {
		return false
	}
	if !st.startedAt.IsZero() && b.clockLocked().Sub(st.startedAt) >= b.pendingTimeoutPeriodLocked() {
		st.inFlight = false
		st.startedAt = time.Time{}
		return false
	}
	return true
}

// Schedule runs fn after settleDelay, capping the wait at turnEndDelay when turnEnd is enabled.
func (b *Book) Schedule(settleDelay time.Duration, turnEnd bool, fn func()) {
	b.mu.Lock()
	delay := settleDelay
	if turnEnd {
		if short := b.turnEndDelayPeriodLocked(); short < delay {
			delay = short
		}
	}
	after := b.afterFunc
	b.mu.Unlock()
	if after == nil {
		after = time.AfterFunc
	}
	after(delay, fn)
}

// ObserveSessions updates tracked watermarks for ref from a machine's session list and reports
// whether an in-flight compaction just finished and whether a delayed-export check should be scheduled.
func (b *Book) ObserveSessions(ref Ref, list []proto.Session) (compactionFinished, scheduleDelayed bool) {
	var row proto.Session
	found := false
	for i := range list {
		if list[i].SessionID == ref.session {
			row, found = list[i], true
			break
		}
	}
	if !found {
		return false, false
	}
	b.mu.Lock()
	now := b.clockLocked()
	st := b.stateLocked(ref)
	wasInFlight := st.inFlight
	prevTokens, prevRev, prevOutput := st.lastTokens, st.lastRev, st.lastOutputTokens
	b.observeLocked(st, row, now)
	compactionFinished = wasInFlight && !st.inFlight
	if !st.lastTurnEndAt.IsZero() && now.Sub(st.lastTurnEndAt) > b.delayedWindowPeriodLocked() {
		st.pendingDelayedCheck = false
	}
	grew := int(row.ContextTokens) > prevTokens || row.Rev > prevRev || int(row.OutputTokensValue()) > prevOutput
	scheduleDelayed = grew &&
		st.pendingDelayedCheck &&
		!st.delayedScheduled &&
		!st.inFlight &&
		!st.unsupported &&
		!st.lastTurnEndAt.IsZero() &&
		now.Sub(st.lastTurnEndAt) <= b.delayedWindowPeriodLocked() &&
		(row.Status == proto.StatusIdle || row.Status == proto.StatusDone) &&
		!row.Starting
	if scheduleDelayed {
		st.delayedScheduled = true
	}
	b.mu.Unlock()
	return compactionFinished, scheduleDelayed
}

// TryCompact evaluates whether ref exceeds compaction thresholds and, if idle and eligible, silently triggers
// assistant.compact through host. It returns whether callers should hold preemptible relays while compaction runs
// and whether the manager tracks that compaction in-flight.
func (b *Book) TryCompact(ctx context.Context, host Host, ref Ref, policy Policy, ignoreQueuedRelays bool) (hold, tracked bool) {
	if !policy.enabled || ref.machine == "" || ref.session == "" {
		return false, false
	}
	sess, ok := host.ReadSession(ctx, ref)
	if !ok {
		return false, false
	}

	b.mu.Lock()
	now := b.clockLocked()
	st := b.stateLocked(ref)
	b.observeLocked(st, sess, now)
	if st.inFlight {
		b.mu.Unlock()
		return true, true
	}
	if sess.Compaction != nil && sess.Compaction.State == proto.CompactionRunning {
		b.mu.Unlock()
		return true, false
	}
	b.mu.Unlock()

	if !host.SessionIdle(ref, sess, policy, ignoreQueuedRelays) {
		return false, false
	}

	b.mu.Lock()
	now = b.clockLocked()
	st = b.stateLocked(ref)
	b.observeLocked(st, sess, now)
	if st.inFlight {
		b.mu.Unlock()
		return true, true
	}
	if !b.canAttemptLocked(st, sess, now) {
		b.mu.Unlock()
		return false, false
	}

	reason, needProbe, tokensStale := evaluateLoad(policy, st, sess)
	threshold := policy.TokenThreshold(effectiveContextWindow(st, sess))
	deltaOutput := max(int(sess.OutputTokensValue())-st.baselineOutputTokens, 0)
	b.mu.Unlock()
	if reason == "" && !needProbe && !tokensStale && sess.ContextTokens > 0 && int(sess.ContextTokens) < threshold {
		host.Logf("assistant %s %s: automatic idle compaction skipped (context %d/%d tokens below threshold %d; incremental output %d tokens; output fallback suppressed)", policy.LogTag(), shortID(ref.session), sess.ContextTokens, sess.ContextWindow, threshold, deltaOutput)
	}

	if reason == "" && needProbe {
		pageItems, probeErr := host.ProbeItems(ctx, ref, ItemsLimit)
		b.mu.Lock()
		now = b.clockLocked()
		st = b.stateLocked(ref)
		window := effectiveContextWindow(st, sess)
		plausible := int(sess.ContextTokens) > 0 && PlausibleContext(int(sess.ContextTokens), window)
		effectiveFloor := st.baselineSeq
		if tokensStale && st.lastTokenChangeSeq > effectiveFloor {
			effectiveFloor = st.lastTokenChangeSeq
		}
		var m postCompactMetrics
		if probeErr == nil {
			st.probedOnce = true
			st.lastProbeRev = sess.Rev
			if len(pageItems) > 0 {
				if tokensStale && st.lastTokenChangeSeq == 0 && !st.lastTokenChangeAt.IsZero() {
					if inferred := lastSeqAtOrBefore(pageItems, st.lastTokenChangeAt); inferred > 0 {
						st.lastTokenChangeSeq = inferred
						if inferred > effectiveFloor {
							effectiveFloor = inferred
						}
					}
				}
				m = measurePostCompactItems(pageItems, effectiveFloor)
				if m.maxSeq > st.lastProbedSeq {
					st.lastProbedSeq = m.maxSeq
				}
				if m.compactSeq > st.baselineSeq {
					st.baselineSeq = m.compactSeq
					st.baselineKnown = true
					if st.baselineSeq > effectiveFloor {
						effectiveFloor = st.baselineSeq
					}
					switch {
					case m.steps == 0:
						if int(sess.OutputTokensValue()) > 0 {
							st.baselineOutputTokens = int(sess.OutputTokensValue())
						}
					case m.outputTokens > 0:
						// Reconstruct cumulative output at the compaction boundary instead of folding post-boundary output into baseline.
						if int(sess.OutputTokensValue()) > 0 {
							st.baselineOutputTokens = max(int(sess.OutputTokensValue())-int(m.outputTokens), 0)
						}
					case m.hasItemUsage:
						if int(sess.OutputTokensValue()) > 0 {
							st.baselineOutputTokens = int(sess.OutputTokensValue())
						}
					default:
						// Items omit per-item usage: advance baseline only to output observed at or before the boundary
						// using strictly matching Item.Seq or timestamp histories.
						if preOut, ok := st.outputAtOrBefore(m.compactSeq, m.compactTS); ok && preOut > st.baselineOutputTokens {
							st.baselineOutputTokens = preOut
						}
					}
					if !plausible && !st.tokenChangedAfterBoundaryLocked(m.compactSeq, m.compactTS) {
						st.lastTokens = 0
						st.peakTokens = 0
						st.tokensValidSinceBaseline = false
						st.lastTokenChangeRev = 0
						st.lastTokenChangeSeq = m.compactSeq
						st.lastTokenChangeAt = time.Time{}
					}
					if st.hasAttempted && (st.lastAttemptSeq == 0 || m.compactSeq > st.lastAttemptSeq) {
						st.hasAttempted = false
						st.lastAttemptRev = 0
						st.lastAttemptSeq = 0
						st.lastAttemptTokens = 0
					}
				}
				if m.maxSeq > 0 {
					st.recordSeqOutputSample(m.maxSeq, int(sess.OutputTokensValue()))
				}
			}
		}
		deltaOutput := max(int(sess.OutputTokensValue())-st.baselineOutputTokens, 0)
		if int(m.outputTokens) > deltaOutput {
			deltaOutput = int(m.outputTokens)
		}
		if !plausible && probeErr == nil && st.tokensValidSinceBaseline && st.lastTokens > 0 {
			if threshold := policy.TokenThreshold(window); threshold > 0 && st.lastTokens >= threshold {
				reason = fmt.Sprintf("context %d/%d tokens (threshold %d)", st.lastTokens, window, threshold)
			}
		}
		if reason == "" {
			switch {
			case m.bytes >= FallbackBytes:
				reason = fmt.Sprintf("incremental volume %d bytes since seq %d", m.bytes, effectiveFloor)
			case m.steps >= FallbackSteps:
				reason = fmt.Sprintf("incremental steps %d since seq %d", m.steps, effectiveFloor)
			case deltaOutput >= FallbackOutputTokens:
				reason = fmt.Sprintf("incremental output %d tokens", deltaOutput)
			}
		}
		b.mu.Unlock()
	}
	if reason == "" {
		return false, false
	}

	// Re-read the session after any probe to ensure nothing started running in the meantime.
	if needProbe {
		sess, ok = host.ReadSession(ctx, ref)
		if !ok {
			return false, false
		}
		if sess.Compaction != nil && sess.Compaction.State == proto.CompactionRunning {
			b.mu.Lock()
			st = b.stateLocked(ref)
			b.observeLocked(st, sess, b.clockLocked())
			inFlight := st.inFlight
			b.mu.Unlock()
			return true, inFlight
		}
		if !host.SessionIdle(ref, sess, policy, ignoreQueuedRelays) {
			return false, false
		}
	}

	b.mu.Lock()
	now = b.clockLocked()
	st = b.stateLocked(ref)
	b.observeLocked(st, sess, now)
	if st.inFlight {
		b.mu.Unlock()
		return true, true
	}
	if !b.canAttemptLocked(st, sess, now) {
		b.mu.Unlock()
		return false, false
	}
	if needProbe {
		currentReason, _, currentStale := evaluateLoad(policy, st, sess)
		if currentReason == "" && !currentStale && sess.ContextTokens > 0 &&
			PlausibleContext(int(sess.ContextTokens), effectiveContextWindow(st, sess)) {
			b.mu.Unlock()
			return false, false
		}
	}
	st.inFlight = true
	st.startedAt = now
	st.pendingDelayedCheck = false
	st.hasAttempted = true
	st.lastAttemptRev = sess.Rev
	st.lastAttemptSeq = st.lastProbedSeq
	st.lastAttemptTokens = effectiveContextTokens(st, sess)
	callTimeout := b.callTimeoutPeriodLocked()
	b.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	err := host.Compact(cctx, ref)
	cancel()

	b.mu.Lock()
	doneAt := b.clockLocked()
	st = b.stateLocked(ref)
	if err == nil {
		// Stay inFlight until SessionsChanged reports CompactionDone/Failed (bounded by pendingTimeout),
		// and enforce the minimum cooldown immediately so a fast completion cannot re-trigger at once.
		if until := doneAt.Add(b.cooldownPeriodLocked()); until.After(st.cooldownUntil) {
			st.cooldownUntil = until
		}
		stillRunning := st.inFlight
		b.mu.Unlock()
		host.Logf("assistant %s %s: automatic idle compaction started (%s)", policy.LogTag(), shortID(ref.session), reason)
		if !stillRunning {
			return false, false
		}
		return true, true
	}
	st.inFlight = false
	st.startedAt = time.Time{}
	code := RPCErrorCode(err)
	switch {
	case IsUnsupported(err, code):
		st.unsupported = true
	case code == "busy" || code == "compacting":
		st.cooldownUntil = doneAt.Add(b.busyCooldownPeriodLocked())
		// Allow the next turn end to retry once the active turn or compaction finishes.
		st.hasAttempted = false
		st.lastAttemptRev, st.lastAttemptSeq, st.lastAttemptTokens = 0, 0, 0
	default:
		st.cooldownUntil = doneAt.Add(b.failureCooldownPeriodLocked())
	}
	b.mu.Unlock()
	host.Logf("assistant %s %s: automatic idle compaction skipped: %v", policy.LogTag(), shortID(ref.session), err)
	if code == "compacting" {
		return true, false
	}
	return false, false
}

func sessionSampleTime(row proto.Session, now time.Time) time.Time {
	if !row.UpdatedAt.IsZero() {
		return row.UpdatedAt
	}
	return now
}

func (b *Book) observeLocked(st *state, row proto.Session, now time.Time) {
	sampleAt := sessionSampleTime(row, now)
	tokenSampleAt := row.ContextSampleTime()
	if tokenSampleAt.IsZero() {
		tokenSampleAt = sampleAt
	}
	if !st.baselineKnown && !st.observed {
		// Initialize output-token baseline on first observation so a hub restart mid-session
		// does not treat historical cumulative output tokens as fresh post-compaction growth.
		st.baselineOutputTokens = int(row.OutputTokensValue())
	}
	wasObserved, wasInFlightForAudit := st.observed, st.inFlight
	st.observed = true
	if row.Status == proto.StatusWorking {
		st.sawWork = true
		st.sawWorkingSinceInput = true
		st.pendingDelayedCheck = false
	} else if st.sawWorkingSinceInput && (row.Status == proto.StatusIdle || row.Status == proto.StatusDone) && !row.Starting {
		st.sawWorkingSinceInput = false
		st.inputPending = false
	}
	if st.inFlight && !st.startedAt.IsZero() && now.Sub(st.startedAt) >= b.pendingTimeoutPeriodLocked() {
		st.inFlight = false
		st.startedAt = time.Time{}
	}
	if c := row.Compaction; c != nil && !c.StartedAt.IsZero() {
		switch c.State {
		case proto.CompactionRunning:
			st.inFlight = true
			if st.startedAt.IsZero() {
				st.startedAt = c.StartedAt
			}
		case proto.CompactionDone:
			if !c.StartedAt.Equal(st.seenCompactionAt) {
				st.seenCompactionAt = c.StartedAt
				st.inFlight = false
				st.startedAt = time.Time{}
				if wasObserved || wasInFlightForAudit {
					st.auditSince, st.auditPending = c.StartedAt, true
				}
				b.resetCompactionBaselineLocked(st, row, now, true)
			}
		case proto.CompactionFailed:
			if !c.StartedAt.Equal(st.seenCompactionAt) {
				st.seenCompactionAt = c.StartedAt
				st.inFlight = false
				st.startedAt = time.Time{}
				if until := now.Add(b.failureCooldownPeriodLocked()); until.After(st.cooldownUntil) {
					st.cooldownUntil = until
				}
			}
		}
	}
	if row.ContextWindow > 0 {
		st.lastContextWindow = int(row.ContextWindow)
	}
	tokens := int(row.ContextTokens)
	plausible := tokens > 0 && PlausibleContext(tokens, effectiveContextWindow(st, row))
	if plausible {
		if st.peakTokens > 0 && tokens < st.peakTokens/2 && row.Status != proto.StatusWorking {
			// Context shrank by over half outside an active turn: native or manual compaction occurred.
			if !st.lastTokenChangeAt.IsZero() && (row.Compaction == nil || row.Compaction.State != proto.CompactionFailed) {
				st.auditPending, st.auditSince = true, st.lastTokenChangeAt
			}
			b.resetCompactionBaselineLocked(st, row, now, false)
		} else if tokens > st.peakTokens {
			st.peakTokens = tokens
		}
		if tokens != st.lastTokens || !st.tokensValidSinceBaseline || tokenSampleAt.After(st.lastTokenChangeAt) && !row.ContextSampleTime().IsZero() {
			st.lastTokens = tokens
			st.tokensValidSinceBaseline = true
			st.lastTokenChangeRev = row.Rev
			st.lastTokenChangeAt = tokenSampleAt
			st.lastTokenChangeSeq = 0
		}
	}
	if row.Rev > st.lastRev {
		st.lastRev = row.Rev
	}
	if int(row.OutputTokensValue()) > st.lastOutputTokens {
		st.lastOutputTokens = int(row.OutputTokensValue())
	}
	st.recordTimeOutputSample(sampleAt, int(row.OutputTokensValue()))
}

func (st *state) recordSeqOutputSample(seq int64, output int) {
	if seq <= 0 || (output <= 0 && len(st.seqOutputHistory) > 0) {
		return
	}
	for len(st.seqOutputHistory) > 0 && st.seqOutputHistory[len(st.seqOutputHistory)-1].seq > seq {
		st.seqOutputHistory = st.seqOutputHistory[:len(st.seqOutputHistory)-1]
	}
	if n := len(st.seqOutputHistory); n > 0 && st.seqOutputHistory[n-1].seq == seq {
		if output > st.seqOutputHistory[n-1].output {
			st.seqOutputHistory[n-1].output = output
		}
		return
	}
	st.seqOutputHistory = append(st.seqOutputHistory, seqOutput{seq: seq, output: output})
	if len(st.seqOutputHistory) > OutputHistoryMax {
		copy(st.seqOutputHistory, st.seqOutputHistory[len(st.seqOutputHistory)-OutputHistoryMax:])
		st.seqOutputHistory = st.seqOutputHistory[:OutputHistoryMax]
	}
}

func (st *state) recordTimeOutputSample(at time.Time, output int) {
	if at.IsZero() || (output <= 0 && len(st.timeOutputHistory) > 0) {
		return
	}
	for len(st.timeOutputHistory) > 0 && st.timeOutputHistory[len(st.timeOutputHistory)-1].at.After(at) {
		st.timeOutputHistory = st.timeOutputHistory[:len(st.timeOutputHistory)-1]
	}
	if n := len(st.timeOutputHistory); n > 0 && st.timeOutputHistory[n-1].at.Equal(at) {
		if output > st.timeOutputHistory[n-1].output {
			st.timeOutputHistory[n-1].output = output
		}
		return
	}
	st.timeOutputHistory = append(st.timeOutputHistory, timeOutput{at: at, output: output})
	if len(st.timeOutputHistory) > OutputHistoryMax {
		copy(st.timeOutputHistory, st.timeOutputHistory[len(st.timeOutputHistory)-OutputHistoryMax:])
		st.timeOutputHistory = st.timeOutputHistory[:OutputHistoryMax]
	}
}

func (st *state) outputAtOrBefore(seq int64, at time.Time) (int, bool) {
	if seq > 0 {
		for i := len(st.seqOutputHistory) - 1; i >= 0; i-- {
			if st.seqOutputHistory[i].seq <= seq {
				return st.seqOutputHistory[i].output, true
			}
		}
	}
	if !at.IsZero() {
		for i := len(st.timeOutputHistory) - 1; i >= 0; i-- {
			if !st.timeOutputHistory[i].at.After(at) {
				return st.timeOutputHistory[i].output, true
			}
		}
	}
	return 0, false
}

func (st *state) tokenChangedAfterBoundaryLocked(compactSeq int64, compactTS time.Time) bool {
	if st.lastTokenChangeSeq > 0 && st.lastTokenChangeSeq > compactSeq {
		return true
	}
	if !st.lastTokenChangeAt.IsZero() && !compactTS.IsZero() && st.lastTokenChangeAt.After(compactTS) {
		return true
	}
	return false
}

func (b *Book) resetCompactionBaselineLocked(st *state, row proto.Session, now time.Time, setCooldown bool) {
	sampleAt := sessionSampleTime(row, now)
	tokenSampleAt := row.ContextSampleTime()
	if tokenSampleAt.IsZero() {
		tokenSampleAt = sampleAt
	}
	tokens := int(row.ContextTokens)
	if !PlausibleContext(tokens, effectiveContextWindow(st, row)) {
		tokens = 0
	}
	st.baselineSeq = st.lastProbedSeq
	st.baselineOutputTokens = int(row.OutputTokensValue())
	st.baselineKnown = true
	st.peakTokens = tokens
	st.lastTokens = tokens
	st.tokensValidSinceBaseline = tokens > 0
	if tokens > 0 {
		st.lastTokenChangeRev = row.Rev
		st.lastTokenChangeAt = tokenSampleAt
		st.lastTokenChangeSeq = st.lastProbedSeq
	} else {
		st.lastTokenChangeRev = 0
		st.lastTokenChangeAt = time.Time{}
		st.lastTokenChangeSeq = st.lastProbedSeq
	}
	st.lastRev = row.Rev
	st.probedOnce = false
	st.lastProbeRev = 0
	st.pendingDelayedCheck = false
	st.hasAttempted = false
	st.lastAttemptRev = 0
	st.lastAttemptSeq = 0
	st.lastAttemptTokens = 0
	if st.lastProbedSeq > 0 {
		st.seqOutputHistory = []seqOutput{{seq: st.lastProbedSeq, output: int(row.OutputTokensValue())}}
	} else {
		st.seqOutputHistory = nil
	}
	if !sampleAt.IsZero() {
		st.timeOutputHistory = []timeOutput{{at: sampleAt, output: int(row.OutputTokensValue())}}
	} else {
		st.timeOutputHistory = nil
	}
	if setCooldown {
		if until := now.Add(b.cooldownPeriodLocked()); until.After(st.cooldownUntil) {
			st.cooldownUntil = until
		}
	}
}

func (b *Book) canAttemptLocked(st *state, sess proto.Session, now time.Time) bool {
	if st.unsupported || st.inFlight {
		return false
	}
	if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
		return false
	}
	// Protect against racing an input accepted after the turn ended (or when no turn end was observed yet).
	if st.inputPending && !st.lastInputAt.IsZero() && now.Sub(st.lastInputAt) < b.inputQuietPeriodLocked() {
		return false
	}
	// Do not re-attempt on the exact same session watermark after a previous attempt.
	if st.hasAttempted && st.lastAttemptRev == sess.Rev && st.lastAttemptTokens == effectiveContextTokens(st, sess) {
		return false
	}
	return true
}

func effectiveContextWindow(st *state, sess proto.Session) int {
	if sess.ContextWindow > 0 {
		return int(sess.ContextWindow)
	}
	return st.lastContextWindow
}

func effectiveContextTokens(st *state, sess proto.Session) int {
	tokens := int(sess.ContextTokens)
	if tokens > 0 && PlausibleContext(tokens, effectiveContextWindow(st, sess)) {
		return tokens
	}
	return st.lastTokens
}

func evaluateLoad(policy Policy, st *state, sess proto.Session) (reason string, needProbe bool, tokensStale bool) {
	window := effectiveContextWindow(st, sess)
	tokens := int(sess.ContextTokens)
	plausible := tokens > 0 && PlausibleContext(tokens, window)
	sampleAt := sess.ContextSampleTime()
	tokensStale = plausible && !sampleAt.IsZero() &&
		(sampleAt.Before(st.lastInputAt) || sampleAt.Before(st.seenCompactionAt))
	if plausible && !tokensStale {
		if threshold := policy.TokenThreshold(window); threshold > 0 && tokens >= threshold {
			return fmt.Sprintf("context %d/%d tokens (threshold %d)", tokens, window, threshold), false, false
		}
	}
	tokensUnavailable := !plausible
	// Session.Rev is an opaque revision marker (file byte size on native Claude/Codex, timestamp on Codex app-server,
	// step counter on some runtimes): use it only for change detection, never as a step count or Item.Seq floor.
	// A revision can advance for tool output, status, or repeated equal-sized requests.
	// Only explicit request sampling evidence older than accepted input or a compaction proves staleness.
	if !tokensUnavailable && !tokensStale {
		return "", false, false
	}
	if tokensUnavailable && st.tokensValidSinceBaseline && st.lastTokens > 0 {
		if threshold := policy.TokenThreshold(window); threshold > 0 && st.lastTokens >= threshold {
			return "", true, false
		}
	}
	revChanged := !st.probedOnce || sess.Rev != st.lastProbeRev
	deltaOutput := max(int(sess.OutputTokensValue())-st.baselineOutputTokens, 0)
	needProbe = revChanged || deltaOutput >= FallbackOutputTokens
	return "", needProbe, tokensStale
}

// TakeAudit consumes a successful completion independently of the in-flight
// latch, which also clears on failures and timeouts.
func (b *Book) TakeAudit(ref Ref) (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.stateLocked(ref)
	if !st.auditPending {
		return time.Time{}, false
	}
	st.auditPending = false
	return st.auditSince, true
}
