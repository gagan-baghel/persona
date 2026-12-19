package extension

import (
	"context"
	"errors"
)

// BuiltinSwitches pins the installations that contributed to one approval,
// including those the owner wants to leave unchanged.
type BuiltinSwitches struct {
	rows   []Record
	epochs map[string]uint64
}

func (s *BuiltinSwitches) Capture(row Record, epoch uint64) {
	if s.epochs == nil {
		s.epochs = make(map[string]uint64)
	}
	s.rows = append(s.rows, row)
	s.epochs[row.ID] = epoch
}

// BuiltinSwitchCommit checks the approved rows and saves the replacement and
// its changed rows together. Like PlanStore it reports a lost commit response.
type BuiltinSwitchCommit func(store Store, approved, writes []Record) error

func (r *Registry) ReplaceBuiltinSwitches(ctx context.Context, approved BuiltinSwitches, changes map[string]bool, actor string, commit BuiltinSwitchCommit) error {
	unlock, err := r.beginOperation()
	if err != nil {
		return err
	}
	defer unlock()
	var pending []enabledChange
	var writes []Record
	for _, old := range approved.rows {
		// Check unchanged providers too. Market lookup must precede taking mu.
		if !r.ContributionProvider(ctx, r.SnapshotExact(old.ID)) {
			return ErrSettingsMoved
		}
		on, changed := changes[old.ID]
		if !changed {
			continue
		}
		change, err := r.prepareSwitch(ctx, old.ID, on, nil, &old)
		if err != nil {
			return err
		}
		change.row.ExpectedSource = old.Source
		change.row.UpdatedAt = r.revisionAfter(old.UpdatedAt)
		pending = append(pending, change)
		writes = append(writes, change.row)
	}
	if len(pending) != len(changes) {
		return ErrSettingsMoved
	}
	if err := r.commitBuiltinSwitches(approved, pending, writes, commit); err != nil {
		return err
	}
	unlock()
	for _, change := range pending {
		event := change.event()
		r.audit(ctx, event.ID, event.Kind, actor, nil)
		if r.OnChange != nil {
			r.OnChange(event)
		}
	}
	return nil
}

// As for an installation plan, preflight callbacks run outside mu. Hold it
// through commit and publication so a failed write leaves live epochs intact
// and the first change hook can already see the entire batch.
func (r *Registry) commitBuiltinSwitches(approved BuiltinSwitches, pending []enabledChange, writes []Record, commit BuiltinSwitchCommit) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, old := range approved.rows {
		p, epoch := r.extensions[old.ID], approved.epochs[old.ID]
		if p == nil || p.Problem != "" || epoch%2 != 0 || r.settingsEpoch[old.ID] != epoch ||
			p.Record.Enabled != old.Enabled || !p.Record.InstalledAt.Equal(old.InstalledAt) || !p.Record.UpdatedAt.Equal(old.UpdatedAt) {
			return ErrSettingsMoved
		}
	}
	if err := commit(r.store, approved.rows, writes); err != nil {
		var unknown *CommitUnknownError
		if errors.As(err, &unknown) {
			r.planProblem = err
		}
		return err
	}
	for _, change := range pending {
		mutation := r.settingsWriteLocked(change.row.ID)
		change.applyLocked(change.row.UpdatedAt)
		mutation.finishLocked()
	}
	return nil
}
