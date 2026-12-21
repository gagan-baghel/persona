package upgrade

import (
	"fmt"
	"math"

	"github.com/nwverse/persona/server/internal/db"
)

func validatePredecessor(track db.MigrationTrack, from int64) error {
	if from < 0 || from == math.MaxInt64 {
		return fmt.Errorf("%w: invalid %s predecessor %d", db.ErrMigrationPrerequisite, track, from)
	}
	return nil
}

// ResolveMigrationRange plans one track from a read snapshot. The release declares
// the last predecessor, or zero for direct startup. Selection grants no permission
// to execute a step. Each step still needs its own locked prerequisite check.
func (r Registry) ResolveMigrationRange(policy db.CompatibilityPolicy, fromGeneration int64, ledger db.MigrationLedger) ([]MigrationUnit, error) {
	track := policy.Track
	live := ledger.Generation(track)
	steps, err := r.resolveMigrationRange(policy, fromGeneration, live, ledger.Fresh(), ledger.Receipts(track), ledger.ClassifyAt)
	if err == nil && len(steps) != 0 && !steps[0].migration.Matches(ledger) {
		return nil, fmt.Errorf("%w: %s/%s cannot start at generation %d", db.ErrMigrationPrerequisite, track, steps[0].ID(), live)
	}
	return steps, err
}

type classifyAt func(db.CompatibilityPolicy, int64) (db.Compatibility, error)

func (p HubPolicy) predecessor(track db.MigrationTrack) int64 {
	if track == db.ManagerMigrationTrack() {
		return p.rules.ManagerFrom
	}
	return p.rules.HubFrom
}

func startupTarget(live, from int64) int64 {
	return max(live, from+1)
}

// CheckStartup checks the generation selected by the Hub against the release's
// declaration. A probe authorizes no writes.
func (r Registry) CheckStartup(policy db.CompatibilityPolicy, release HubPolicy, target int64, ledger db.MigrationLedger) error {
	live, from := ledger.Generation(policy.Track), release.predecessor(policy.Track)
	if !ledger.Fresh() && target != startupTarget(live, from) {
		return db.ErrMigrationPrerequisite
	}
	if target-live > 1 {
		_, err := r.ResolveMigrationRange(policy, from, ledger)
		return err
	}
	return r.checkShortStartup(policy, live, target, ledger.ClassifyAt)
}

func (r Registry) checkCandidateStartup(policy db.CompatibilityPolicy, from, target int64, ledger *candidateLedger) error {
	live := ledger.Generation
	if !ledger.Fresh && target != startupTarget(live, from) {
		return db.ErrMigrationPrerequisite
	}
	if !ledger.needsChain(from) && len(ledger.Receipts) == 0 {
		return r.checkShortStartup(policy, live, target, ledger.ClassifyAt)
	}
	if ledger.LatestMigration <= 0 {
		return db.ErrMigrationPrerequisite
	}
	receipts := make([]db.MigrationReceipt, len(ledger.Receipts))
	for i, receipt := range ledger.Receipts {
		receipts[i] = db.MigrationReceipt{Track: policy.Track, Generation: receipt.Generation, UnitID: receipt.Unit}
	}
	_, err := r.resolveMigrationRange(policy, from, live, ledger.Fresh, receipts, ledger.ClassifyAt)
	return err
}

// Legacy direct and single-hop probes carry no receipt history. The compiled
// declaration already proves registration. Still check the selected step's
// ordinary milestones, including on a generation above the baseline.
func (r Registry) checkShortStartup(policy db.CompatibilityPolicy, live, target int64, classify classifyAt) error {
	if err := checkWriteWindow(policy, target, classify); err != nil || target == live {
		return err
	}
	for _, unit := range r.units {
		if unit.migration.Track == policy.Track && unit.migration.FromGeneration == live {
			return unit.checkMilestones(policy, target, classify)
		}
	}
	return nil
}

func checkWriteWindow(policy db.CompatibilityPolicy, target int64, classify classifyAt) error {
	result, err := classify(policy, target)
	if err != nil {
		return err
	}
	if !result.Writable {
		return fmt.Errorf("%w: %s generation %d, missing milestones %v", db.ErrUnsupportedGeneration, policy.Track, target, result.MissingMigrations)
	}
	return nil
}

