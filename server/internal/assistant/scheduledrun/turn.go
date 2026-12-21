package scheduledrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulewatch"
	"github.com/nwverse/persona/server/internal/proto"
)

// Baseline is the transcript position captured before a scheduled send. Its zero value asks the watcher to take a
// baseline when it starts, as a rebuilt watch must.
type Baseline struct {
	lastItemID    string
	ok            bool
	set           bool
	turnErrorHash string
	turnErrorSet  bool
}

// NewBaseline captures the newest transcript item and a fingerprint of the session error before a send. A nil error
// means the session could not be read; a pointer to "" is distinct evidence that there was no previous error.
func NewBaseline(lastItemID string, ok bool, previousTurnError *string) Baseline {
	b := Baseline{lastItemID: lastItemID, ok: ok, set: true}
	if previousTurnError != nil {
		b.turnErrorHash, b.turnErrorSet = turnErrorFingerprint(*previousTurnError), true
	}
	return b
}

// NewConversationBaseline is the empty transcript position and empty previous error of a newly created conversation.
func NewConversationBaseline() Baseline { return NewBaseline("", true, new(string)) }

// NewRebuiltBaseline restores the durable pre-send error fingerprint without suppressing the transcript snapshot.
func NewRebuiltBaseline(previousTurnErrorHash *string) Baseline {
	b := Baseline{}
	if previousTurnErrorHash != nil {
		b.turnErrorHash, b.turnErrorSet = *previousTurnErrorHash, true
	}
	return b
}

// PreviousTurnErrorHash returns a copy suitable for the durable dispatch document, never the error text itself.
func (b Baseline) PreviousTurnErrorHash() *string {
	if !b.turnErrorSet {
		return nil
	}
	hash := b.turnErrorHash
	return &hash
}

func turnErrorFingerprint(err string) string {
	sum := sha256.Sum256([]byte(err))
	return hex.EncodeToString(sum[:])
}

// TransientWake is the durable wake evidence that can keep a scheduled turn watching through transient recovery.
type TransientWake struct {
	at        *time.Time
	on        string
	retiredAt time.Time
}

// NewTransientWake projects the wake fields relevant to scheduled turn watching.
func NewTransientWake(at *time.Time, on string, retiredAt time.Time) TransientWake {
	return TransientWake{at: at, on: on, retiredAt: retiredAt}
}

// TransientRetryPending reports whether conversation recovery, rather than the scheduled prompt, owns the next turn.
func TransientRetryPending(c proto.Session, transient, transientOn, workExists bool, wake TransientWake) bool {
	if c.Status == proto.StatusOffline || !c.Assistant || !transient || !transientOn {
		return false
	}
	return !workExists || wake.at != nil && wake.on == proto.WaitTransient && wake.retiredAt.IsZero()
}

// TurnHost supplies the node and in-conversation recovery evidence needed by the turn watcher.
type TurnHost interface {
	LastItem(ctx context.Context, machine, sid string) (proto.Item, bool)
	Session(ctx context.Context, machine, sid string) (proto.Session, bool)
	MidTurnTail(ctx context.Context, machine, sid string) ([]proto.Item, bool)
	TransientRetryPending(ctx context.Context, machine, sid string, c proto.Session) bool
}

// TurnWatcher waits for one scheduled turn without owning its persistence or notification effects.
type TurnWatcher struct {
	host             TurnHost
	poll             time.Duration
	rebuilt          bool
	baseline         Baseline
	turnDurationKind string
}

// NewTurnWatcher builds a watcher for one node conversation.
func NewTurnWatcher(host TurnHost, poll time.Duration, rebuilt bool, baseline Baseline, turnDurationKind string) TurnWatcher {
	return TurnWatcher{host: host, poll: poll, rebuilt: rebuilt, baseline: baseline, turnDurationKind: turnDurationKind}
}

// untrackedTurnErrorGrace bounds the compatibility path for a watch whose pre-send error was not recorded (an older
// durable dispatch or a failed pre-send session read). New watches have exact evidence and need no arbitrary deadline.
const untrackedTurnErrorGrace = time.Minute

// Wait waits until the sent turn is over. ended is false when ctx ends; ran says the turn was observed working.
func (w TurnWatcher) Wait(ctx context.Context, machine, sid string, onReady func()) (ended, ran bool) {
	return w.WaitExtending(ctx, machine, sid, onReady, nil)
}

