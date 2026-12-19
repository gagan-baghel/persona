package memorydream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	settingKey   = "assistant.memory_dream_runs"
	historyLimit = 30
	undoWindow   = 45 * 24 * time.Hour
)

type Store interface {
	Setting(context.Context, string, any) (bool, error)
	PutSetting(context.Context, string, any) error
}

type revisionStore interface {
	SettingWithRevision(context.Context, string, any) (int64, bool, error)
	CompareSettingsRevisions(context.Context, map[string]int64, map[string]any) (map[string]int64, bool, error)
}

type (
	Progress    = assistantwire.MemoryDreamProgressRecord
	Change      = assistantwire.MemoryDreamChangeIntent
	Run         = assistantwire.MemoryDreamRunIntent
	Entry       = assistantwire.MemoryDreamRunReceipt
	WriteState  = assistantwire.MemoryDreamWriteState
	WriteResult = assistantwire.MemoryDreamWriteResult
)

const (
	Applied   = assistantwire.MemoryDreamWriteApplied
	Unchanged = assistantwire.MemoryDreamWriteUnchanged
	Undone    = assistantwire.MemoryDreamWriteUndone
	Conflict  = assistantwire.MemoryDreamWriteConflict
	Missing   = assistantwire.MemoryDreamWriteMissing
)

type book struct {
	Waiting assistantwire.MemoryDreamCurrent
	Active  *Run
	History []Entry
}

var (
	ErrActive      = errors.New("a memory organization run is already active")
	ErrMissing     = errors.New("memory organization run is no longer available")
	ErrUnavailable = errors.New("memory organization history is unavailable")
	fallbackMu     sync.Mutex // Serializes stores used by in-process embedders that lack revision transactions.
)

type Journal struct{ store Store }

func At(store Store) Journal { return Journal{store: store} }

type Checkpoint func(context.Context, Run) (key string, value any, err error)

type otherSetting struct {
	key    string
	value  any
	hasRev bool
	rev    int64
}

func (j Journal) edit(ctx context.Context, change func(*book) (bool, otherSetting, error)) error {
	if j.store == nil {
		return ErrUnavailable
	}
	if st, ok := j.store.(revisionStore); ok {
		for range 8 {
			var b book
			rev, _, err := st.SettingWithRevision(ctx, settingKey, &b)
			if err != nil {
				return err
			}
			write, other, err := change(&b)
			if err != nil || !write {
				return err
			}
			expect := map[string]int64{settingKey: rev}
			values := map[string]any{settingKey: b}
			if other.key != "" {
				values[other.key] = other.value
				if other.hasRev {
					expect[other.key] = other.rev
				}
			}
			_, saved, err := st.CompareSettingsRevisions(ctx, expect, values)
			if err != nil || saved {
				return err
			}
		}
		return ErrActive
	}

	fallbackMu.Lock()
	defer fallbackMu.Unlock()
	var b book
	if _, err := j.store.Setting(ctx, settingKey, &b); err != nil {
		return err
	}
	write, other, err := change(&b)
	if err != nil || !write {
		return err
	}
	if other.key != "" {
		if err := j.store.PutSetting(ctx, other.key, other.value); err != nil {
			return err
		}
	}
	return j.store.PutSetting(ctx, settingKey, b)
}

func (j Journal) load(ctx context.Context) (book, error) {
	var b book
	if j.store == nil {
		return b, ErrUnavailable
	}
	_, err := j.store.Setting(ctx, settingKey, &b)
	return b, err
}

func (j Journal) Wait(ctx context.Context, reason assistantwire.MemoryDreamReason, next time.Time) error {
	return j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		current := assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseWaiting, Reason: reason}
		if !next.IsZero() {
			current.NextAt = next.UTC().Format(time.RFC3339)
		}
		if b.Waiting == current {
			return false, otherSetting{}, nil
		}
		b.Waiting = current
		return true, otherSetting{}, nil
	})
}

// NewOperationID builds a timestamp-prefixed operation ID matching Journal.Begin and ReconcileClaimedProposals.
func NewOperationID(now time.Time, nonce string) assistantwire.MemoryDreamOperationID {
	return assistantwire.MemoryDreamOperationID(fmt.Sprintf("%013d-%s", now.UTC().UnixMilli(), nonce))
}

func (j Journal) Begin(ctx context.Context, kind assistantwire.MemoryDreamKind, now time.Time, nonce string) (Run, error) {
	return j.BeginWithID(ctx, kind, NewOperationID(now, nonce), now)
}

// BeginWithID starts an active run with a caller-generated operation ID so proposal claims and journal runs bind atomically.
func (j Journal) BeginWithID(ctx context.Context, kind assistantwire.MemoryDreamKind, id assistantwire.MemoryDreamOperationID, now time.Time) (Run, error) {
	run := Run{ID: id, Kind: kind, StartedAt: now}
	return run, j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		if b.Active != nil {
			return false, otherSetting{}, ErrActive
		}
		b.Active = &run
		return true, otherSetting{}, nil
	})
}

