package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// ControlledTarget uses host PostgreSQL tools and the same address as the active database handle.
func ControlledTarget(part, url string) (Target, error) { return makeTarget(part, url, "", "") }

// ControlledDatabase binds a dump target to the verified identity and transition of its live database.
type ControlledDatabase struct {
	target   Target
	identity string
	from, to int64
}

func NewControlledDatabase(target Target, identity string, from, to int64) ControlledDatabase {
	return ControlledDatabase{target, identity, from, to}
}

// ControlledProgram names a saved preimage and its restore target. An empty source means the target was absent.
type ControlledProgram struct{ target, source string }

func NewControlledProgram(target, source string) ControlledProgram {
	return ControlledProgram{target, source}
}

// ControlledBackup holds the recovery material for one stopped cutover, relative to the installation home.
type ControlledBackup struct {
	home, destination      string
	fromVersion, toVersion string
	files                  []string
	lang                   i18n.Lang
	standalone             bool
}

func NewControlledBackup(home, fromVersion, toVersion string, files []string, lang i18n.Lang) ControlledBackup {
	return ControlledBackup{home: home, fromVersion: fromVersion, toVersion: toVersion, files: slices.Clone(files), lang: lang}
}

// NewManagerControlledBackup collects the standalone Manager's private configuration and keys.
func NewManagerControlledBackup(home, fromVersion, toVersion, packageState string, lang i18n.Lang) (ControlledBackup, error) {
	files := []string{filepath.Join(home, "manager.json"), filepath.Join(home, "hub.json")}
	for _, name := range managerconf.OwnFiles {
		files = append(files, filepath.Join(home, name))
	}
	key := filepath.Join(home, managerconf.SecretKey)
	next, err := filepath.Glob(secretkey.NextGlob(key))
	if err != nil {
		return ControlledBackup{}, err
	}
	files = append(files, secretkey.PrevPath(key))
	files = append(files, packageState)
	archive := NewControlledBackup(home, fromVersion, toVersion, append(files, next...), lang)
	archive.standalone = true
	return archive, nil
}

// NewHubControlledBackup collects the Hub's recovery material and the local built-in Manager's own files.
func NewHubControlledBackup(home, fromVersion, toVersion string, builtin bool, lang i18n.Lang) (ControlledBackup, error) {
	files := []string{filepath.Join(home, "hub.json"), filepath.Join(home, "docker", "db-password")}
	keys := []string{filepath.Join(home, managerconf.SecretKey)}
	if builtin {
		files = append(files, managerconf.DefaultFile(home))
		for _, name := range managerconf.OwnFiles {
			files = append(files, filepath.Join(managerconf.DefaultDir(home), name), filepath.Join(home, name))
		}
		keys = append(keys, filepath.Join(managerconf.DefaultDir(home), managerconf.SecretKey))
	}
	for _, key := range keys {
		next, err := filepath.Glob(secretkey.NextGlob(key))
		if err != nil {
			return ControlledBackup{}, err
		}
		files = append(files, key, secretkey.PrevPath(key))
		files = append(files, next...)
	}
	slices.Sort(files)
	return NewControlledBackup(home, fromVersion, toVersion, slices.Compact(files), lang), nil
}

type controlledManifest struct {
	Format           int                  `json:"format"`
	Created          time.Time            `json:"created_at"`
	FromVersion      string               `json:"from_version"`
	ToVersion        string               `json:"to_version"`
	Databases        []controlledDatabase `json:"databases"`
	Files            []FileEntry          `json:"files"`
	AbsentRuntime    []string             `json:"absent_runtime,omitempty"`
	PreviousPrograms []string             `json:"previous_programs"`
	Programs         []controlledProgram  `json:"programs"`
	NextSteps        []string             `json:"next_steps"`
}

// Path refers to a checksummed member in Files. An empty path means the target did not exist before the switch.
type controlledProgram struct {
	Path   string `json:"path,omitempty"`
	Target string `json:"target"`
}

type controlledDatabase struct {
	Part           string `json:"part"`
	Identity       string `json:"identity"`
	FromGeneration int64  `json:"from_generation"`
	ToGeneration   int64  `json:"to_generation"`
	Dump           string `json:"dump"`
	Connection     string `json:"connection"`
	ParkedDatabase string `json:"parked_database"`
	ParkCommand    string `json:"park_command"`
	RestoreCommand string `json:"restore_command"`
}

