package extension

import (
	"context"
	"maps"
	"slices"
	"time"
)

type BuiltinBootstrap func(context.Context, Store, Record, func() error) error

func (registry *Registry) bootstrapBuiltins(ctx context.Context) {
	for _, id := range slices.Sorted(maps.Keys(registry.Bootstraps)) {
		bootstrap := registry.Bootstraps[id]
		provider := registry.SnapshotExact(id)
		if provider == nil || !provider.Record.standardBuiltin {
			continue
		}
		row := provider.Record
		row.NewInstallation = true
		row.InstalledAt = registry.now().UTC().Truncate(time.Microsecond)
		row.UpdatedAt = row.InstalledAt
		row.Enabled = true
		err := bootstrap(ctx, registry.store, row, func() error { return registry.canEnable(ctx, row, provider.Manifest) })
		registry.mu.Lock()
		current := registry.extensions[id]
		current.Record.Enabled = false
		current.bootstrapFailed = err != nil
		current.problemErr, current.Problem = err, ""
		if err != nil {
			current.Problem = err.Error()
		}
		registry.mu.Unlock()
		if err != nil {
			registry.logf("bootstrap %s: %v", id, err)
		}
	}
}

// ContributionProvider resolves one exact registry snapshot. Built-in state
// follows a verified handoff even if the catalog is offline. A fresh provider
// can serve the alias without acquiring the built-in's installation identity.
func (r *Registry) ContributionProvider(ctx context.Context, p *Extension) bool {
	if p == nil || p.Problem != "" || p.Full == nil || p.Full.ID != p.Record.ID {
		return false
	}
	row := p.Record
	if row.TrustedBuiltin() {
		return true
	}
	return row.freshPackage() && p.Full.Version == row.Version && r.VerifyContribution != nil &&
		r.VerifyContribution(ctx, p) == OfficialSigned()
}

// TrustedBuiltin is authority over built-in state. A fresh official provider
// may serve a contribution but can never gain this authority by doing so.
func (row Record) TrustedBuiltin() bool {
	return row.ID == row.StorageKey() && !row.InstalledAt.IsZero() &&
		(row.Source == SourceBuiltin && row.standardBuiltin || row.VerifiedBuiltinPredecessor())
}