func (j Journal) Prepare(ctx context.Context, run Run, change Change) error {
	return j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		if b.Active == nil || b.Active.ID != run.ID || b.Active.Change != nil {
			return false, otherSetting{}, ErrActive
		}
		b.Active.Change = &change
		return true, otherSetting{}, nil
	})
}

func (j Journal) Active(ctx context.Context) (*Run, error) {
	b, err := j.load(ctx)
	return b.Active, err
}

func (j Journal) Finish(ctx context.Context, run Run, state assistantwire.MemoryDreamState, reason assistantwire.MemoryDreamReason, now time.Time, checkpoint Checkpoint) error {
	return j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		if b.Active == nil || b.Active.ID != run.ID {
			return false, otherSetting{}, nil
		}
		var other otherSetting
		if checkpoint != nil {
			key, value, err := checkpoint(ctx, *b.Active)
			if err != nil {
				return false, otherSetting{}, err
			}
			other = otherSetting{key: key, value: value}
		}
		return j.commitFinishedLocked(b, state, reason, now, other)
	})
}

// FinishWithStyleCheckpoint completes a style/boundary run and atomically CAS-merges its style watermark
// against styleKey in the same settings transaction so concurrent watermark writes are never lost.
func (j Journal) FinishWithStyleCheckpoint(
	ctx context.Context,
	run Run,
	state assistantwire.MemoryDreamState,
	reason assistantwire.MemoryDreamReason,
	now time.Time,
	styleKey string,
) error {
	return j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		if b.Active == nil || b.Active.ID != run.ID {
			return false, otherSetting{}, nil
		}
		var other otherSetting
		change := b.Active.Change
		if state != assistantwire.MemoryDreamStateFailed && change != nil && change.StyleWatermark > 0 && styleKey != "" {
			wmKey := change.StyleWatermarkKey
			if wmKey == "" {
				if change.BoundaryPattern != "" {
					wmKey = GlobalBoundaryWatermarkKey(change.BoundaryPattern)
				} else if change.StyleKind != "" && change.StyleID != "" {
					wmKey = string(change.StyleKind) + ":" + string(change.StyleID)
				}
			}
			if wmKey != "" {
				var progress StyleProgress
				if st, ok := j.store.(revisionStore); ok {
					rev, _, err := st.SettingWithRevision(ctx, styleKey, &progress)
					if err != nil {
						return false, otherSetting{}, err
					}
					SetStyleWatermark(&progress, wmKey, change.StyleWatermark, now.UTC(), change.StyleOldestID, change.StyleCutoff)
					other = otherSetting{key: styleKey, value: progress, hasRev: true, rev: rev}
				} else {
					if _, err := j.store.Setting(ctx, styleKey, &progress); err != nil {
						return false, otherSetting{}, err
					}
					SetStyleWatermark(&progress, wmKey, change.StyleWatermark, now.UTC(), change.StyleOldestID, change.StyleCutoff)
					other = otherSetting{key: styleKey, value: progress}
				}
			}
		}
		return j.commitFinishedLocked(b, state, reason, now, other)
	})
}

func (j Journal) commitFinishedLocked(b *book, state assistantwire.MemoryDreamState, reason assistantwire.MemoryDreamReason, now time.Time, other otherSetting) (bool, otherSetting, error) {
	entry := Entry{MemoryDreamRunIntent: *b.Active, State: state, Reason: reason, FinishedAt: now}
	b.Active = nil
	if state == assistantwire.MemoryDreamStateChanged {
		entry.Undo = assistantwire.MemoryDreamUndoAvailable
	} else {
		entry.Change = nil
	}
	b.History = append([]Entry{entry}, b.History...)
	kept := 0
	b.History = slices.DeleteFunc(b.History, func(candidate Entry) bool {
		kept++
		return kept > historyLimit && candidate.Undo != assistantwire.MemoryDreamUndoPending
	})
	return true, other, nil
}

func (j Journal) RequestUndo(ctx context.Context, id string, now time.Time) (Entry, error) {
	var out Entry
	err := j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		for i := range b.History {
			entry := &b.History[i]
			if entry.ID != assistantwire.MemoryDreamOperationID(id) || entry.Change == nil {
				continue
			}
			out = *entry
			switch undoAt(*entry, now) {
			case assistantwire.MemoryDreamUndoAvailable:
				entry.Undo, out.Undo = assistantwire.MemoryDreamUndoPending, assistantwire.MemoryDreamUndoPending
				return true, otherSetting{}, nil
			case assistantwire.MemoryDreamUndoExpired:
				out.Undo = assistantwire.MemoryDreamUndoExpired
			}
			return false, otherSetting{}, nil
		}
		return false, otherSetting{}, ErrMissing
	})
	return out, err
}

