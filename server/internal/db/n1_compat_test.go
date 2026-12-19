package db

import (
	"context"
	"os"
	"testing"
	"time"
)

// The N-1 compatibility job (scripts/ci/n1_compat.py) runs these two tests against one database. TestN1CompatMigrate
// migrates a fresh database with this tree's migrations. TestN1CompatProbe is then copied into the previous stable
// release's tree and run there, so it must compile against that release with only what it has (Open, Close,
// SettingsPrefix): the previous build must open the newer database and read its settings.

func TestN1CompatMigrate(t *testing.T) {
	url := os.Getenv("PERSONA_N1_MIGRATE_URL")
	if url == "" {
		t.Skip("PERSONA_N1_MIGRATE_URL is not set (scripts/ci/n1_compat.py sets it)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	d, err := Open(ctx, url, AllSets)
	if err != nil {
		t.Fatalf("this tree's migrations on a fresh database: %v", err)
	}
	d.Close()
}

func TestN1CompatProbe(t *testing.T) {
	url := os.Getenv("PERSONA_N1_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_N1_DATABASE_URL is not set (scripts/ci/n1_compat.py sets it)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	d, err := Open(ctx, url, AllSets)
	if err != nil {
		t.Fatalf("the previous release cannot open a database migrated by this tree: %v", err)
	}
	defer d.Close()
	if _, err := d.SettingsPrefix(ctx, ""); err != nil {
		t.Fatalf("the previous release cannot read settings from a database migrated by this tree: %v", err)
	}
}
