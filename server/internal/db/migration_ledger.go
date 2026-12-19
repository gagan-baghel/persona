package db

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MigrationTrack is the owner of a migration history and data generation.
// Track names leave room for independent module:<id> histories.
type MigrationTrack struct{ part string }

func HubMigrationTrack() MigrationTrack     { return MigrationTrack{"hub"} }
func ManagerMigrationTrack() MigrationTrack { return MigrationTrack{"manager"} }
func (t MigrationTrack) String() string     { return t.part }

// BaselineGeneration is the data generation of databases with only additive migrations.
const BaselineGeneration = 1

// GenerationRange is an inclusive range of data generations a build supports.
type GenerationRange struct{ Min, Max int64 }

func (r GenerationRange) valid() bool             { return r.Min >= BaselineGeneration && r.Min <= r.Max }
func (r GenerationRange) includes(gen int64) bool { return r.Min <= gen && gen <= r.Max }

// CompatibilityPolicy declares the read and write support of a build for one track. RequiredMigrations names
// specific additive milestones by filename. A later migration number alone cannot satisfy a milestone.
// On an empty database the build's migration files must establish the layout for Write.Min.
type CompatibilityPolicy struct {
	Track              MigrationTrack
	Read, Write        GenerationRange
	RequiredMigrations []string
}

// SupportsWritesAt checks both generation windows. Ledger classification also checks required milestones.
func (p CompatibilityPolicy) SupportsWritesAt(generation int64) bool {
	return p.Read.includes(generation) && p.Write.includes(generation)
}

// CompatibilityStatus gives the reason for a compatibility verdict. String returns its stable code.
type CompatibilityStatus struct{ code string }

func (s CompatibilityStatus) String() string { return s.code }

// Compatibility describes one track in a read snapshot. Writable requires Readable. LatestMigration is the
// greatest applied ordinary migration number (zero if absent). For a fresh database, Generation is what the
// build would initialize. An initialized database reports the generation being evaluated.
type Compatibility struct {
	Status             CompatibilityStatus
	Readable, Writable bool
	Generation         int64
	LatestMigration    int64
	MissingMigrations  []string
}

// MigrationReceipt records a generation established by a controlled transition or a fresh installation.
type MigrationReceipt struct {
	Track      MigrationTrack
	UnitID     string
	Generation int64
}

// Controlled receipts share the ledger's index, in a separate part namespace with negative versions. Every SQL
// migration number is nonnegative. Its filename and historical renumbering use the ordinary namespace.
const upgradePrefix = "upgrade:"
const freshInstallReceiptID = "fresh-install"

// IsFreshInstallReceipt identifies the synthetic baseline recorded by older fresh installs.
func (r MigrationReceipt) IsFreshInstallReceipt() bool { return r.UnitID == freshInstallReceiptID }

// MigrationLedger is a read snapshot of the database's ordinary migration records and controlled receipts.
type MigrationLedger struct {
	records      schemaRecords
	receipts     map[MigrationTrack][]MigrationReceipt
	hasPart      bool
	hasRelations bool
	schema       string
}

// ReadMigrationLedger inspects an attached database using one repeatable-read, read-only transaction. The catalog
// distinguishes a missing ledger from an unreadable one and sees user relations the role cannot select.
func ReadMigrationLedger(ctx context.Context, d *DB) (MigrationLedger, error) {
	var ledger MigrationLedger
	err := ReadSnapshot(ctx, d, func(tx pgx.Tx) error {
		var err error
		ledger, err = readMigrationLedger(ctx, tx)
		return err
	})
	if err != nil {
		return MigrationLedger{}, err
	}
	return ledger, nil
}

func readMigrationLedger(ctx context.Context, tx pgx.Tx) (MigrationLedger, error) {
	layout, err := readMigrationLayout(ctx, tx)
	if err != nil {
		return MigrationLedger{}, err
	}
	ledger, err := layout.read(ctx, tx)
	if err == nil {
		ledger.normalizeRenumbered()
	}
	return ledger, err
}

