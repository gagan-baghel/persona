// Package statestore restores and commits to-do state for the assistant manager.
//
//persona:layer application
package statestore

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/state"
	"github.com/nwverse/persona/server/internal/assistant/todo/state/stateadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Record is the manager storage shape shared with the database.
type Record = db.TodoStateRecord

// UndispatchedWaitReviewBy identifies the automatic supervisor recheck of an agentless to-do.
const UndispatchedWaitReviewBy = "todo_wait"

// Observation is the canonical state read alongside the database's version guard.
type Observation struct{ snapshot state.Snapshot }

// Snapshot returns the typed to-do state.
func (o Observation) Snapshot() state.Snapshot { return o.snapshot }

// Record describes the observed axes and epochs in storage terms.
func (o Observation) Record() Record { return Record(stateadapt.Store(o.snapshot)) }

// Restore reads the canonical state and translates either missing axis from the legacy row.
// A Someday date stops deferring the to-do once the date arrives.
func Restore(record Record, doneAt, seenAt, somedayUntil *time.Time, doneBy, startError, id, supervision, review, wait, ask string) (Observation, error) {
	return restoreAt(time.Now(), record, doneAt, seenAt, somedayUntil, doneBy, startError, id, supervision, review, wait, ask)
}

// ReadDisplay restores the row using the same upgrade rules as the writer.
func ReadDisplay(row db.TodoStateRow, id string, now time.Time) (assistantwire.TodoDisplayState, error) {
	l := row.Legacy
	observed, err := restoreAt(now, row.State, l.DoneAt, l.SeenAt, l.SomedayUntil, l.DoneBy, l.StartError,
		id, row.SupervisionState, string(row.SupervisionReview), string(row.SupervisionWait), string(row.LegacyAsk))
	if err != nil {
		return assistantwire.TodoDisplayState{}, err
	}
	return stateadapt.DisplayOf(observed.snapshot), nil
}

// DisplayStates restores every canonical row for one projection. observe receives each row before the legacy-axis
// skip so list-cache deadlines still see dates on rows the canonical state has not taken over yet.
func DisplayStates(rows map[string]db.TodoStateRow, now time.Time, observe func(db.TodoStateRow)) (map[string]assistantwire.TodoDisplayState, error) {
	out := make(map[string]assistantwire.TodoDisplayState, len(rows))
	for id, row := range rows {
		if observe != nil {
			observe(row)
		}
		// Rows an earlier manager has yet to write still use the compatible legacy view.
		if row.State.Lifecycle == "" && row.State.ExecutionState == "" {
			continue
		}
		display, err := ReadDisplay(row, id, now)
		if err != nil {
			return nil, fmt.Errorf("restore todo state for %s: %w", id, err)
		}
		out[id] = display
	}
	return out, nil
}

func restoreAt(now time.Time, record Record, doneAt, seenAt, somedayUntil *time.Time, doneBy, startError, id, supervision, review, wait, ask string) (Observation, error) {
	someday := somedayUntil != nil && now.Before(*somedayUntil)
	if record.Lifecycle == "someday" && !someday {
		record.Lifecycle = "open"
	}
	var completion state.LegacyCompletion
	var activity state.LegacyActivity
	if record.Lifecycle == "" || record.ExecutionState == "" {
		seen := doneAt != nil && seenAt != nil && !seenAt.Before(*doneAt)
		completion = stateadapt.LegacyCompletion(doneAt != nil, doneBy, seen, startError)
		activity = stateadapt.LegacyActivity(someday, supervision, id, review, wait, ask)
	}
	snapshot, err := stateadapt.Restore(stateadapt.Record(record), completion, activity)
	return Observation{snapshot: snapshot}, err
}

// Transition validates a command for the guarded writer. An omitted axis is preserved.
func Transition(observed Observation, change Record, answer string) (Record, state.Fail, error) {
	current := observed.snapshot
	var failure state.Fail
	if change.ExecutionState != "" || answer != "" {
		var execution state.ExecutionState
		if change.ExecutionState != "" {
			var err error
			execution, err = stateadapt.RestoreExecution(stateadapt.Record(change))
			if err != nil {
				return Record{}, nil, err
			}
		}
		var ask opt.Option[state.AskID]
		if answer != "" {
			id, failure := stateadapt.RestoreAskID(answer)
			if failure != nil {
				return Record{}, failure, nil
			}
			ask = opt.Some(id)
		}
		current, failure = outcome.Unpack(state.TransitionExecution(current, current, execution, ask))
		if failure != nil {
			return Record{}, failure, nil
		}
	}
	if change.Lifecycle != "" {
		lifecycle, err := stateadapt.RestoreLifecycle(stateadapt.Record(change))
		if err != nil {
			return Record{}, nil, err
		}
		current, failure = outcome.Unpack(state.TransitionLifecycle(current, current, lifecycle))
		if failure != nil {
			return Record{}, failure, nil
		}
	}
	return Record(stateadapt.Store(current)), nil, nil
}

// Machine supplies the manager's typed decisions to the database transaction.
type Machine struct{}

func (Machine) Observe(id string, row db.TodoStateRow) (db.TodoStateObservation, error) {
	legacy := row.Legacy
	current, err := Restore(row.State, legacy.DoneAt, legacy.SeenAt, legacy.SomedayUntil, legacy.DoneBy, legacy.StartError,
		id, row.SupervisionState, string(row.SupervisionReview), string(row.SupervisionWait), string(row.LegacyAsk))
	if err != nil {
		return db.TodoStateObservation{}, err
	}
	return db.TodoStateObservation{Current: current.Record(), Transition: func(change Record, answer string) (Record, error) {
		next, failure, err := Transition(current, change, answer)
		if failure != nil {
			return Record{}, db.ErrTodoStateConflict
		}
		return next, err
	}}, nil
}

// SupervisionChange translates a ledger transition; edits to criteria or review metadata preserve execution.
func (Machine) SupervisionChange(row db.TodoStateRow, ledger db.TodoSupervisionRow) (Record, error) {
	var reviews []json.RawMessage
	if len(ledger.Reviews) > 0 {
		if err := json.Unmarshal(ledger.Reviews, &reviews); err != nil {
			return Record{}, err
		}
	}
	var latest json.RawMessage
	if len(reviews) > 0 {
		latest = reviews[len(reviews)-1]
	}
	id := ledger.TodoID
	var completion state.LegacyCompletion
	var epochs state.Epochs
	old := state.DeriveLegacy(completion,
		stateadapt.LegacyActivity(false, row.SupervisionState, id, string(row.SupervisionReview), string(row.SupervisionWait), ""), epochs)
	next := state.DeriveLegacy(completion,
		stateadapt.LegacyActivity(false, ledger.State, id, string(latest), string(ledger.Waits), ""), epochs)
	if next == old {
		return Record{}, nil
	}
	record := Record(stateadapt.Store(next))
	record.Lifecycle = ""
	if record.ExecutionState == "idle" {
		var previous struct {
			By string `json:"by"`
		}
		_ = json.Unmarshal(row.SupervisionReview, &previous)
		if previous.By != UndispatchedWaitReviewBy || row.State.ExecutionState != "waiting_external" {
			record.ExecutionState = "running"
		}
	}
	return record, nil
}