// Save verifies that every affected database is stopped, then publishes the complete backup with one rename.
// The caller holds the backup-directory lock and owns writer admission until the candidate commits or the installer claims rollback.
func (a ControlledBackup) Save(ctx context.Context, destination string, programs []ControlledProgram, databases []ControlledDatabase, progress func(percent int)) error {
	a.destination = destination
	if len(databases) == 0 {
		return errors.New("controlled backup requires an affected database")
	}
	if err := CheckControlledClients(); err != nil {
		return err
	}
	root := filepath.Dir(a.destination)
	if err := PrepareControlledBackupRoot(root); err != nil {
		return err
	}
	if err := removeAbandonedControlledBackups(root); err != nil {
		return err
	}
	b := newPostgresBackend()
	maintenance := make([]string, len(databases))
	var budget int64
	for i, d := range databases {
		conn, err := b.admin(ctx, d.target, d.target.Database)
		if err != nil {
			return err
		}
		maintenance[i] = conn.Config().Database
		size, err := restoreBudgetOn(ctx, conn, d.target.Database)
		closeConn(ctx, conn)
		if err != nil {
			return err
		}
		budget += size
	}
	for _, program := range programs {
		if program.source == "" {
			continue
		}
		info, err := os.Stat(program.source)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return fmt.Errorf("previous program %s is not executable", filepath.Base(program.target))
		}
		budget += info.Size()
	}
	if !controlledBackupSpace(root, budget) {
		return errors.New("insufficient space or permissions for the controlled backup")
	}
	if err := checkControlledWriters(ctx, b, databases); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(root, ".partial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	m := controlledManifest{Format: 1, Created: time.Now().UTC(), FromVersion: a.fromVersion, ToVersion: a.toVersion,
		NextSteps: a.recoverySteps()}
	for i, program := range programs {
		entry := controlledProgram{Target: program.target}
		if program.source != "" {
			name := filepath.Join("programs", fmt.Sprintf("%d-%s", i+1, filepath.Base(program.target)))
			if err := copyFile(program.source, filepath.Join(staging, name)); err != nil {
				return fmt.Errorf("archive previous program %s: %w", filepath.Base(program.target), err)
			}
			entry.Path = filepath.ToSlash(name)
			m.PreviousPrograms = append(m.PreviousPrograms, filepath.Join(a.destination, name))
		}
		m.Programs = append(m.Programs, entry)
	}
	for i, d := range databases {
		entry, err := a.dump(ctx, b, d, staging, maintenance[i], i+1)
		if err != nil {
			return err
		}
		m.Databases = append(m.Databases, entry)
		if progress != nil {
			progress((i + 1) * 90 / len(databases))
		}
	}
	m.AbsentRuntime, err = a.copyMaterial(staging)
	if err != nil {
		return err
	}
	m.Files, err = manifestFiles(staging)
	if err != nil {
		return err
	}
	if err := writeControlledFile(filepath.Join(staging, manifestPath), func(w io.Writer) error {
		e := json.NewEncoder(w)
		e.SetIndent("", "  ")
		return e.Encode(m)
	}); err != nil {
		return err
	}
	if err := checkControlledWriters(ctx, b, databases); err != nil {
		return err
	}
	if err := filepath.WalkDir(staging, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return secretkey.SyncDir(path)
		}
		return err
	}); err != nil {
		return err
	}
	if err := os.Rename(staging, a.destination); err != nil {
		return err
	}
	if err := secretkey.SyncDir(root); err != nil {
		return err
	}
	if progress != nil {
		progress(100)
	}
	return nil
}

func PrepareControlledBackupRoot(root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if err := checkControlledBackupRoot(root); err != nil {
		return err
	}
	return secretkey.SyncDir(filepath.Dir(root))
}

func checkControlledBackupRoot(root string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return errors.New("controlled backup directory must be private (0700)")
	}
	return nil
}

// Only the process holding the directory lock can stage a backup here. Any staging directory already
// present when that process starts work was abandoned before publication.
func removeAbandonedControlledBackups(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	removed := false
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".partial-") {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
			return fmt.Errorf("remove abandoned controlled backup: %w", err)
		}
		removed = true
	}
	if removed {
		return secretkey.SyncDir(root)
	}
	return nil
}

func checkControlledWriters(ctx context.Context, b *postgresBackend, databases []ControlledDatabase) error {
	for _, d := range databases {
		if err := b.Quiesced(ctx, d.target, d.target.Database, false); err != nil {
			return err
		}
	}
	return nil
}

