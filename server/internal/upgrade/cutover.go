package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/update"
)

// CutoverPlan binds each selected generation range to the identity of its active database.
// It contains no connection information and can be persisted across the process handoff.
type CutoverPlan struct{ changes []databaseChange }

type databaseChange struct {
	Part     string `json:"part"`
	Identity string `json:"identity"`
	From     int64  `json:"from_generation"`
	To       int64  `json:"to_generation,omitempty"`
}

func (p CutoverPlan) Empty() bool { return len(p.changes) == 0 }

// IncludesDatabase checks the identity observed by a stopped writer against the selected database.
func (p CutoverPlan) IncludesDatabase(track db.MigrationTrack, identity string) bool {
	return slices.ContainsFunc(p.changes, func(c databaseChange) bool {
		return c.Part == track.String() && c.Identity == identity
	})
}

func (p CutoverPlan) Parts() []string {
	parts := make([]string, len(p.changes))
	for i, c := range p.changes {
		parts[i] = c.Part
	}
	return parts
}

// Records written before range support can authorize exactly one generation.
func (c databaseChange) target() int64 {
	if c.To == 0 {
		return c.From + 1
	}
	return c.To
}

// Select records the live generation and the release's declared destination.
// Only the candidate can prove that every intervening step exists.
func (p *CutoverPlan) Select(ctx context.Context, active *db.DB, ledger db.MigrationLedger, track db.MigrationTrack, from int64) error {
	if from == 0 || ledger.Fresh() {
		return nil
	}
	if err := validatePredecessor(track, from); err != nil {
		return err
	}
	live := ledger.Generation(track)
	if live > from {
		return nil
	}
	identity, err := active.Identity(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(p.changes, func(c databaseChange) bool {
		return db.SamePhysicalDatabase(c.Identity, identity) || c.Part == track.String()
	}) {
		return errors.New("controlled migrations require one active database per track")
	}
	p.changes = append(p.changes, databaseChange{Part: track.String(), Identity: identity, From: live, To: from + 1})
	return nil
}

// StartupGeneration is the generation this candidate would open after applying the selected transitions.
func (p CutoverPlan) StartupGeneration(track db.MigrationTrack, live int64) int64 {
	if change := p.changeFor(track.String()); change.From != 0 {
		return change.target()
	}
	return live
}

func (p CutoverPlan) changeFor(part string) databaseChange {
	for _, change := range p.changes {
		if change.Part == part {
			return change
		}
	}
	return databaseChange{}
}

// VerifySplitManager proves that the configured Manager is the separate database with the live Manager data.
// A fresh split has no copy in the Hub. A move from a shared database must identify both peers.
func VerifySplitManager(ctx context.Context, hub, manager *db.DB) error {
	hubID, err := hub.Identity(ctx)
	if err != nil {
		return err
	}
	managerID, err := manager.Identity(ctx)
	if err != nil {
		return err
	}
	_, out, err := hub.ManagerMovePeers(ctx)
	if err != nil {
		return err
	}
	in, _, err := manager.ManagerMovePeers(ctx)
	if err != nil {
		return err
	}
	if !db.SamePhysicalDatabase(hubID, managerID) {
		if in == hubID && out == managerID {
			return nil
		}
		if in == "fresh install" && out == "" {
			shared, err := hub.HasManagerData(ctx)
			if err != nil || !shared {
				return err
			}
		}
	}
	return errors.New("active Hub and Manager databases do not have matching move records")
}

// BackupRoot is owned by the installation journal. Operators retain it separately from Web Development backups.
func (s InstallState) BackupRoot() string { return s.path("backups") }

func (s InstallState) BackupPath(candidate CandidateID, now time.Time) string {
	return filepath.Join(s.BackupRoot(), "snapshot-"+now.UTC().Format("20060102T150405.000000000Z")+"-"+candidate.String())
}

type cutoverDatabase struct {
	database *db.DB
	policy   db.CompatibilityPolicy
	steps    []MigrationUnit
}

// CutoverStartupReserve leaves time for the candidate to serve after the cutover or report a pre-commit failure.
const CutoverStartupReserve = 30 * time.Second

const minimumCommitBudget = 30 * time.Second

// ExecuteCutover backs up the stopped databases and crosses the durable commit boundary once. All validation and
// backup failures before MarkMayCommit leave rollback available. A transaction error after that marker preserves
// the fence and recovery material. The caller supplies the candidate's compiled policy, every active track it will
// open, and a single deadline covering lock waits, backup and all transactions.
func (s InstallState) ExecuteCutover(ctx context.Context, id AttemptID, registry Registry, published func() (json.RawMessage, error),
	compatibility func(db.MigrationTrack) db.CompatibilityPolicy, targets []backup.Target,
	archive backup.ControlledBackup, programs []update.Swapped, progress func(int), mayCommit func(), logf func(string, ...any)) error {
	// Use a separate lock from the journal: a rolling-back supervisor must be able to claim the attempt while
	// a backup is in flight, and a second candidate must never publish or commit the same attempt concurrently.
	if err := backup.PrepareControlledBackupRoot(s.BackupRoot()); err != nil {
		return err
	}
	unlock, err := managerconf.LockDir(s.BackupRoot())
	if err != nil {
		return err
	}
	defer unlock()
	status, err := s.Inspect()
	if err != nil {
		return err
	}
	if status.AttemptID() != id || status.Phase() != Quiesced() || status.Intent().Cutover().Empty() {
		return ErrInstallTransition
	}
	if err := checkCommitBudget(ctx); err != nil {
		return err
	}
	// Use the candidate's release declaration, never a destination inferred
	// from the journal or the highest registered (possibly dormant) unit.
	raw, err := published()
	if err != nil {
		return err
	}
	release, err := ParseHubPolicy(raw)
	if err != nil {
		return err
	}
	plan := status.Intent().Cutover()
	if !slices.Equal(plan.Parts(), status.record.Databases) {
		return ErrInstallTransition
	}
	var databases []backup.ControlledDatabase
	for _, change := range plan.changes {
		i := slices.IndexFunc(targets, func(target backup.Target) bool { return target.Part == change.Part })
		if i < 0 {
			return ErrInstallState
		}
		target := targets[i]
		active, err := change.open(ctx, target, registry, release, compatibility)
		if err != nil {
			return err
		}
		active.database.Close()
		databases = append(databases, backup.NewControlledDatabase(target, change.Identity, change.From, change.target()))
	}
	destination, _, previous := status.Intent().RecoveryMaterial()
	var sources []string
	var archivePrograms []backup.ControlledProgram
	for _, program := range programs {
		if !filepath.IsAbs(program.Target) {
			return ErrInstallState
		}
		if program.Prev != "" {
			sources = append(sources, program.Prev)
		}
		archivePrograms = append(archivePrograms, backup.NewControlledProgram(program.Target, program.Prev))
	}
	if filepath.Dir(destination) != s.BackupRoot() || !slices.Equal(previous, sources) {
		return ErrInstallState
	}
	if err := archive.Save(ctx, destination, archivePrograms, databases, progress); err != nil {
		return err
	}
	if logf == nil {
		logf = log.Printf
	}
	if err := backup.RotateControlledBackups(s.BackupRoot(), destination); err != nil {
		logf("rotate controlled upgrade backups: %v", err)
	}
	// Reopen only after Save has verified stopped writers. Discard all
	// pre-backup snapshots and check unchanged tracks for direct startup too.
	migrations := make(map[string]cutoverDatabase, len(plan.changes))
	for _, target := range targets {
		change := plan.changeFor(target.Part)
		active, err := change.open(ctx, target, registry, release, compatibility)
		if err != nil {
			return err
		}
		defer active.database.Close()
		if len(active.steps) != 0 {
			migrations[change.Part] = active
		}
	}
	if len(migrations) != len(plan.changes) {
		return ErrInstallTransition
	}
	if err := s.markCutoverMayCommit(ctx, status); err != nil {
		return err
	}
	if mayCommit != nil {
		mayCommit()
	}
	for _, change := range plan.changes {
		m := migrations[change.Part]
		for i, unit := range m.steps {
			permission := AuthorizeMigration(m.database, unit, true)
			if i == len(m.steps)-1 {
				permission.final = &m.policy
			}
			started := time.Now()
			_, err := unit.Apply(ctx, m.database, permission)
			elapsed := time.Since(started)
			if err != nil {
				failure := fmt.Sprintf("%s/%s", change.Part, unit.ID())
				journalErr := s.recordCutoverFailure(id, failure)
				message := fmt.Sprintf("controlled migration %s failed after %s (recovery set %s, previous programs %q)", failure, elapsed, destination, previous)
				logf("%s", message)
				return errors.Join(fmt.Errorf("%s: %w", message, err), journalErr)
			}
			logf("controlled migration %s/%s committed in %s", change.Part, unit.ID(), elapsed)
		}
	}
	if err := s.RecordCommitted(id); err != nil {
		return errors.Join(err, s.RecordCommitUnknown(id))
	}
	return nil
}

func (c databaseChange) open(ctx context.Context, target backup.Target, registry Registry, release HubPolicy,
	compatibility func(db.MigrationTrack) db.CompatibilityPolicy) (cutoverDatabase, error) {
	var track db.MigrationTrack
	var sets db.Sets
	var from int64
	switch target.Part {
	case db.HubMigrationTrack().String():
		track, sets, from = db.HubMigrationTrack(), db.HubSet, release.rules.HubFrom
	case db.ManagerMigrationTrack().String():
		track, sets, from = db.ManagerMigrationTrack(), db.ManagerSet, release.rules.ManagerFrom
	default:
		return cutoverDatabase{}, ErrInstallState
	}
	d, err := db.Attach(ctx, target.URL, sets)
	if err != nil {
		return cutoverDatabase{}, err
	}
	policy := compatibility(track)
	steps, err := c.resolve(ctx, d, registry, policy, from)
	if err != nil {
		d.Close()
		return cutoverDatabase{}, err
	}
	return cutoverDatabase{database: d, policy: policy, steps: steps}, nil
}

func (c databaseChange) resolve(ctx context.Context, d *db.DB, registry Registry, policy db.CompatibilityPolicy, from int64) ([]MigrationUnit, error) {
	ledger, err := db.ReadMigrationLedger(ctx, d)
	if err != nil {
		return nil, err
	}
	steps, err := registry.ResolveMigrationRange(policy, from, ledger)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 && c.Part == "" {
		return nil, nil
	}
	live := ledger.Generation(policy.Track)
	to := live + int64(len(steps))
	if len(steps) == 0 || c.Part != policy.Track.String() || c.From != live || c.target() != to {
		return nil, fmt.Errorf("%w: %s candidate needs %d to %d, journal selects %d to %d", ErrInstallTransition, policy.Track, live, to, c.From, c.To)
	}
	identity, err := d.Identity(ctx)
	if err != nil {
		return nil, err
	}
	if identity != c.Identity {
		return nil, errors.New("configured database no longer matches the database admitted for cutover")
	}
	return steps, nil
}

func checkCommitBudget(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < minimumCommitBudget {
		return fmt.Errorf("controlled migration needs at least %s to commit: %w", minimumCommitBudget, context.DeadlineExceeded)
	}
	return nil
}
