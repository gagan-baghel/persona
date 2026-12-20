package dr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/operations/backup"
)

const Usage = `  personad dr keygen --output <file> [--force] [--json]
                           generate a mode-0600 32-byte DR backup encryption key and print its fingerprint
  personad dr backup --output <file> (--key-file <file> | --passphrase-env <VAR>) [options]
                           take an online encrypted PSDR0001 backup using PostgreSQL exported snapshots
  personad dr verify --archive <file> (--key-file <file> | --passphrase-env <VAR>) [--record-drill] [options]
                           decrypt and restore an archive into isolated temporary databases and verify watermarks
  personad dr status [--limit N] [--json] [database options]
                           read-only DR quarantine state, unresolved uncertain side effects, and recent DR events`

// Run executes `personad dr <keygen|backup|verify|status> ...`.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return clitext.UsageError("usage:\n" + Usage)
	}
	if a := args[0]; a == "-h" || a == "--help" || a == "-help" || a == "help" {
		if len(args) > 1 {
			return clitext.UsageError("usage:\n" + Usage)
		}
		fmt.Fprintln(stdout, "usage:\n"+Usage)
		return nil
	}
	switch args[0] {
	case "keygen":
		return runKeygen(args[1:], stdout, stderr)
	case "backup":
		return runBackup(ctx, args[1:], stdout, stderr)
	case "verify":
		return runVerify(ctx, args[1:], stdout, stderr)
	case "status":
		return runStatus(ctx, args[1:], stdout, stderr)
	default:
		return clitext.UsageError(fmt.Sprintf("unknown dr command %q\nusage:\n%s", args[0], Usage))
	}
}

func bindTargetFlags(fs *flag.FlagSet, opts *targetOpts) {
	fs.StringVar(&opts.home, "home", identity.HomeDir(), "Persona runtime directory")
	fs.StringVar(&opts.databaseURL, "database-url", "", "override the hub database URL (never printed)")
	fs.StringVar(&opts.managerDatabaseURL, "manager-database-url", "", "override the built-in manager database URL (never printed)")
	fs.StringVar(&opts.hubContainer, "hub-docker-container", "", "Docker container supplying hub pg_dump/pg_restore")
	fs.StringVar(&opts.managerContainer, "manager-docker-container", "", "Docker container supplying manager pg_dump/pg_restore")
}

func runKeygen(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("personad dr keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var output string
	var force, asJSON bool
	fs.StringVar(&output, "output", "", "destination path for the new 32-byte mode-0600 DR key file")
	fs.BoolVar(&force, "force", false, "overwrite an existing key file atomically")
	fs.BoolVar(&asJSON, "json", false, "emit JSON summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return clitext.UsageError("usage: personad dr keygen --output <file> [--force] [--json]")
	}
	fp, err := generateKeyFile(output, force)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSONOut(stdout, struct {
			Output      string `json:"output"`
			Fingerprint string `json:"fingerprint"`
		}{output, fp})
	}
	fmt.Fprintf(stdout, "generated DR key %s (fingerprint %s)\n", output, fp)
	return nil
}

func runBackup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("personad dr backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts backupOpts
	var asJSON bool
	bindTargetFlags(fs, &opts.targetOpts)
	fs.StringVar(&opts.output, "output", "", "new encrypted PSDR0001 archive path (never overwritten)")
	fs.StringVar(&opts.key.keyFile, "key-file", "", "path to 32-byte DR encryption key file (HKDF-SHA256)")
	fs.StringVar(&opts.key.passphraseEnv, "passphrase-env", "", "environment variable holding DR backup passphrase (Argon2id)")
	fs.StringVar(&opts.walArchiveDir, "wal-archive-dir", "", "optional WAL archive directory to checksum into manifest")
	fs.DurationVar(&opts.timeout, "timeout", defaultDRTimeout, "overall backup timeout")
	fs.BoolVar(&asJSON, "json", false, "emit JSON summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return clitext.UsageError("usage: personad dr backup --output <file> (--key-file <file> | --passphrase-env <VAR>) [options]")
	}
	res, err := createBackup(ctx, opts)
	if err != nil {
		return redactCommandError(err, opts.targetOpts, opts.key)
	}
	if asJSON {
		return writeJSONOut(stdout, res)
	}
	fmt.Fprintf(stdout, "created encrypted DR backup %s (%d bytes, sha256=%s, databases=%s)\n",
		res.Output, res.ArchiveBytes, res.ArchiveSHA256, strings.Join(res.Databases, ","))
	return nil
}