func (u MigrationUnit) checkMilestones(policy db.CompatibilityPolicy, target int64, classify classifyAt) error {
	if len(u.migration.RequiredMigrations) == 0 {
		return nil
	}
	policy.RequiredMigrations = u.migration.RequiredMigrations
	if check, err := classify(policy, target); err != nil || !check.Writable {
		return fmt.Errorf("%w: %s/%s requires %v", db.ErrMigrationPrerequisite, policy.Track, u.ID(), check.MissingMigrations)
	}
	return nil
}

// Both ledger views classify ordinary milestones at the final generation,
// never at an intermediate generation the candidate need not support.
func (r Registry) resolveMigrationRange(policy db.CompatibilityPolicy, from, live int64, fresh bool, receipts []db.MigrationReceipt,
	classify classifyAt) ([]MigrationUnit, error) {
	if err := validatePredecessor(policy.Track, from); err != nil {
		return nil, err
	}
	target := startupTarget(live, from)
	if err := checkWriteWindow(policy, target, classify); err != nil || fresh {
		return nil, err
	}
	steps, err := r.resolveSteps(policy.Track, receipts, target)
	if err != nil {
		return nil, err
	}
	if int64(len(steps)) != target-live {
		return nil, fmt.Errorf("%w: %s receipts disagree with generation %d", db.ErrMigrationPrerequisite, policy.Track, live)
	}
	for _, unit := range steps {
		if err := unit.checkMilestones(policy, target, classify); err != nil {
			return nil, err
		}
	}
	return steps, nil
}

// resolveSteps walks the ordered receipts before selecting any future steps.
func (r Registry) resolveSteps(track db.MigrationTrack, receipts []db.MigrationReceipt, target int64) ([]MigrationUnit, error) {
	byFrom := make(map[int64]MigrationUnit)
	byID := make(map[string]int64)
	for _, unit := range r.units {
		m := unit.migration
		if m.Track != track {
			continue
		}
		if _, exists := byFrom[m.FromGeneration]; exists || byID[m.ID] != 0 {
			return nil, fmt.Errorf("%w: conflicting %s unit %q at generation %d", db.ErrMigrationPrerequisite, track, m.ID, m.FromGeneration)
		}
		byFrom[m.FromGeneration] = unit
		byID[m.ID] = m.FromGeneration
	}
	// A catalog entry proves historical identity even when the installation
	// hasn't registered that step for execution.
	catalog := r.catalog
	if catalog == nil {
		catalog = db.MigrationSteps
	}
	for _, m := range catalog(track) {
		unit, registered := byFrom[m.FromGeneration]
		from, known := byID[m.ID]
		if (registered && unit.ID() != m.ID) || (known && from != m.FromGeneration) {
			return nil, fmt.Errorf("%w: %s registry conflicts with catalog unit %q at generation %d", db.ErrMigrationPrerequisite, track, m.ID, m.FromGeneration)
		}
		byID[m.ID] = m.FromGeneration
	}

	live := int64(db.BaselineGeneration)
	for i, receipt := range receipts {
		// A legacy fresh installation replaces only the initial prefix.
		if i == 0 && receipt.IsFreshInstallReceipt() {
			live = receipt.Generation
			continue
		}
		if receipt.Generation != live+1 {
			return nil, fmt.Errorf("%w: expected %s receipt for generation %d, got %d", db.ErrMigrationPrerequisite, track, live+1, receipt.Generation)
		}
		if byID[receipt.UnitID] != live {
			return nil, fmt.Errorf("%w: invalid %s unit ID %q for generation %d", db.ErrMigrationPrerequisite, track, receipt.UnitID, receipt.Generation)
		}
		live = receipt.Generation
	}

	var steps []MigrationUnit
	for g := live; g < target; g++ {
		unit, ok := byFrom[g]
		if !ok {
			return nil, fmt.Errorf("%w: no %s step registered from generation %d", db.ErrMigrationPrerequisite, track, g)
		}
		if !unit.RequiresStoppedBackup() {
			return nil, fmt.Errorf("%w: %s/%s does not require a stopped backup", db.ErrMigrationPrerequisite, track, unit.ID())
		}
		steps = append(steps, unit)
	}
	return steps, nil
}