func (j Journal) FinishUndo(ctx context.Context, id assistantwire.MemoryDreamOperationID, undo assistantwire.MemoryDreamUndo) error {
	return j.edit(ctx, func(b *book) (bool, otherSetting, error) {
		for i := range b.History {
			if b.History[i].ID == id && b.History[i].Undo == assistantwire.MemoryDreamUndoPending {
				b.History[i].Undo = undo
				return true, otherSetting{}, nil
			}
		}
		return false, otherSetting{}, nil
	})
}

func (j Journal) PendingUndos(ctx context.Context) ([]Entry, error) {
	b, err := j.load(ctx)
	return slices.DeleteFunc(b.History, func(e Entry) bool { return e.Undo != assistantwire.MemoryDreamUndoPending }), err
}

// Recover settles the active run and outstanding undo receipts without starting a new run.
func (j Journal) Recover(
	ctx context.Context,
	outcome func(context.Context, Run) (assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason, error),
	finishRun func(context.Context, Run, assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason) error,
	finishUndo func(context.Context, Entry) (assistantwire.MemoryDreamUndo, error),
	logf func(string, ...any),
) {
	j.recover(ctx, nil, nil, outcome, finishRun, finishUndo, logf)
}

func (j Journal) recover(
	ctx context.Context,
	skipRun func(assistantwire.MemoryDreamOperationID) bool,
	skipUndo func(assistantwire.MemoryDreamOperationID) bool,
	outcome func(context.Context, Run) (assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason, error),
	finishRun func(context.Context, Run, assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason) error,
	finishUndo func(context.Context, Entry) (assistantwire.MemoryDreamUndo, error),
	logf func(string, ...any),
) {
	active, err := j.Active(ctx)
	if err == nil && active != nil && (skipRun == nil || !skipRun(active.ID)) {
		state, reason, recoveryErr := outcome(ctx, *active)
		err = recoveryErr
		if err == nil {
			err = finishRun(ctx, *active, state, reason)
		}
	}
	if err != nil {
		logf("memory dreaming: recover run: %v", err)
	}
	pending, err := j.PendingUndos(ctx)
	if err != nil {
		return
	}
	for _, entry := range pending {
		if skipUndo != nil && skipUndo(entry.ID) {
			continue
		}
		if _, err := finishUndo(ctx, entry); err != nil {
			logf("memory dreaming: recover undo: %v", err)
		}
	}
}

func undoAt(e Entry, now time.Time) assistantwire.MemoryDreamUndo {
	if e.Undo == assistantwire.MemoryDreamUndoAvailable && !now.Before(e.StartedAt.Add(undoWindow)) {
		return assistantwire.MemoryDreamUndoExpired
	}
	return e.Undo
}

func (j Journal) Status(ctx context.Context, enabled bool, waiting assistantwire.MemoryDreamReason, now time.Time) (assistantwire.MemoryDreamStatus, error) {
	b, err := j.load(ctx)
	if err != nil {
		return assistantwire.MemoryDreamStatus{}, err
	}
	current := b.Waiting
	switch {
	case !enabled:
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseOff, Reason: assistantwire.MemoryDreamReasonDisabled}
	case b.Active != nil && now.Sub(b.Active.StartedAt) < 2*time.Minute:
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseRunning, Reason: assistantwire.MemoryDreamReasonChecking}
	case b.Active != nil && b.Active.Change != nil:
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseWaiting, Reason: assistantwire.MemoryDreamReasonMemory}
	case waiting != "":
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseWaiting, Reason: waiting}
	case current.State == "":
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseWaiting, Reason: assistantwire.MemoryDreamReasonChecking}
	case current.NextAt != "" && now.UTC().Format(time.RFC3339) >= current.NextAt:
		current = assistantwire.MemoryDreamCurrent{State: assistantwire.MemoryDreamPhaseWaiting, Reason: assistantwire.MemoryDreamReasonChecking}
	}
	status := assistantwire.MemoryDreamStatus{Current: current, History: make([]assistantwire.MemoryDreamRun, 0, len(b.History))}
	for _, entry := range b.History {
		run := assistantwire.MemoryDreamRun{ID: entry.ID, Kind: entry.Kind, State: entry.State, Reason: entry.Reason,
			StartedAt: entry.StartedAt.UTC().Format(time.RFC3339), FinishedAt: entry.FinishedAt.UTC().Format(time.RFC3339)}
		if change := entry.Change; change != nil {
			run.Change = &assistantwire.MemoryDreamChange{
				Before: change.Before, After: change.After, Summary: change.Summary, Sources: change.Sources, Undo: undoAt(entry, now),
			}
		}
		status.History = append(status.History, run)
	}
	if len(status.History) > 0 {
		status.Last = &status.History[0]
	}
	return status, nil
}
