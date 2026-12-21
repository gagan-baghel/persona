package db

import (
	"io/fs"
	"path"
	"slices"
	"testing"
)

func TestTurnExecutionResumeMigrationKeepsLegacyConversations(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_turn_execution_resume.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("turn resume migration: %v, %v", files, err)
	}
	version, err := migrationVersion(path.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < version }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.AdoptConversation(ctx, "legacy-machine", "legacy-chat", "legacy-segment", "claude", "source"); err != nil {
		t.Fatal(err)
	}
	before, err := d.LogicalConversation(ctx, "legacy-machine", "legacy-chat")
	if err != nil || before == nil {
		t.Fatalf("legacy conversation before upgrade: %+v %v", before, err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}
	after, err := d.LogicalConversation(ctx, "legacy-machine", "legacy-chat")
	if err != nil || after == nil || after.Epoch != before.Epoch || len(after.Segments) != len(before.Segments) {
		t.Fatalf("legacy conversation after upgrade: %+v %v", after, err)
	}
	if !slices.Contains(tablesOf(t, d), "conversation_turn_executions") {
		t.Fatal("turn execution table missing")
	}
	// Re-running the migration ledger is a no-op, as it is on every manager restart.
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
}
