package repositorystore

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestRepoMirrorsStoreCRUDAndQueries(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	// Missing row has no saved settings.
	got, err := d.RepoMirror(ctx, "dev1", "repo_web")
	if err != nil || got != nil {
		t.Fatalf("expected nil for unconfigured mirror: %+v %v", got, err)
	}

	// Reject auto_sync=true with enabled=false.
	if _, err := d.UpsertRepoMirrorConfig(ctx, repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_web",
		Enabled:             false,
		AutoSync:            true,
		SyncIntervalMinutes: 30,
		UpdatedAt:           now,
	}); err == nil {
		t.Fatal("expected error for auto_sync without enabled")
	}

	due := now
	saved, err := d.UpsertRepoMirrorConfig(ctx, repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_web",
		Enabled:             true,
		AutoSync:            true,
		SyncIntervalMinutes: 30,
		NextSyncAt:          due,
		UpdatedAt:           now,
	})
	if err != nil || !saved.Enabled || !saved.AutoSync || saved.SyncIntervalMinutes != 30 || !saved.NextSyncAt.Equal(due) {
		t.Fatalf("unexpected upsert result: %+v %v", saved, err)
	}

	listed, err := d.ListRepoMirrors(ctx, "dev1", "repo_web")
	if err != nil || len(listed) != 1 || !listed[0].Enabled || listed[0].RepoID != "repo_web" {
		t.Fatalf("unexpected mirror list: %+v %v", listed, err)
	}

	dueList, err := d.ListDueAutoSyncRepoMirrors(ctx, now.Add(time.Second))
	if err != nil || len(dueList) != 1 || dueList[0].RepoID != "repo_web" {
		t.Fatalf("unexpected due list: %+v %v", dueList, err)
	}

	syncedAt := now.Add(time.Minute)
	nextSync := now.Add(31 * time.Minute)
	if err := d.SaveRepoMirrorSyncResult(ctx, "dev1", "repo_web", repository.RepoMirrorSyncUpdate{
		ExpectedUpdatedAt:   saved.UpdatedAt,
		LastSyncedAt:        &syncedAt,
		LastHeadCommit:      "0123456789abcdef0123456789abcdef01234567",
		LastDefaultRef:      "refs/heads/main",
		DiskBytes:           8192,
		HasDiskBytes:        true,
		ConsecutiveFailures: 0,
		NextSyncAt:          &nextSync,
		UpdatedAt:           syncedAt,
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := d.RepoMirror(ctx, "dev1", "repo_web")
	if err != nil || stored == nil || !stored.LastSyncedAt.Equal(syncedAt) || !stored.NextSyncAt.Equal(nextSync) {
		t.Fatalf("sync timestamps did not round-trip: %+v %v", stored, err)
	}

	// No longer due before nextSync.
	dueList, err = d.ListDueAutoSyncRepoMirrors(ctx, now.Add(10*time.Minute))
	if err != nil || len(dueList) != 0 {
		t.Fatalf("expected empty due list before nextSync: %+v %v", dueList, err)
	}

	// A sync update preserves last_synced_at when nil and clears next_sync_at when nil.
	if err := d.SaveRepoMirrorSyncResult(ctx, "dev1", "repo_web", repository.RepoMirrorSyncUpdate{
		ExpectedUpdatedAt: stored.UpdatedAt,
		UpdatedAt:         now.Add(90 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	preserved, err := d.RepoMirror(ctx, "dev1", "repo_web")
	if err != nil || preserved == nil || !preserved.LastSyncedAt.Equal(syncedAt) || !preserved.NextSyncAt.IsZero() {
		t.Fatalf("nil sync timestamps changed their SQL meanings: %+v %v", preserved, err)
	}

	// Updating config preserves prior sync status and still writes a zero schedule as NULL.
	updated, err := d.UpsertRepoMirrorConfig(ctx, repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_web",
		Enabled:             true,
		AutoSync:            false,
		SyncIntervalMinutes: 60,
		UpdatedAt:           now.Add(2 * time.Minute),
	})
	if err != nil || updated.AutoSync || updated.DiskBytes != 8192 || updated.LastHeadCommit == "" ||
		!updated.LastSyncedAt.Equal(syncedAt) || !updated.NextSyncAt.IsZero() {
		t.Fatalf("expected config update to preserve sync observations: %+v %v", updated, err)
	}

	if err := d.DeleteRepoMirror(ctx, "dev1", "repo_web"); err != nil {
		t.Fatal(err)
	}
	got, err = d.RepoMirror(ctx, "dev1", "repo_web")
	if err != nil || got != nil {
		t.Fatalf("expected nil after delete: %+v %v", got, err)
	}
}

func TestCreateOnDemandRepoMirrorKeepsSavedConfig(t *testing.T) {
	d := open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	// A user's opt-out can land after workspace prepare reads an absent row.
	if _, err := d.UpsertRepoMirrorConfig(ctx, repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_disabled",
		Enabled:             false,
		SyncIntervalMinutes: 60,
		UpdatedAt:           now,
	}); err != nil {
		t.Fatal(err)
	}
	policy := repository.DefaultRepoMirrorPolicy()
	got, err := d.CreateOnDemandRepoMirror(ctx, "dev1", "repo_disabled", policy, now.Add(time.Minute))
	if err != nil || got == nil || got.Enabled || got.AutoSync || got.SyncIntervalMinutes != 60 || !got.UpdatedAt.Equal(now) {
		t.Fatalf("expected the saved opt-out after enrollment conflict: %+v, %v", got, err)
	}

	const callers = 4
	var records [callers]*repository.RepoMirrorRecord
	var errs [callers]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			<-start
			records[i], errs[i] = d.CreateOnDemandRepoMirror(ctx, "dev1", "repo_web", policy, now.Add(time.Duration(i)*time.Second))
		})
	}
	close(start)
	wg.Wait()
	for i, rec := range records {
		if errs[i] != nil || rec == nil || !rec.Enabled || !rec.AutoSync || !rec.NextSyncAt.Equal(rec.UpdatedAt.Add(30*time.Minute)) ||
			rec.SyncIntervalMinutes != repository.DefaultMirrorSyncIntervalMinutes {
			t.Fatalf("caller %d did not receive on-demand defaults: %+v, %v", i, rec, errs[i])
		}
		if !rec.UpdatedAt.Equal(records[0].UpdatedAt) {
			t.Fatalf("caller %d received a different row timestamp: got %v, want %v", i, rec.UpdatedAt, records[0].UpdatedAt)
		}
	}
	if due, err := d.ListDueAutoSyncRepoMirrors(ctx, now.Add(29*time.Minute)); err != nil || len(due) != 0 {
		t.Fatalf("cold enrollment entered the due queue: %+v, %v", due, err)
	}
	if due, err := d.ListDueAutoSyncRepoMirrors(ctx, now.Add(time.Hour)); err != nil || len(due) != 1 {
		t.Fatalf("enrolled mirror never became due: %+v, %v", due, err)
	}
}