type migrationLayout struct {
	schema                               string
	exists, hasPart, hasRelations, split bool
}

func (l migrationLayout) relation() string {
	return pgx.Identifier{l.schema, "schema_migrations"}.Sanitize()
}

// Ordinary migrations use unqualified SQL. Put the ledger's schema first so a migration cannot
// create an empty table that hides an existing one in that schema.
func (l migrationLayout) useMigrationSchema(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_catalog.set_config('search_path',
		pg_catalog.quote_ident($1) || ', ' || pg_catalog.current_setting('search_path'), true)
		WHERE pg_catalog.current_schema() IS DISTINCT FROM $1`, l.schema)
	return err
}

// The catalog read also checks whether the ledger needs any DDL. A current Hub uses the same catalog and
// ledger reads for compatibility and migration, under the lock that serializes both kinds of migration.
func readMigrationLayout(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (migrationLayout, error) {
	var layout migrationLayout
	var deniedSchema *string
	var multiple, rowSecurity bool
	// Use PostgreSQL's resolver for the ledger and check the configured path as well. PostgreSQL
	// skips schemas without USAGE, which could otherwise conceal a ledger from the compatibility check.
	err := q.QueryRow(ctx, `WITH path AS (
			SELECT CASE WHEN left(entry[1], 1) = '"'
				THEN replace(substr(entry[1], 2, length(entry[1]) - 2), '""', '"')
				ELSE lower(entry[1]) END AS name, position
			FROM pg_catalog.regexp_matches(pg_catalog.current_setting('search_path'),
				'(?:^|,)[[:space:]]*("(?:[^"]|"")*"|[^,[:space:]]+)', 'g') WITH ORDINALITY AS p(entry, position)
		), configured AS (
			SELECT n.oid, path.position FROM path JOIN pg_catalog.pg_namespace n ON CASE path.name
				WHEN '$user' THEN n.nspname = current_user
				WHEN 'pg_temp' THEN n.oid = pg_catalog.pg_my_temp_schema()
				ELSE n.nspname = path.name::pg_catalog.name END
		), ledgers AS (
			SELECT c.oid, c.relnamespace, n.nspname FROM pg_catalog.pg_class c
			JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relname = 'schema_migrations' AND (
				c.relnamespace IN (SELECT oid FROM configured) OR n.nspname = ANY(pg_catalog.current_schemas(true)))
		)
		SELECT n.nspname, coalesce(
				CASE WHEN NOT pg_catalog.has_schema_privilege(n.oid, 'USAGE') THEN n.nspname END,
				(SELECT nspname FROM ledgers WHERE NOT pg_catalog.has_schema_privilege(relnamespace, 'USAGE') LIMIT 1)),
			(SELECT count(*) > 1 FROM ledgers), ledger.oid IS NOT NULL,
			EXISTS (SELECT FROM pg_catalog.pg_attribute WHERE attrelid = ledger.oid AND attname = 'part' AND attnum > 0 AND NOT attisdropped),
			coalesce(ledger.relrowsecurity, false),
			EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
				WHERE left(n.nspname, 3) <> 'pg_' AND n.nspname <> 'information_schema'
				AND c.relkind IN ('r', 'p', 'f', 'v', 'm', 'S') AND c.oid IS DISTINCT FROM ledger.oid),
			coalesce(ledger.relkind = 'r'
				AND EXISTS (SELECT FROM pg_catalog.pg_attribute WHERE attrelid = ledger.oid AND attname = 'part' AND attnum > 0 AND NOT attisdropped)
				AND EXISTS (SELECT FROM pg_catalog.pg_attribute WHERE attrelid = ledger.oid AND attname = 'version' AND atttypid = 'bigint'::pg_catalog.regtype)
				AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid = ledger.oid AND conname = 'schema_migrations_pkey')
				AND EXISTS (SELECT FROM pg_catalog.pg_class WHERE relnamespace = n.oid AND relname = 'schema_migrations_version_part'), false)
		FROM (SELECT pg_catalog.to_regclass('schema_migrations') AS oid) resolved
		LEFT JOIN pg_catalog.pg_class ledger ON ledger.oid = resolved.oid
		JOIN pg_catalog.pg_namespace n ON n.oid = coalesce(ledger.relnamespace,
			(SELECT oid FROM configured ORDER BY position LIMIT 1))`).
		Scan(&layout.schema, &deniedSchema, &multiple, &layout.exists, &layout.hasPart, &rowSecurity, &layout.hasRelations, &layout.split)
	if errors.Is(err, pgx.ErrNoRows) {
		return migrationLayout{}, errors.New("migration ledger: no target schema in search_path")
	}
	if err != nil {
		return migrationLayout{}, fmt.Errorf("inspect migration ledger: %w", err)
	}
	if deniedSchema != nil {
		return migrationLayout{}, fmt.Errorf("migration ledger: missing USAGE on schema %q in search_path", *deniedSchema)
	}
	if multiple {
		return migrationLayout{}, errors.New("migration ledger: multiple schema_migrations relations in search_path")
	}
	if rowSecurity {
		return migrationLayout{}, errors.New("migration ledger uses row security")
	}
	return layout, nil
}

func (l migrationLayout) read(ctx context.Context, q schemaQuerier) (MigrationLedger, error) {
	ledger := MigrationLedger{records: schemaRecords{}}
	if l.exists {
		var err error
		ledger, err = readSchemaRecords(ctx, q, l.hasPart, l.relation())
		if err != nil {
			return MigrationLedger{}, err
		}
	}
	ledger.hasRelations, ledger.schema = l.hasRelations, l.schema
	return ledger, nil
}

type schemaQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readSchemaRecords(ctx context.Context, q schemaQuerier, hasPart bool, relation string) (MigrationLedger, error) {
	owner := "part"
	if !hasPart {
		owner = "NULL::text"
	}
	rows, err := q.Query(ctx, "SELECT version, name, "+owner+" FROM "+relation)
	if err != nil {
		return MigrationLedger{}, fmt.Errorf("read schema_migrations: %w", err)
	}
	l := MigrationLedger{records: schemaRecords{}, hasPart: hasPart}
	var version int64
	var r schemaRecord
	_, err = pgx.ForEachRow(rows, []any{&version, &r.name, &r.part}, func() error {
		part, receipt := strings.CutPrefix(r.part.String, upgradePrefix)
		if !r.part.Valid || !receipt {
			l.records[version] = append(l.records[version], r)
			return nil
		}
		id, ok := strings.CutPrefix(r.name, upgradePrefix)
		if version >= -BaselineGeneration || version == math.MinInt64 || part == "" || !ok || id == "" {
			return errors.New("invalid controlled migration receipt")
		}
		track := MigrationTrack{part}
		if l.receipts == nil {
			l.receipts = map[MigrationTrack][]MigrationReceipt{}
		}
		l.receipts[track] = append(l.receipts[track], MigrationReceipt{track, id, -version})
		return nil
	})
	if err != nil {
		return MigrationLedger{}, fmt.Errorf("read schema_migrations: %w", err)
	}
	return l, nil
}

// Generation reports the current data generation for track.
func (l MigrationLedger) Generation(track MigrationTrack) int64 {
	var generation int64 = BaselineGeneration
	for _, receipt := range l.receipts[track] {
		generation = max(generation, receipt.Generation)
	}
	return generation
}

// RequireBaseline limits an operation written for the original table layout to that generation.
func (l MigrationLedger) RequireBaseline(tracks ...MigrationTrack) error {
	for _, track := range tracks {
		if generation := l.Generation(track); generation != BaselineGeneration {
			return fmt.Errorf("%w: %s generation %d, requires baseline generation %d",
				ErrUnsupportedGeneration, track, generation, BaselineGeneration)
		}
	}
	return nil
}

// Receipts returns an independent copy in generation order, including any conflicting records.
func (l MigrationLedger) Receipts(track MigrationTrack) []MigrationReceipt {
	receipts := slices.Clone(l.receipts[track])
	slices.SortFunc(receipts, func(a, b MigrationReceipt) int {
		return cmp.Compare(a.Generation, b.Generation)
	})
	return receipts
}

// Receipt finds a unit's durable commit record in this snapshot.
func (l MigrationLedger) Receipt(track MigrationTrack, unitID string) (MigrationReceipt, bool) {
	for _, receipt := range l.receipts[track] {
		if receipt.UnitID == unitID {
			return receipt, true
		}
	}
	return MigrationReceipt{}, false
}

// HasMigration reports whether track has the given additive milestone, including the historical unified ledger.
func (l MigrationLedger) HasMigration(track MigrationTrack, name string) bool {
	version, err := migrationVersion(name)
	if err != nil {
		return false
	}
	for _, record := range l.records[version] {
		if record.belongsTo(version, track) && (record.name == name || !record.part.Valid && version <= lastUnified) {
			return true
		}
	}
	return false
}

func (r schemaRecord) belongsTo(version int64, track MigrationTrack) bool {
	if r.part.Valid {
		return r.part.String == track.part
	}
	if version <= lastUnified {
		return true
	}
	// A NULL part after the split belongs only to the track with this file.
	_, err := fs.Stat(migrations, "migrations/"+track.part+"/"+r.name)
	return err == nil
}

func (l *MigrationLedger) normalizeRenumbered() {
	for _, alias := range renumbered {
		from, _ := migrationVersion(alias.from)
		to, _ := migrationVersion(alias.to)
		rows := l.records[from]
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].name == alias.from {
				l.records[to] = append(l.records[to], schemaRecord{name: alias.to, part: rows[i].part})
				rows = slices.Delete(rows, i, i+1)
				l.records[from] = rows
			}
		}
	}
}

func (l MigrationLedger) normalizedCopy() MigrationLedger {
	for _, alias := range renumbered {
		from, _ := migrationVersion(alias.from)
		if !slices.ContainsFunc(l.records[from], func(row schemaRecord) bool { return row.name == alias.from }) {
			continue
		}
		copy := l
		copy.records = make(schemaRecords, len(l.records))
		for version, rows := range l.records {
			copy.records[version] = slices.Clone(rows)
		}
		copy.normalizeRenumbered()
		return copy
	}
	return l
}

func (l MigrationLedger) latestMigration(track MigrationTrack) int64 {
	var latest int64
	for version, rows := range l.records {
		if version <= latest {
			continue
		}
		for _, r := range rows {
			if r.belongsTo(version, track) {
				latest = version
				break
			}
		}
	}
	return latest
}

// Tracks reports whether the database recorded an ordinary migration or a controlled receipt for the track.
func (l MigrationLedger) Tracks(track MigrationTrack) bool {
	return l.latestMigration(track) != 0 || l.Generation(track) != BaselineGeneration
}

// Classify evaluates a snapshot against a build's policy. A higher ordinary migration number stays compatible
// within the supported generation. Missing history, missing milestones and unsupported generations are separate.
func (l MigrationLedger) Classify(p CompatibilityPolicy) (Compatibility, error) {
	result, err := l.ClassifyAt(p, l.Generation(p.Track))
	if err != nil || result.Status.code != "compatible" {
		return result, err
	}
	files, err := fs.ReadDir(migrations, "migrations/"+p.Track.part)
	if err != nil {
		return Compatibility{}, err
	}
	known, err := migrationVersion(files[len(files)-1].Name())
	if err != nil {
		return Compatibility{}, err
	}
	if result.LatestMigration > known {
		result.Status = CompatibilityStatus{"compatible_ahead"}
	}
	return result, nil
}

// RequireMigrationCompatibility probes a standby's database without applying migrations.
func RequireMigrationCompatibility(ctx context.Context, url string, policy CompatibilityPolicy) error {
	d, err := Attach(ctx, url, HubSet)
	if err != nil {
		return err
	}
	defer d.Close()
	ledger, err := ReadMigrationLedger(ctx, d)
	if err != nil {
		return err
	}
	return ledger.RequireWritableAt(policy, ledger.Generation(policy.Track))
}

// RequireExistingManagerCompatibility probes the configured store before a Manager can create or change it.
// Connect once to distinguish PostgreSQL's definitive absent-database response from an unavailable server.
func RequireExistingManagerCompatibility(ctx context.Context, url string, shared bool) error {
	conn, err := pgx.Connect(ctx, url)
	var missing *pgconn.PgError
	if errors.As(err, &missing) && missing.Code == "3D000" {
		return nil
	}
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	track := ManagerMigrationTrack()
	return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		ledger, err := readMigrationLedger(ctx, tx)
		if err != nil {
			return err
		}
		if shared && !ledger.Tracks(track) {
			hasData, err := hasManagerData(ctx, tx)
			if err != nil || !hasData {
				return err
			}
		}
		return ledger.RequireWritableAt(CurrentCompatibility(track), ledger.Generation(track))
	})
}

// RequireWritableAt makes startup or cutover stop before any write if the target cannot open the database.
func (l MigrationLedger) RequireWritableAt(p CompatibilityPolicy, targetGeneration int64) error {
	result, err := l.ClassifyAt(p, targetGeneration)
	if err != nil {
		return err
	}
	if !result.Writable {
		return incompatibleMigration(p, result)
	}
	return nil
}

func incompatibleMigration(p CompatibilityPolicy, result Compatibility) error {
	return fmt.Errorf("database compatibility: %w (%s): %s, generation %d, missing milestones %v",
		ErrUnsupportedGeneration, p.Track, result.Status, result.Generation, result.MissingMigrations)
}

// Fresh reports whether the database has no migration history or application relations.
func (l MigrationLedger) Fresh() bool {
	return !l.hasRelations && len(l.records) == 0 && len(l.receipts) == 0
}

// ClassifyAt projects startup compatibility at targetGeneration while retaining the ledger's actual history.
// A controlled receipt can advance the generation but cannot supply ordinary migration milestones.
func (l MigrationLedger) ClassifyAt(p CompatibilityPolicy, targetGeneration int64) (Compatibility, error) {
	if l.records == nil {
		return Compatibility{}, errors.New("classify compatibility: migration ledger has not been read")
	}
	return l.compatibilityFacts(p.Track).classifyAt(p, targetGeneration, func(name string) bool {
		return l.HasMigration(p.Track, name)
	})
}

// MigrationCompatibilitySnapshot carries the track's startup facts to the verified candidate.
// It contains ordinary migration filenames and unified migration numbers, with no connection or receipt data.
type MigrationCompatibilitySnapshot struct {
	Generation      int64    `json:"generation"`
	LatestMigration int64    `json:"latest_migration,omitempty"`
	Fresh           bool     `json:"fresh,omitempty"`
	Migrations      []string `json:"migrations,omitempty"`
	UnifiedVersions []int64  `json:"unified_versions,omitempty"`
}

func (l MigrationLedger) compatibilityFacts(track MigrationTrack) MigrationCompatibilitySnapshot {
	return MigrationCompatibilitySnapshot{Generation: l.Generation(track), LatestMigration: l.latestMigration(track), Fresh: l.Fresh()}
}

// CompatibilitySnapshot is the track's startup history for a candidate without database access.
func (l MigrationLedger) CompatibilitySnapshot(track MigrationTrack) MigrationCompatibilitySnapshot {
	s := l.compatibilityFacts(track)
	for version, rows := range l.records {
		for _, record := range rows {
			if !record.belongsTo(version, track) {
				continue
			}
			if !record.part.Valid && version <= lastUnified {
				s.UnifiedVersions = append(s.UnifiedVersions, version)
			} else if namedVersion, err := migrationVersion(record.name); err == nil && namedVersion == version {
				s.Migrations = append(s.Migrations, record.name)
			}
		}
	}
	slices.Sort(s.Migrations)
	slices.Sort(s.UnifiedVersions)
	return s
}

// ClassifyAt applies the ledger's startup rules to the facts received from the running Hub.
func (s MigrationCompatibilitySnapshot) ClassifyAt(p CompatibilityPolicy, targetGeneration int64) (Compatibility, error) {
	return s.classifyAt(p, targetGeneration, func(name string) bool {
		version, err := migrationVersion(name)
		return err == nil && (slices.Contains(s.Migrations, name) || slices.Contains(s.UnifiedVersions, version))
	})
}

func (s MigrationCompatibilitySnapshot) classifyAt(p CompatibilityPolicy, gen int64, hasMigration func(string) bool) (Compatibility, error) {
	if p.Track.part == "" || !p.Read.valid() || !p.Write.valid() || p.Write.Min < p.Read.Min || p.Write.Max > p.Read.Max {
		return Compatibility{}, errors.New("classify compatibility: invalid track or generation ranges")
	}
	if s.Generation < BaselineGeneration {
		return Compatibility{}, errors.New("classify compatibility: invalid ledger generation")
	}
	if s.Fresh {
		return Compatibility{Status: CompatibilityStatus{"fresh"}, Generation: p.Write.Min, Readable: true, Writable: true}, nil
	}
	result := Compatibility{Generation: gen, LatestMigration: s.LatestMigration}
	if s.LatestMigration == 0 && s.Generation == BaselineGeneration {
		result.Status = CompatibilityStatus{"untracked"}
		return result, nil
	}
	if p.Read.includes(gen) {
		for _, name := range p.RequiredMigrations {
			if !hasMigration(name) {
				result.MissingMigrations = append(result.MissingMigrations, name)
			}
		}
	}
	result.Readable = p.Read.includes(gen) && len(result.MissingMigrations) == 0
	result.Writable = result.Readable && p.SupportsWritesAt(gen)
	switch {
	case gen > p.Write.Max:
		result.Status = CompatibilityStatus{"too_new"}
	case !result.Writable:
		result.Status = CompatibilityStatus{"too_old"}
	default:
		result.Status = CompatibilityStatus{"compatible"}
	}
	return result, nil
}

// ValidateMigrationSteps checks the complete execution catalog against the
// same ordinary migrations used to establish a fresh database.
func ValidateMigrationSteps(track MigrationTrack, steps []ControlledMigration) error {
	return validateMigrationSteps(track, steps)
}

// Check the catalog against the same embedded ordinary SQL files as Open.
// Ad hoc migrations (including drill units) need no catalog cutoff.
func validateMigrationSteps(track MigrationTrack, steps []ControlledMigration) error {
	if track != HubMigrationTrack() && track != ManagerMigrationTrack() {
		return fmt.Errorf("unknown migration track %q", track)
	}
	if len(steps) == 0 {
		return nil
	}
	plan, err := planMigrations(migrations, []string{track.part})
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	var cutoff int64
	for i, step := range steps {
		if err := step.Validate(); err != nil {
			return fmt.Errorf("%s step %d: %w", track, i, err)
		}
		if step.Track != track {
			return fmt.Errorf("%s belongs to track %s, want %s", step.ID, step.Track, track)
		}
		if seen[step.ID] {
			return fmt.Errorf("duplicate %s step %q", track, step.ID)
		}
		seen[step.ID] = true
		if want := BaselineGeneration + int64(i); step.FromGeneration != want {
			return fmt.Errorf("%s starts at generation %d, want %d", step.ID, step.FromGeneration, want)
		}
		if step.CutoffVersion < cutoff {
			return fmt.Errorf("%s cutoff decreased from %d to %d", step.ID, cutoff, step.CutoffVersion)
		}
		cutoff = step.CutoffVersion
		if cutoff <= 0 || !slices.ContainsFunc(plan[track.part], func(f migrationFile) bool { return f.version == cutoff }) {
			return fmt.Errorf("%s cutoff %d is not an ordinary %s migration", step.ID, cutoff, track)
		}
	}
	return nil
}
