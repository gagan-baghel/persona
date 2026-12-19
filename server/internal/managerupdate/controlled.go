package managerupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/secretkey"
	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/upgrade"
)

const controlledStartupWait = 5 * time.Minute

var errManagerBridge = errors.New("install the bridge release for the Manager and its launcher before upgrading across multiple generations")

var standaloneRegistry = upgrade.HubMigrationRegistry
var standaloneCompatibility = db.CurrentCompatibility
var standalonePublishedPolicy = upgrade.PublishedHubPolicy

// ManagerCutoverGeneration reads the Manager track from the authenticated package manifest.
func ManagerCutoverGeneration(declaration json.RawMessage) (int64, error) {
	return upgrade.ManagerPredecessor(declaration, nil)
}

func managerInstallState(dir string) upgrade.InstallState {
	return upgrade.InstallStateAt(dir).InLanguage(i18n.Terminal())
}

// selectManagerCutover is only used for an opted-in package or guardian. It binds the active, private database
// before the switch and checks the prerequisites again through ExecuteCutover after writers have stopped.
func selectManagerCutover(ctx context.Context, dir string, from int64, activeDatabase string) (upgrade.CutoverPlan, backup.Target, error) {
	var plan upgrade.CutoverPlan
	var target backup.Target
	if from == 0 {
		return plan, target, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := os.ReadFile(filepath.Join(dir, "manager.json"))
	if err != nil {
		return plan, target, err
	}
	var cfg struct {
		DatabaseURL string `json:"database_url"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return plan, target, err
	}
	target, err = backup.ControlledTarget("manager", cfg.DatabaseURL)
	if err != nil {
		return plan, target, err
	}
	database, err := db.AttachReadOnly(ctx, target.URL, db.ManagerSet)
	if err != nil {
		return plan, target, err
	}
	defer database.Close()
	if activeDatabase != "" {
		current, err := database.Identity(ctx)
		if err != nil || current != activeDatabase {
			return plan, target, errors.Join(errors.New("configured database changed while the previous Manager was serving"), err)
		}
	}
	ledger, err := db.ReadMigrationLedger(ctx, database)
	if err != nil {
		return plan, target, err
	}
	track := db.ManagerMigrationTrack()
	// The guardian and the package probe run the candidate's compiled catalog.
	// A serving worker (activeDatabase set) only knows its own release.
	if activeDatabase == "" {
		if _, err := standaloneRegistry().ResolveMigrationRange(standaloneCompatibility(track), from, ledger); err != nil {
			return plan, target, err
		}
	}
	if err := plan.Select(ctx, database, ledger, track, from); err != nil || plan.Empty() {
		return plan, target, err
	}
	if activeDatabase != "" && !plan.IncludesDatabase(track, activeDatabase) {
		return plan, target, errors.New("Manager database changed during selection")
	}
	if err := db.RequirePrivateManagerDatabase(ctx, database); err != nil {
		return plan, target, err
	}
	return plan, target, nil
}

func preflightManagerCutover(ctx context.Context, dir string, from int64, activeDatabase, program string) (upgrade.CutoverPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	plan, target, err := selectManagerCutover(ctx, dir, from, activeDatabase)
	if err != nil || plan.Empty() {
		return plan, err
	}
	if err := backup.CheckControlledClients(); err != nil {
		return plan, err
	}
	budget, err := backup.ControlledRestoreBudget(ctx, target)
	if err != nil {
		return plan, err
	}
	info, err := os.Stat(program)
	if err != nil {
		return plan, err
	}
	if !backup.ControlledBackupSpace(managerInstallState(dir).BackupRoot(), budget+info.Size()) {
		return plan, errors.New("insufficient space or permissions for the controlled Manager backup")
	}
	return plan, backup.CheckControlledSubscriptions(ctx, target)
}

// checkManagerChain runs in the verified package before the serving worker
// drains. Only the candidate knows its compiled catalog and final write window.
func checkManagerChain(ctx context.Context, dir string, out io.Writer) error {
	from, err := publishedManagerGeneration()
	if err != nil {
		return err
	}
	plan, _, err := selectManagerCutover(ctx, dir, from, "")
	if err != nil {
		return err
	}
	return plan.WriteManagerChainProof(out)
}

// The build string identifies the supervising process. Only a range-aware
// launcher passes it to workers. No build number implies a capability.
const chainLauncherEnv = "PERSONA_MANAGER_CHAIN_LAUNCHER"

func launcherIdentity(build update.Build) string {
	return fmt.Sprintf("%s/%d/%s", build.Version, build.Number, build.Commit)
}

func requireChainLauncher(dir string) error {
	var state developmentState
	found, err := update.Load(developmentStatePath(dir), &state)
	if err != nil {
		return err
	}
	if !found || state.Launcher == "" || state.Launcher != os.Getenv(chainLauncherEnv) {
		return errors.Join(errManagerBridge, errors.New("running launcher does not match the saved Manager launcher"))
	}
	return nil
}

// PreflightStandalone checks backup prerequisites and the shared retry deadline before the Manager stops.
func (i *DevelopmentImage) PreflightStandalone(ctx context.Context, dir string, active *db.DB) (bool, error) {
	if i.FromGeneration == 0 {
		return true, nil
	}
	if deferred, err := i.retryDeferred(dir, time.Now()); deferred || err != nil {
		return false, err
	}
	err := i.preflightStandalone(ctx, dir, active)
	if err != nil && ctx.Err() == nil {
		err = errors.Join(err, i.deferRetry(dir))
	}
	return err == nil, err
}

func (i *DevelopmentImage) preflightStandalone(ctx context.Context, dir string, active *db.DB) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	identity, err := active.Identity(ctx)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		exe = "/proc/self/exe" // the program running now, even if the launcher changed on disk
	}
	plan, err := preflightManagerCutover(ctx, dir, i.FromGeneration, identity, exe)
	if err != nil {
		return err
	}
	if plan.ManagerChain() {
		if os.Getenv(workerEnv) != "" {
			if err := requireChainLauncher(dir); err != nil {
				return err
			}
		}
		if err := i.check(dir); err != nil {
			return err
		}
		if err := plan.VerifyManagerChain(ctx, i.binary(dir), dir); err != nil {
			return errors.Join(errManagerBridge, err)
		}
		i.CheckedChain = true
	}
	i.ActiveDatabase = identity
	return nil
}

func beginManagerCutover(dir string, plan upgrade.CutoverPlan, build update.Build, from, path, sum string, previous update.Swapped) (upgrade.AttemptID, error) {
	state := managerInstallState(dir)
	candidate := upgrade.NewCandidateID()
	intent, err := upgrade.NewSwitchIntent(candidate, state.BackupPath(candidate, time.Now()), plan.Parts(), []string{previous.Prev})
	if err != nil {
		return upgrade.AttemptID{}, err
	}
	return state.Begin(intent.WithCutover(plan, build.Number).WithStandaloneManager(from, build, path, sum, previous.Target))
}

func executableMatchesManager(build update.Build, intent upgrade.SwitchIntent) bool {
	path := intent.ManagerProgramPath()
	if path == "" || !intent.IsCutoverBuild(build.Number) {
		return false
	}
	exe, err := os.Executable()
	if err != nil || !sameProgram(exe, path) {
		return false
	}
	sum, err := hashFile(exe)
	return err == nil && intent.MatchesManagerProgram(build, path, sum)
}

func sameProgram(a, b string) bool {
	if a == b {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}

// AdmitManagerStartup runs before provisioning, moving configuration, or opening a writable Manager store.
// A true result means the configured database is the admitted active database and must be used as it is.
func AdmitManagerStartup(ctx context.Context, dir string, build update.Build, url string) (bool, error) {
	state := managerInstallState(dir)
	status, err := state.Inspect()
	if err != nil || status.Phase() == upgrade.NoAttempt() {
		return false, err
	}
	if status.Phase() != upgrade.Quiesced() || !executableMatchesManager(build, status.Intent()) {
		return false, state.ManagerRecoveryError()
	}
	plan := status.Intent().Cutover()
	if err := checkManagerHandoff(plan); err != nil {
		return false, err
	}
	if plan.ManagerChain() && privateManagerCandidate(dir, status.Intent()) {
		if err := requireChainLauncher(dir); err != nil {
			return false, err
		}
	}
	from, to := status.Intent().ManagerVersions()
	archive, err := backup.NewManagerControlledBackup(dir, from, to, developmentStatePath(dir), i18n.Terminal())
	if err != nil {
		return false, err
	}
	database, err := backup.ControlledTarget(db.ManagerMigrationTrack().String(), url)
	if err != nil {
		return false, err
	}
	_, _, previous := status.Intent().RecoveryMaterial()
	if len(previous) != 1 {
		return false, state.ManagerRecoveryError()
	}
	target := status.Intent().ManagerPreviousTarget()
	if target == "" {
		if privateManagerCandidate(dir, status.Intent()) {
			// Older package intents omitted the installed launcher's path. Its supervisor can safely roll back.
			return false, state.ManagerRecoveryError()
		}
		target = status.Intent().ManagerProgramPath()
	}
	programs := []update.Swapped{{Target: target, Prev: previous[0]}}
	// The cutover belongs to the candidate process, beyond the request and Hub connection that authorized the
	// package. Its supervisor can still stop it and claim rollback before it acquires may_commit.
	ctx, cancel := context.WithTimeout(ctx, controlledStartupWait-upgrade.CutoverStartupReserve)
	defer cancel()
	if err := state.ExecuteCutover(ctx, status.AttemptID(), plan.BindManagerTarget(standaloneRegistry()), standalonePublishedPolicy, standaloneCompatibility, []backup.Target{database}, archive, programs, nil, nil, nil); err != nil {
		return false, fmt.Errorf("standalone Manager cutover: %w", err)
	}
	return true, nil
}

func publishedManagerGeneration() (int64, error) {
	return upgrade.ManagerPredecessor(standalonePublishedPolicy())
}

func checkManagerHandoff(plan upgrade.CutoverPlan) error {
	from, err := publishedManagerGeneration()
	if err != nil {
		return err
	}
	if err := plan.CheckManagerHandoff(from); err != nil {
		return errors.Join(errManagerBridge, err)
	}
	return nil
}

func blockManagerRollback(state upgrade.InstallState, id upgrade.AttemptID, cause error) error {
	status, err := state.Inspect()
	if err == nil && status.AttemptID() == id && status.Phase() == upgrade.Committed() {
		err = state.RecordManagerStartupFailure(id)
	}
	return errors.Join(state.ManagerRecoveryError(), cause, err)
}

type managerCutover struct {
	state upgrade.InstallState
	id    upgrade.AttemptID
}

func (c managerCutover) active() bool { return c.id != (upgrade.AttemptID{}) }

func developmentBuild(image *DevelopmentImage) update.Build {
	return update.Build{Version: image.Target.Version, Commit: image.Target.Commit, Number: image.Target.Build}
}

func prepareDevelopmentCutover(ctx context.Context, dir string, launcher update.Build, s *developmentState, candidate *DevelopmentImage) (managerCutover, error) {
	var cutover managerCutover
	if candidate.ActiveDatabase == "" {
		return cutover, errors.New("package cutover requires the active Manager database identity")
	}
	plan, _, err := selectManagerCutover(ctx, dir, candidate.FromGeneration, candidate.ActiveDatabase)
	if err != nil || plan.Empty() {
		return cutover, err
	}
	unlock, err := acquire(filepath.Join(dir, ".manager-update.lock"))
	if err != nil {
		return cutover, err
	}
	defer unlock()
	if _, err := os.Lstat(activePath(Plan{Dir: dir})); !errors.Is(err, os.ErrNotExist) {
		return cutover, errors.New("another Manager service update is active")
	}
	if err := candidate.check(dir); err != nil {
		return cutover, err
	}
	if plan.ManagerChain() {
		if !candidate.CheckedChain || s.Launcher != launcherIdentity(launcher) {
			return cutover, errManagerBridge
		}
		// The first trial from an installed service has no saved worker yet.
		if s.Current == nil {
			if err := writeJSON(developmentStatePath(dir), s); err != nil {
				return cutover, err
			}
		}
	}
	from := launcher.Version
	var previous update.Swapped
	if current := s.Current; current != nil {
		if err := current.check(dir); err != nil {
			return cutover, err
		}
		from = current.Target.Version
		previous = update.Swapped{Target: current.binary(dir), Prev: current.binary(dir)}
	} else {
		exe, replaced, err := installedManagerPreimage(ctx, launcher)
		if err != nil {
			return cutover, err
		}
		if replaced {
			// If the Hub already swapped the installed launcher, a later service restart must also know which
			// private image can still serve the predecessor database.
			target := devicewire.DevelopmentBuild(launcher.Commit, launcher.Version, launcher.Number)
			if !target.Valid() {
				target = devicewire.PublishedBuild(launcher.Commit, launcher.Version, launcher.Number)
			}
			if target.Version == candidate.Target.Version {
				return cutover, errors.New("a Manager cutover requires unique published versions")
			}
			s.Current, err = StageDevelopment(dir, exe, target)
			if err != nil {
				return cutover, err
			}
			s.RequiresCurrent = true
			if err := writeJSON(developmentStatePath(dir), s); err != nil {
				return cutover, err
			}
			previous = update.Swapped{Target: s.Current.binary(dir), Prev: s.Current.binary(dir)}
		} else {
			installed, err := os.Executable()
			if err != nil {
				return cutover, err
			}
			preimage, err := os.MkdirTemp(filepath.Dir(candidate.binary(dir)), "previous-")
			if err != nil {
				return cutover, err
			}
			previous = update.Swapped{Target: installed, Prev: filepath.Join(preimage, "persona-manager")}
			if err := copyExclusive(exe, previous.Prev); err != nil {
				return cutover, err
			}
			if err := secretkey.SyncDir(filepath.Dir(preimage)); err != nil {
				return cutover, err
			}
		}
	}
	for _, path := range []string{developmentDir(dir), filepath.Dir(developmentDir(dir))} {
		if err := secretkey.SyncDir(path); err != nil {
			return cutover, err
		}
	}
	id, err := beginManagerCutover(dir, plan, developmentBuild(candidate), from, candidate.binary(dir), candidate.SHA256, previous)
	if err != nil {
		return cutover, err
	}
	cutover = managerCutover{managerInstallState(dir), id}
	// run and the old worker have both returned. Their shutdown writes and database close precede this receipt.
	if err := cutover.state.MarkQuiesced(id); err != nil {
		return cutover, err
	}
	return cutover, nil
}

func installedManagerPreimage(ctx context.Context, build update.Build) (string, bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	if runtime.GOOS == "linux" {
		const running = "/proc/self/exe"
		if here, err := os.Stat(running); err == nil {
			installed, _ := os.Stat(exe)
			return running, !os.SameFile(here, installed), nil
		}
	}
	for _, path := range []string{exe, exe + ".prev"} {
		output, err := update.BuildOf(ctx, path)
		version, detail, _ := strings.Cut(output, "\n")
		if err == nil && version == build.Version && strings.HasSuffix(detail, fmt.Sprintf(", build %d", build.Number)) {
			return path, path != exe, nil
		}
	}
	return "", false, errors.New("could not locate the verified previous Manager program")
}

func (c managerCutover) confirmable() error {
	if !c.active() {
		return nil
	}
	status, err := c.state.Inspect()
	if err != nil || status.AttemptID() != c.id || status.Phase() != upgrade.Committed() {
		return errors.Join(c.state.ManagerRecoveryError(), err)
	}
	return nil
}

func (c managerCutover) crossedCommitBoundary() bool {
	status, err := c.state.Inspect()
	return err == nil && status.AttemptID() == c.id && status.BlocksRollback()
}

func (c *managerCutover) resolve() error {
	if !c.active() {
		return nil
	}
	if err := c.state.Resolve(c.id); err != nil {
		return err
	}
	c.id = upgrade.AttemptID{}
	return nil
}

func (c managerCutover) rollbackUnconfirmed() error {
	if err := c.state.RollbackPrograms(c.id.String(), func() error { return nil }); err != nil {
		return blockManagerRollback(c.state, c.id, err)
	}
	return nil
}

func privateManagerCandidate(dir string, intent upgrade.SwitchIntent) bool {
	path := intent.ManagerProgramPath()
	return filepath.Base(path) == "persona-manager" && filepath.Dir(filepath.Dir(path)) == developmentDir(dir)
}

// developmentRecoveryPending distinguishes a package attempt from an installed launchd candidate before the
// package launcher can fall through to its own (possibly incompatible) service image.
func developmentRecoveryPending(dir string, build update.Build) (packageRecovery, installedCandidate bool, err error) {
	state := managerInstallState(dir)
	status, err := state.Inspect()
	if err != nil || status.Phase() == upgrade.NoAttempt() {
		return false, false, err
	}
	if privateManagerCandidate(dir, status.Intent()) {
		return true, false, nil
	}
	if status.Phase() == upgrade.Quiesced() {
		if executableMatchesManager(build, status.Intent()) {
			return false, true, nil
		}
	}
	return false, false, state.ManagerRecoveryError()
}

// recoverDevelopmentCutover is called under the launcher lock, after the parent that owned the trial has exited.
func recoverDevelopmentCutover(dir string, s developmentState) error {
	state := managerInstallState(dir)
	status, err := state.Inspect()
	if err != nil || status.Phase() == upgrade.NoAttempt() {
		return err
	}
	if !privateManagerCandidate(dir, status.Intent()) {
		return state.ManagerRecoveryError()
	}
	c := managerCutover{state, status.AttemptID()}
	if current := s.Current; s.RequiresCurrent && current != nil && status.Phase() == upgrade.Committed() &&
		status.Intent().MatchesManagerProgram(developmentBuild(current), current.binary(dir), current.SHA256) && current.check(dir) == nil {
		return c.resolve() // a prior supervisor durably promoted this compatible worker
	}
	return c.rollbackUnconfirmed()
}