func TestRepoMirrorSyncResultUsesSelectedRowVersion(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	const machine, repo = "dev1", "repo_web"
	policy := repository.DefaultRepoMirrorPolicy()
	started, err := d.CreateOnDemandRepoMirror(ctx, machine, repo, policy, now)
	if err != nil || started == nil {
		t.Fatalf("enroll = %+v, %v", started, err)
	}

	// Both operations can read the same application clock time.
	next := now.Add(45 * time.Minute)
	cfg := *started
	cfg.SyncIntervalMinutes, cfg.NextSyncAt = 45, next
	edited, err := d.UpsertRepoMirrorConfig(ctx, cfg)
	if err != nil || !edited.UpdatedAt.After(started.UpdatedAt) {
		t.Fatalf("interval edit did not advance version: %+v, %v", edited, err)
	}
	update := repository.RepoMirrorSyncUpdate{
		ExpectedUpdatedAt: started.UpdatedAt, UpdatedAt: now.Add(time.Minute),
		LastSyncedAt: &now, NextSyncAt: &started.NextSyncAt,
		LastHeadCommit: "late-head", HasDiskBytes: true, DiskBytes: 4096,
	}
	if err := d.SaveRepoMirrorSyncResult(ctx, machine, repo, update); err != nil {
		t.Fatal(err)
	}
	stored, err := d.RepoMirror(ctx, machine, repo)
	if err != nil || stored == nil || !stored.NextSyncAt.Equal(next) || stored.LastHeadCommit != "" ||
		stored.DiskBytes != 0 || stored.SyncIntervalMinutes != 45 {
		t.Fatalf("late result changed edited config: %+v, %v", stored, err)
	}

	// The result for that new version is stale once a confirmed removal disables it.
	update.ExpectedUpdatedAt = edited.UpdatedAt
	if err := d.DisableRepoMirror(ctx, machine, repo, now); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveRepoMirrorSyncResult(ctx, machine, repo, update); err != nil {
		t.Fatal(err)
	}
	stored, err = d.CreateOnDemandRepoMirror(ctx, machine, repo, policy, now.Add(time.Minute))
	if err != nil || stored == nil || stored.Enabled || stored.DiskBytes != 0 || !stored.NextSyncAt.IsZero() || stored.LastHeadCommit != "" {
		t.Fatalf("late result or enrollment changed disabled config: %+v, %v", stored, err)
	}

	if err := d.DeleteRepoMirror(ctx, machine, repo); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveRepoMirrorSyncResult(ctx, machine, repo, update); err != nil {
		t.Fatal(err)
	}
	if stored, err := d.RepoMirror(ctx, machine, repo); err != nil || stored != nil {
		t.Fatalf("late result restored deleted config: %+v, %v", stored, err)
	}

	rebuilt, err := d.CreateOnDemandRepoMirror(ctx, machine, repo, policy, now.Add(time.Minute))
	if err != nil || rebuilt == nil {
		t.Fatalf("re-enroll = %+v, %v", rebuilt, err)
	}
	if err := d.SaveRepoMirrorSyncResult(ctx, machine, repo, update); err != nil {
		t.Fatal(err)
	}
	if stored, err := d.RepoMirror(ctx, machine, repo); err != nil || stored == nil ||
		!stored.NextSyncAt.Equal(rebuilt.NextSyncAt) || stored.LastHeadCommit != "" {
		t.Fatalf("late result changed rebuilt config: %+v, %v", stored, err)
	}
}