func (a ControlledBackup) dump(ctx context.Context, b *postgresBackend, d ControlledDatabase, staging, maintenance string, index int) (controlledDatabase, error) {
	name := fmt.Sprintf("db-%d", index)
	dump := name + ".dump"
	conn, err := b.connect(ctx, d.target, d.target.Database)
	if err != nil {
		return controlledDatabase{}, err
	}
	err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		identity, err := db.SnapshotIdentity(ctx, tx)
		if err != nil {
			return err
		}
		if identity != d.identity {
			return errors.New("backup database is different from the verified active database")
		}
		if a.standalone {
			if err := db.RequirePrivateManagerDatabase(ctx, tx); err != nil {
				return err
			}
		}
		var snapshot string
		if err := tx.QueryRow(ctx, `SELECT pg_export_snapshot()`).Scan(&snapshot); err != nil {
			return err
		}
		// pg_dump must import this snapshot, so a different server selected by libpq cannot produce the archive.
		return writeControlledFile(filepath.Join(staging, dump), func(w io.Writer) error {
			return b.runClient(ctx, d.target, d.target.Database, nil, w, "pg_dump", "--no-password", "--format=custom", "--snapshot="+snapshot)
		})
	})
	closeConn(ctx, conn)
	if err != nil {
		return controlledDatabase{}, err
	}
	dumpInfo, err := os.Stat(filepath.Join(staging, dump))
	if err != nil || dumpInfo.Size() == 0 {
		return controlledDatabase{}, errors.New("pg_dump did not produce an archive")
	}
	connection := name + "-restore.env"
	if err := a.restoreEnvironment(d.target, staging, maintenance, connection); err != nil {
		return controlledDatabase{}, err
	}
	parked := fmt.Sprintf("persona_recovery_%s_%d", filepath.Base(a.destination), index)
	if len(parked) > 63 {
		parked = parked[len(parked)-63:]
	}
	park := "ALTER DATABASE " + pgx.Identifier{d.target.Database}.Sanitize() + " RENAME TO " + pgx.Identifier{parked}.Sanitize()
	system, _, _ := strings.Cut(d.identity, "/")
	verify := "SELECT 1 / (system_identifier::text = '" + system + "')::int FROM pg_control_system()"
	return controlledDatabase{Part: d.target.Part, Identity: d.identity, FromGeneration: d.from, ToGeneration: d.to,
		Dump: dump, Connection: connection, ParkedDatabase: parked,
		ParkCommand:    a.restoreCommand(connection, "psql -X --no-password --set=ON_ERROR_STOP=1 --command="+quoteShell(verify)+" --command="+quoteShell(park)),
		RestoreCommand: a.restoreCommand(connection, "pg_restore --no-password --create --exit-on-error --dbname="+maintenance+" "+quoteShell(filepath.Join(a.destination, dump))),
	}, nil
}

func (a ControlledBackup) restoreCommand(connection, command string) string {
	return `env -i PATH="$PATH" HOME="$HOME" sh -c ` + quoteShell(`. `+quoteShell(filepath.Join(a.destination, connection))+` && exec `+command)
}

func (a ControlledBackup) restoreEnvironment(target Target, staging, maintenance, connection string) error {
	env := clientEnvironment(target, maintenance, false)
	if passwords := tlsKeyPasswords(target.URL); len(passwords) != 0 && passwords[0] != "" {
		service, cleanup, err := clientServiceFile(target)
		if err != nil {
			return err
		}
		defer cleanup()
		_, source, _ := strings.Cut(service[0], "=")
		name := connection + ".pg_service.conf"
		if err := copyFile(source, filepath.Join(staging, name)); err != nil {
			return err
		}
		env = append(env, "PGSERVICEFILE="+filepath.Join(a.destination, name), service[1])
	}
	return writeControlledFile(filepath.Join(staging, connection), func(w io.Writer) error {
		for _, setting := range env {
			key, value, _ := strings.Cut(setting, "=")
			if _, err := fmt.Fprintf(w, "export %s=%s\n", key, quoteShell(value)); err != nil {
				return err
			}
		}
		return nil
	})
}

func quoteShell(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func (a ControlledBackup) copyMaterial(staging string) ([]string, error) {
	var absent []string
	for _, path := range a.files {
		rel, err := filepath.Rel(a.home, path)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, errors.New("controlled backup material must be inside the installation home")
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			absent = append(absent, filepath.ToSlash(rel))
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("controlled backup material is not a regular file: %s", path)
		}
		in, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		out := filepath.Join(staging, "runtime", rel)
		err = writeControlledFile(out, func(w io.Writer) error { _, err := io.Copy(w, in); return err })
		in.Close()
		if err != nil {
			return nil, err
		}
	}
	return absent, nil
}

func writeControlledFile(path string, write func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(write(f), f.Sync(), f.Close())
	return errors.Join(err, secretkey.SyncDir(dir))
}

// CheckControlledClients requires local tools. A container fallback could address a different database server.
func CheckControlledClients() error {
	for _, name := range []string{"pg_dump", "pg_restore", "psql"} {
		if _, err := exec.LookPath(name); err != nil {
			return err
		}
	}
	return nil
}

// RotateControlledBackups keeps the newest three published snapshots and the unfinished attempt's recovery set.
// Its timestamp can predate all three if the clock moved backwards.
func RotateControlledBackups(root, active string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	keep := 3
	for _, entry := range slices.Backward(entries) {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "snapshot-") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, manifestPath)); err != nil {
			continue
		}
		if keep > 0 {
			keep--
		} else if dir != filepath.Clean(active) {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return secretkey.SyncDir(root)
}

func (a ControlledBackup) recoverySteps() []string {
	stop, retire := "upgrade-recovery.stop_writers", "upgrade-recovery.retire_attempt"
	if a.standalone {
		stop, retire = "upgrade-recovery.stop_standalone_writers", "upgrade-recovery.retire_standalone_attempt"
	}
	return []string{
		i18n.T(a.lang, stop),
		i18n.T(a.lang, "upgrade-recovery.verify_snapshot"),
		i18n.T(a.lang, "upgrade-recovery.park_and_restore"),
		i18n.T(a.lang, "upgrade-recovery.restore_programs"),
		i18n.T(a.lang, retire),
	}
}