func runVerify(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("personad dr verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts verifyOpts
	var asJSON bool
	bindTargetFlags(fs, &opts.targetOpts)
	fs.StringVar(&opts.archive, "archive", "", "encrypted PSDR0001 DR archive path")
	fs.StringVar(&opts.key.keyFile, "key-file", "", "path to 32-byte DR decryption key file")
	fs.StringVar(&opts.key.passphraseEnv, "passphrase-env", "", "environment variable holding DR decryption passphrase")
	fs.BoolVar(&opts.recordDrill, "record-drill", false, "record verify outcome in live DR events for drill freshness")
	fs.StringVar(&opts.operator, "operator", "", "operator label recorded when --record-drill is set")
	fs.DurationVar(&opts.timeout, "timeout", defaultDRTimeout, "overall verification timeout")
	fs.BoolVar(&asJSON, "json", false, "emit JSON summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return clitext.UsageError("usage: personad dr verify --archive <file> (--key-file <file> | --passphrase-env <VAR>) [--record-drill] [options]")
	}
	res, err := verifyArchive(ctx, opts)
	if err != nil {
		return redactCommandError(err, opts.targetOpts, opts.key)
	}
	if asJSON {
		return writeJSONOut(stdout, res)
	}
	fmt.Fprintf(stdout, "verified DR archive %s (sha256=%s, databases=%s, hub_tail_seq=%d, drill_recorded=%t)\n",
		res.Archive, res.ArchiveSHA256, strings.Join(res.Databases, ","), res.HubTailSeq, res.DrillRecorded)
	return nil
}

type drPartStatus struct {
	Database            string          `json:"database"`
	SchemaReady         bool            `json:"schema_ready"`
	Quarantine          db.DRQuarantine `json:"quarantine"`
	UnresolvedUncertain int64           `json:"unresolved_uncertain,omitempty"`
	LatestVerifyAt      time.Time       `json:"latest_verify_at,omitzero"`
	RecentEvents        []db.DREvent    `json:"recent_events,omitempty"`
}

type drStatusReport struct {
	Hub     drPartStatus  `json:"hub"`
	Manager *drPartStatus `json:"manager,omitempty"`
}

func runStatus(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("personad dr status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var tOpts targetOpts
	var limit int
	var asJSON bool
	bindTargetFlags(fs, &tOpts)
	fs.IntVar(&limit, "limit", 10, "maximum recent DR events per database")
	fs.BoolVar(&asJSON, "json", false, "emit JSON summary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return clitext.UsageError("usage: personad dr status [--limit N] [--json] [database options]")
	}
	limit = min(max(limit, 1), 200)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	hubTarget, mgrTarget, hasMgr, err := resolveTargets(tOpts)
	if err != nil {
		return redactCommandError(err, tOpts, keySpec{})
	}
	var report drStatusReport
	if report.Hub, err = readDRPartStatus(ctx, hubTarget, false, limit); err != nil {
		return redactCommandError(err, tOpts, keySpec{})
	}
	if hasMgr {
		mgrSt, mErr := readDRPartStatus(ctx, mgrTarget, true, limit)
		if mErr != nil {
			return redactCommandError(mErr, tOpts, keySpec{})
		}
		report.Manager = &mgrSt
	}
	if asJSON {
		return writeJSONOut(stdout, report)
	}
	printPart := func(label string, p drPartStatus, showUncertain bool) {
		fmt.Fprintf(stdout, "%s (%s): schema_ready=%t quarantine=%t", label, p.Database, p.SchemaReady, p.Quarantine.Active)
		if p.Quarantine.Active {
			fmt.Fprintf(stdout, " cause=%s promote_ref=%s local_term=%d", p.Quarantine.Cause, p.Quarantine.PromoteRef, p.Quarantine.LocalTerm)
		}
		if showUncertain {
			fmt.Fprintf(stdout, " unresolved_uncertain=%d", p.UnresolvedUncertain)
		}
		if !p.LatestVerifyAt.IsZero() {
			fmt.Fprintf(stdout, " latest_verify=%s\n", p.LatestVerifyAt.Format(time.RFC3339))
		} else {
			fmt.Fprintln(stdout, " latest_verify=none")
		}
		for _, ev := range p.RecentEvents {
			fmt.Fprintf(stdout, "  #%d %s %s %s ref=%s operator=%s\n", ev.Seq, ev.CreatedAt.Format(time.RFC3339), ev.Event, ev.Outcome, ev.PromoteRef, ev.Operator)
		}
	}
	printPart("hub", report.Hub, false)
	if report.Manager != nil {
		printPart("manager", *report.Manager, true)
	}
	return nil
}

func readDRPartStatus(ctx context.Context, target backup.Target, includeUncertain bool, limit int) (drPartStatus, error) {
	qTable, err := db.DRQuarantineTable(target.Part)
	if err != nil {
		return drPartStatus{}, err
	}
	eTable, err := db.DREventsTable(target.Part)
	if err != nil {
		return drPartStatus{}, err
	}
	conn, err := backup.Connect(ctx, target, target.Database, "personad-dr-status")
	if err != nil {
		return drPartStatus{}, err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	st := drPartStatus{Database: target.Database}
	err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var hasQ, hasE bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass('public.`+qTable+`') IS NOT NULL, to_regclass('public.`+eTable+`') IS NOT NULL`).Scan(&hasQ, &hasE); err != nil || !hasQ || !hasE {
			return err
		}
		st.SchemaReady = true
		var act, lift sql.NullTime
		if qErr := tx.QueryRow(ctx, `SELECT active, cause, promote_ref, local_term, observed_term, observed_from,
			reason, operator, activated_at, lifted_at, updated_at FROM `+qTable+` WHERE singleton = 1`).Scan(
			&st.Quarantine.Active, &st.Quarantine.Cause, &st.Quarantine.PromoteRef, &st.Quarantine.LocalTerm,
			&st.Quarantine.ObservedTerm, &st.Quarantine.ObservedFrom, &st.Quarantine.Reason, &st.Quarantine.Operator,
			&act, &lift, &st.Quarantine.UpdatedAt); qErr != nil && !errors.Is(qErr, pgx.ErrNoRows) {
			return qErr
		} else if qErr == nil {
			if act.Valid {
				st.Quarantine.ActivatedAt = act.Time.UTC()
			}
			if lift.Valid {
				st.Quarantine.LiftedAt = lift.Time.UTC()
			}
			st.Quarantine.UpdatedAt = st.Quarantine.UpdatedAt.UTC()
		}
		if includeUncertain {
			var hasU bool
			if err := tx.QueryRow(ctx, `SELECT to_regclass('public.dr_uncertain_side_effects') IS NOT NULL`).Scan(&hasU); err != nil {
				return err
			}
			if hasU {
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM dr_uncertain_side_effects WHERE state = 'uncertain'`).Scan(&st.UnresolvedUncertain); err != nil {
					return err
				}
			}
		}
		var latest sql.NullTime
		if err := tx.QueryRow(ctx, `SELECT created_at FROM `+eTable+` WHERE kind = 'verify' AND outcome = 'ok' ORDER BY seq DESC LIMIT 1`).Scan(&latest); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if latest.Valid {
			st.LatestVerifyAt = latest.Time.UTC()
		}
		rows, err := tx.Query(ctx, `SELECT seq, kind, outcome, promote_ref, operator, detail::text, created_at FROM `+eTable+` ORDER BY seq DESC LIMIT $1`, limit)
		if err != nil {
			return err
		}
		st.RecentEvents, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (db.DREvent, error) {
			var ev db.DREvent
			var detail string
			if err := r.Scan(&ev.Seq, &ev.Event, &ev.Outcome, &ev.PromoteRef, &ev.Operator, &detail, &ev.CreatedAt); err != nil {
				return db.DREvent{}, err
			}
			if strings.TrimSpace(detail) == "" {
				ev.Detail = json.RawMessage(`{}`)
			} else {
				ev.Detail = json.RawMessage(detail)
			}
			ev.CreatedAt = ev.CreatedAt.UTC()
			return ev, nil
		})
		return err
	})
	return st, err
}

func writeJSONOut(stdout io.Writer, v any) error {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