func TestLegacyAndManualOnlyMirrorsCoexist(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repo_mirrors (machine_id,repo_id,enabled,auto_sync,updated_at)
			VALUES ('old-node','repo_web',TRUE,FALSE,$1)`, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpsertRepoMirrorConfig(ctx, repository.RepoMirrorRecord{
		MachineID: "manual-node", RepoID: "repo_web", Enabled: true, ManualOnly: true, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	policy := repository.DefaultRepoMirrorPolicy()
	for machine, manual := range map[string]bool{"old-node": false, "manual-node": true} {
		got, err := d.CreateOnDemandRepoMirror(ctx, machine, "repo_web", policy, now.Add(time.Minute))
		if err != nil || got == nil || !got.Enabled || got.AutoSync || got.ManualOnly != manual || !got.NextSyncAt.IsZero() {
			t.Fatalf("enrollment overwrote %s's override: %+v, %v", machine, got, err)
		}
	}
	if due, err := d.ListDueAutoSyncRepoMirrors(ctx, now.Add(24*time.Hour)); err != nil || len(due) != 0 {
		t.Fatalf("foreground-only rows entered the background queue: %+v, %v", due, err)
	}
}

func TestRepoMirrorRecordPGXTextCodecAndValidation(t *testing.T) {
	m := pgtype.NewMap()
	for _, formatCode := range []int16{pgtype.TextFormatCode, pgtype.BinaryFormatCode} {
		machineIn := wireids.MachineID("dev1")
		encMachine := m.PlanEncode(pgtype.TextOID, formatCode, machineIn)
		if encMachine == nil {
			t.Fatalf("format %d: no pgx encode plan for wireids.MachineID", formatCode)
		}
		machineBytes, err := encMachine.Encode(machineIn, nil)
		if err != nil {
			t.Fatalf("format %d: encode MachineID: %v", formatCode, err)
		}
		var rec repository.RepoMirrorRecord
		if err := m.Scan(pgtype.TextOID, formatCode, machineBytes, &rec.MachineID); err != nil {
			t.Fatalf("format %d: scan MachineID: %v", formatCode, err)
		}
		if rec.MachineID != machineIn {
			t.Fatalf("format %d: MachineID round-trip got %q want %q", formatCode, rec.MachineID, machineIn)
		}

		repoIn := repository.RepositoryID("repo_web")
		encRepo := m.PlanEncode(pgtype.TextOID, formatCode, repoIn)
		if encRepo == nil {
			t.Fatalf("format %d: no pgx encode plan for repository.RepositoryID", formatCode)
		}
		repoBytes, err := encRepo.Encode(repoIn, nil)
		if err != nil {
			t.Fatalf("format %d: encode RepoID: %v", formatCode, err)
		}
		if err := m.Scan(pgtype.TextOID, formatCode, repoBytes, &rec.RepoID); err != nil {
			t.Fatalf("format %d: scan RepoID: %v", formatCode, err)
		}
		if rec.RepoID != repoIn {
			t.Fatalf("format %d: RepoID round-trip got %q want %q", formatCode, rec.RepoID, repoIn)
		}
	}

	var st Store
	if _, err := st.UpsertRepoMirrorConfig(t.Context(), repository.RepoMirrorRecord{
		MachineID: "bad/machine",
		RepoID:    "repo_web",
	}); err == nil {
		t.Fatal("expected invalid MachineID to be rejected before DB access")
	}
	if _, err := st.UpsertRepoMirrorConfig(t.Context(), repository.RepoMirrorRecord{
		MachineID: "dev1",
		RepoID:    "../escape",
	}); err == nil {
		t.Fatal("expected invalid RepoID to be rejected before DB access")
	}
}
