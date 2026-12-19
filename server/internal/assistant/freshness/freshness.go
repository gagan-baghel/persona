package freshness

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

const (
	recentProgressWindow = 24 * time.Hour
	surfaceWindow        = 15 * time.Minute
	maxFutureSkew        = 5 * time.Minute
)

// Store is the narrow deterministic persistence surface implemented by *db.DB.
type Store interface {
	GetTodo(context.Context, string) (*db.TodoRow, error)
	TodoStageSnapshot(context.Context, string) (json.RawMessage, error)
	ListTodoBlockersByTodo(context.Context, string) ([]db.TodoBlockerRow, error)
	RecordTodoFreshnessSignal(context.Context, db.TodoFreshnessSignal) (db.TodoFreshnessSignal, bool, error)
}

// CloseProposalSink is the PR2a reconcile handoff. It is deliberately nil-safe and has no to-do close operation.
type CloseProposalSink interface {
	ProposeTodoClose(context.Context, db.TodoCloseProposal) error
}

// Observer refreshes one matter from committed local facts. KeepActive is false on every read failure.
type Observer interface {
	Refresh(context.Context, string, time.Time) (db.TodoFreshnessReview, error)
}

type observer struct {
	store Store
	sink  CloseProposalSink
}

// New wires an observer; sink may be nil until PR2a's reconcile component is installed.
func New(store Store, sink CloseProposalSink) Observer {
	return &observer{store: store, sink: sink}
}

// RefreshTodo is the event-driven entry used by existing root commit paths.
func RefreshTodo(ctx context.Context, store Store, todoID string, now time.Time) (db.TodoFreshnessReview, error) {
	if store == nil {
		return db.TodoFreshnessReview{}, nil
	}
	return New(store, nil).Refresh(ctx, todoID, now)
}

func (o *observer) Refresh(ctx context.Context, todoID string, now time.Time) (db.TodoFreshnessReview, error) {
	var review db.TodoFreshnessReview
	if o.store == nil {
		return review, nil
	}
	now = now.UTC()
	row, err := o.store.GetTodo(ctx, todoID)
	if err != nil {
		return review, err
	}
	if row == nil || row.DoneAt != nil {
		return review, nil
	}
	stage, err := o.store.TodoStageSnapshot(ctx, todoID)
	if err != nil {
		return review, err // all sources are read before any write: an inconclusive source means zero change.
	}
	blockers, err := o.store.ListTodoBlockersByTodo(ctx, todoID)
	if err != nil {
		return review, err
	}
	signals, running, err := sourceSignals(*row, stage, blockers)
	if err != nil {
		return review, err
	}
	for _, signal := range signals {
		if signal.ObservedAt.After(now.Add(maxFutureSkew)) {
			return db.TodoFreshnessReview{}, fmt.Errorf("freshness source %s/%s is too far in the future", signal.SourceKind, signal.SourceRef)
		}
	}
	review.KeepActive = running
	for _, signal := range signals {
		// PR, external-run and blocker commit paths already own their source-specific runtime-outbox delivery.
		// Freshness records their observations without emitting a second, generic notification.
		current, changed, err := o.store.RecordTodoFreshnessSignal(ctx, signal)
		if err != nil {
			return db.TodoFreshnessReview{}, err
		}
		if changed && signal.SourceKind == db.TodoFreshnessSourceExternalRun && externalRunDone(*row) && shouldSurface(signal.ObservedAt, now) && o.sink != nil {
			if err := o.sink.ProposeTodoClose(ctx, closeProposal(signal)); err != nil {
				return review, err
			}
		}
		if current.TodoID != "" && recentProgress(current.MaterialChangedAt, now) {
			review.KeepActive = true
		}
	}
	return review, nil
}

func shouldSurface(observedAt, now time.Time) bool {
	return !observedAt.After(now.Add(maxFutureSkew)) && !observedAt.Before(now.Add(-surfaceWindow))
}

func recentProgress(materialAt, now time.Time) bool {
	return !materialAt.IsZero() && !materialAt.After(now.Add(maxFutureSkew)) && !materialAt.Before(now.Add(-recentProgressWindow))
}

func closeProposal(signal db.TodoFreshnessSignal) db.TodoCloseProposal {
	return db.TodoCloseProposal{TodoID: signal.TodoID, SourceKind: signal.SourceKind, SourceRef: signal.SourceRef,
		Fingerprint: signal.Fingerprint, Grade: "A", Evidence: "external_run_done", Summary: signal.Summary, ObservedAt: signal.ObservedAt}
}

// ObserveMachineOnline records recovery/progress for matters assigned to a reconnected machine. It is journey-only:
// reconnects never create owner notifications or outbox entries, and never propose closure.
func ObserveMachineOnline(ctx context.Context, store Store, machineID string, connectedAt time.Time) error {
	machines, ok := store.(interface {
		ListOpenTodoIDsForResponsibleMachine(context.Context, string) ([]string, error)
	})
	if !ok || machineID == "" {
		return nil
	}
	if connectedAt.IsZero() {
		connectedAt = time.Now().UTC()
	}
	ids, err := machines.ListOpenTodoIDsForResponsibleMachine(ctx, machineID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		signal, err := machineOnlineSignal(id, machineID, connectedAt)
		if err != nil {
			return err
		}
		if _, _, err := store.RecordTodoFreshnessSignal(ctx, signal); err != nil {
			return err
		}
	}
	return nil
}