// WaitExtending lets the owner replace an expired window while keeping the same turn evidence across windows.
// extend returns nil when the watch is over.
func (w TurnWatcher) WaitExtending(ctx context.Context, machine, sid string, onReady func(), extend func() context.Context) (ended, ran bool) {
	before, beforeOK := w.baseline.lastItemID, w.baseline.ok
	beforeError, beforeErrorSet := w.baseline.turnErrorHash, w.baseline.turnErrorSet
	var untrackedErrorDeadline time.Time
	if !w.baseline.set {
		it, ok := w.host.LastItem(ctx, machine, sid)
		before, beforeOK = it.ID, ok
	}
	if onReady != nil {
		onReady()
	}
	midTurn := func(it proto.Item, hasLast bool) bool {
		if !hasLast {
			return false
		}
		if schedulewatch.ItemShowsMidTurnWork(it) {
			return true
		}
		if !schedulewatch.IsCompactionNotice(it) {
			return false
		}
		items, ok := w.host.MidTurnTail(ctx, machine, sid)
		return ok && schedulewatch.TailShowsMidTurnWork(items, w.turnDurationKind)
	}
	turnErrorEnded := func(c proto.Session) bool {
		if c.TurnError == "" {
			return false
		}
		if turnErrorFingerprint(c.TurnError) != beforeError {
			return true
		}
		// Without pre-send evidence, the first observed error may already be this turn's fast failure. Do not hold
		// that compatibility case for the whole watch timeout; exact pre-send evidence has a zero deadline here.
		return !untrackedErrorDeadline.IsZero() && !time.Now().Before(untrackedErrorDeadline)
	}
	idle := 0
	needsYou := schedulewatch.NeedsYouConfirmation{}
	preIdleID := ""
	for {
		select {
		case <-ctx.Done():
		case <-time.After(w.poll):
		}
		if ctx.Err() != nil {
			if extend == nil {
				return false, ran
			}
			ctx = extend()
			if ctx == nil {
				return false, ran
			}
			idle, preIdleID = 0, ""
			needsYou.Reset()
			continue
		}
		c, ok := w.host.Session(ctx, machine, sid)
		if !ok {
			// An unreadable session row is unknown, not proof that the turn ended. Returning ended here lets the
			// caller record a successful run and tear down its draft while the agent is still working. The watch
			// context remains the absolute bound.
			idle, preIdleID = 0, ""
			needsYou.Reset()
			continue
		}
		// A stopped session can retain its previous turn's error after the new prompt is already
		// in the transcript. Prefer the pre-send fingerprint; only older/recovered watches without
		// one reuse the first normal poll, with a bounded compatibility grace and no extra I/O.
		if !beforeErrorSet {
			beforeError, beforeErrorSet = turnErrorFingerprint(c.TurnError), true
			untrackedErrorDeadline = time.Now().Add(untrackedTurnErrorGrace)
		}
		if w.host.TransientRetryPending(ctx, machine, sid, c) {
			ran, idle, preIdleID = true, 0, ""
			needsYou.Reset()
			continue
		}
		if c.State == proto.StateNeedsYou {
			ran, idle, preIdleID = true, 0, ""
			it, hasLast := w.host.LastItem(ctx, machine, sid)
			if needsYou.Settled(c, it, hasLast, time.Now()) {
				return true, ran
			}
			continue
		}
		needsYou.Reset()
		if c.Status == proto.StatusWorking || (c.State == proto.StateWorking && !c.BackgroundWorking) {
			ran, idle, preIdleID = true, 0, ""
			continue
		}
		if schedulewatch.SessionInProgress(c) {
			idle, preIdleID = 0, ""
			continue
		}
		if !ran {
			it, hasLast := w.host.LastItem(ctx, machine, sid)
			if hasLast && beforeOK && it.ID != before {
				if turnErrorEnded(c) || it.TurnDuration != nil || it.Kind == w.turnDurationKind {
					return true, false
				}
				if schedulewatch.ItemShowsTurnEnded(it, w.turnDurationKind) {
					if it.ID == preIdleID {
						if idle++; idle >= 2 {
							return true, false
						}
					} else {
						preIdleID, idle = it.ID, 1
					}
					continue
				}
				preIdleID, idle = "", 0
				continue
			}
			preIdleID = ""
			if !hasLast {
				idle = 0
				continue // unknown transcript evidence; the watch deadline remains the bound
			}
			if w.rebuilt {
				if !schedulewatch.SessionHardStopped(c) && midTurn(it, hasLast) {
					idle = 0
					continue
				}
				// The rebuilt baseline can already be the new prompt. A retained old error must not let two
				// unchanged idle polls settle it before startup; a changed error still fails promptly, and a
				// terminal item retains the existing same-error recurrence behavior.
				if turnErrorEnded(c) {
					return true, false
				}
				if c.TurnError != "" && !schedulewatch.ItemShowsTurnEnded(it, w.turnDurationKind) {
					idle = 0
					continue
				}
				if idle++; idle >= 2 {
					return true, false
				}
			} else {
				idle = 0
			}
			continue
		}
		if !schedulewatch.SessionHardStopped(c) {
			it, hasLast := w.host.LastItem(ctx, machine, sid)
			if !hasLast {
				// An unreadable newest item is unknown, not proof of an unchanged idle turn. Keep waiting for
				// readable evidence or the watch deadline instead of settling a live run.
				idle = 0
				continue
			}
			if midTurn(it, hasLast) {
				idle = 0
				continue
			}
		}
		if idle++; idle >= 2 {
			return true, true
		}
	}
}
