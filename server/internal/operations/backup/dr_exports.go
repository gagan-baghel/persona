package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

// MakeTarget validates a PostgreSQL URL and resolves loopback container defaults.
func MakeTarget(part, rawURL, container, defaultContainer string) (Target, error) {
	return makeTarget(part, rawURL, container, defaultContainer)
}

// SameDatabase reports whether a and b resolve to the same database on any shared host:port.
func SameDatabase(a, b Target) bool {
	return sameDatabase(a, b)
}

// CheckClient verifies that program (or a configured Docker container) is runnable for target.
func CheckClient(target Target, program string) error {
	return newPostgresBackend().CheckClients(target, program)
}

// Connect opens a pgx connection to database (defaulting to target.Database) with application_name set.
func Connect(ctx context.Context, target Target, database, appName string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(target.URL)
	if err != nil {
		return nil, targetError(target, "parse database configuration", err)
	}
	if database != "" {
		cfg.Database = database
	}
	cfg.RuntimeParams["application_name"] = appName
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, targetError(target, "connect to the database", err)
	}
	return conn, nil
}

// AdminConnect opens a maintenance connection (postgres or template1) for target.
func AdminConnect(ctx context.Context, target Target, avoid ...string) (*pgx.Conn, error) {
	return newPostgresBackend().admin(ctx, target, avoid...)
}

// CreateDatabase creates a temporary database on target's server.
func CreateDatabase(ctx context.Context, target Target, name string) error {
	return newPostgresBackend().Create(ctx, target, name)
}

// DropDatabase drops a temporary database on target's server (WITH FORCE fallback).
func DropDatabase(ctx context.Context, target Target, name string) error {
	return newPostgresBackend().Drop(ctx, target, name)
}

// DumpSnapshot streams a custom-format pg_dump pinned to an exported PostgreSQL snapshot into dst.
func DumpSnapshot(ctx context.Context, target Target, snapshot string, dst io.Writer) error {
	return newPostgresBackend().runClient(ctx, target, target.Database, nil, dst,
		"pg_dump", "--no-password", "--format=custom", "--no-owner", "--no-acl", "--snapshot="+snapshot)
}

// RestoreFile restores a custom-format pg_dump file into database on target's server.
func RestoreFile(ctx context.Context, target Target, database, dumpPath string) error {
	if database == "" || strings.Contains(database, "=") || strings.Contains(database, "://") {
		return errors.New("refusing to restore into a database name libpq would read as a connection string")
	}
	in, err := os.Open(dumpPath)
	if err != nil {
		return err
	}
	defer in.Close()
	return newPostgresBackend().runClient(ctx, target, database, in, io.Discard,
		"pg_restore", "--no-password", "--format=custom", "--exit-on-error", "--no-owner", "--no-acl", "--dbname="+database)
}

// RedactTarget scrubs URLs, passwords, and extra secrets from text.
func RedactTarget(text string, targets []Target, extra ...string) string {
	secrets := append([]string(nil), extra...)
	for _, t := range targets {
		secrets = append(secrets, targetSecrets(t)...)
	}
	return redact(text, secrets...)
}
