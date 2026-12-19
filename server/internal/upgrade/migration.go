package upgrade

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
)

// Registry holds the checks and controlled migrations an installation opts into. Assemble it before use.
// The zero Registry has no preflight work and selects no migrations.
type Registry struct {
	checks  []Check
	units   []MigrationUnit
	catalog func(db.MigrationTrack) []db.ControlledMigration
}

// A malformed compiled catalog is a build error. Never expose a partial registry.
func registryFromCatalog(catalog func(db.MigrationTrack) []db.ControlledMigration) Registry {
	r := Registry{catalog: catalog}
	for _, track := range []db.MigrationTrack{db.HubMigrationTrack(), db.ManagerMigrationTrack()} {
		steps := catalog(track)
		if err := db.ValidateMigrationSteps(track, steps); err != nil {
			panic(err)
		}
		for _, step := range steps {
			r.units = append(r.units, NewMigrationUnit(step, true))
		}
	}
	return r
}

func (r *Registry) RegisterCheck(check Check) { r.checks = append(r.checks, check) }

// MigrationUnit declares a breaking transition and whether its installation needs stopped writers and a backup.
type MigrationUnit struct {
	migration          db.ControlledMigration
	needsStoppedBackup bool
}

func NewMigrationUnit(migration db.ControlledMigration, needsStoppedBackup bool) MigrationUnit {
	migration.RequiredMigrations = slices.Clone(migration.RequiredMigrations)
	return MigrationUnit{migration, needsStoppedBackup}
}

func (u MigrationUnit) ID() string                  { return u.migration.ID }
func (u MigrationUnit) RequiresStoppedBackup() bool { return u.needsStoppedBackup }

// RegisterMigration registers one unit per predecessor generation on each track, with a stable ID unique to that track.
func (r *Registry) RegisterMigration(unit MigrationUnit) error {
	m := unit.migration
	if err := m.Validate(); err != nil {
		return err
	}
	for _, existing := range r.units {
		e := existing.migration
		if e.Track == m.Track && (e.ID == m.ID || e.FromGeneration == m.FromGeneration) {
			return fmt.Errorf("conflicting upgrade units %s/%s and %s", m.Track, m.ID, e.ID)
		}
	}
	r.units = append(r.units, unit)
	return nil
}

// MatchMigration is a pure selection from the caller's read snapshot. The installer can enter its ordinary path
// immediately when no unit matches.
func (r Registry) MatchMigration(track db.MigrationTrack, ledger db.MigrationLedger) (MigrationUnit, bool) {
	for _, unit := range r.units {
		if unit.migration.Track == track && unit.migration.Matches(ledger) {
			return unit, true
		}
	}
	return MigrationUnit{}, false
}

// MigrationPermission carries the installer's authorization for one unit and database handle.
type MigrationPermission struct {
	database       *db.DB
	track          db.MigrationTrack
	unitID         string
	fromGeneration int64
	stoppedBackup  bool
	final          *db.CompatibilityPolicy
}

// AuthorizeMigration records the installer's grant after any required writer stop and backup.
// stoppedBackup attests that both requirements are met. A compatibility verdict or selection grants no permission.
func AuthorizeMigration(d *db.DB, unit MigrationUnit, stoppedBackup bool) MigrationPermission {
	m := unit.migration
	return MigrationPermission{database: d, track: m.Track, unitID: m.ID, fromGeneration: m.FromGeneration, stoppedBackup: stoppedBackup}
}

var ErrMigrationPermission = errors.New("controlled migration needs installation permission")

// Apply uses the installation grant, then asks the database to recheck and commit the unit under its migration lock.
func (u MigrationUnit) Apply(ctx context.Context, d *db.DB, permission MigrationPermission) (db.MigrationReceipt, error) {
	m := u.migration
	if permission.database != d || permission.track != m.Track || permission.unitID != m.ID || permission.fromGeneration != m.FromGeneration {
		return db.MigrationReceipt{}, ErrMigrationPermission
	}
	if u.needsStoppedBackup && !permission.stoppedBackup {
		return db.MigrationReceipt{}, fmt.Errorf("%w: stop writers and complete a backup first", ErrMigrationPermission)
	}
	return db.ApplyControlledMigration(ctx, d, m, permission.final)
}
