package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func testSwitchIntent(t *testing.T, home string) SwitchIntent {
	t.Helper()
	intent, err := NewSwitchIntent(NewCandidateID(), filepath.Join(home, "backup"), []string{"hub", "local manager"},
		[]string{filepath.Join(home, "persona-hub.prev")})
	if err != nil {
		t.Fatal(err)
	}
	return intent
}

func TestInstallStateBeforeAndAfterCommitBoundary(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	store := InstallStateAt(home)
	if got, err := store.ClaimRollback(AttemptID{}); got != OrdinaryRollback() || err != nil {
		t.Fatalf("fresh install: %v, %v", got, err)
	}
	if _, err := os.Stat(store.dir); !os.IsNotExist(err) {
		t.Fatalf("ordinary rollback touched the filesystem: %v", err)
	}
	intent := testSwitchIntent(t, home)
	id, err := store.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkMayCommit(id); err != nil {
		t.Fatal(err)
	}
	store = InstallStateAt(home)
	status, err := store.Inspect()
	if err != nil || !status.BlocksRollback() || status.Phase() != MayCommit() || status.AttemptID() != id || status.CandidateID() != intent.CandidateID() {
		t.Fatalf("restart lost the commit marker: %+v, %v", status, err)
	}
	if got, err := store.ClaimRollback(id); got != RollbackBlocked() || err != nil {
		t.Fatalf("rollback with a possible commit: %v, %v", got, err)
	}
	assertRecoveryDiagnostic(t, store, "may_commit", "persona-hub.prev")
	if err := store.MarkMayCommit(id); !errors.Is(err, ErrInstallTransition) {
		t.Fatalf("same attempt reacquired commit permission: %v", err)
	}
	if err := store.RecordCommitUnknown(id); err != nil {
		t.Fatal(err)
	}
	assertRecoveryDiagnostic(t, store, "commit_unknown", "backup", "local manager", "persona-hub.prev", "restore")
	if err := store.RecordCommitted(id); err != nil {
		t.Fatal(err)
	}
	assertRecoveryDiagnostic(t, store, "committed", "persona-hub.prev")
	if got, err := InstallStateAt(home).ClaimRollback(id); got != RollbackBlocked() || err != nil {
		t.Fatalf("rollback after confirmed commit: %v, %v", got, err)
	}
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != attemptFile && entry.Name() != ".lock" {
			t.Errorf("new attempt left a second record: %s", entry.Name())
		}
	}
}

func TestInstallStateInterruptedWriteAndStaleAttempt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	store := InstallStateAt(home)
	intent := testSwitchIntent(t, home)
	first, err := store.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	// A process cut off before rename leaves an unfinished temp file. The final record stays whole.
	if err := os.WriteFile(store.path(attemptFile)+".tmp-crash", []byte(`{"phase":"may_commit`), 0o600); err != nil {
		t.Fatal(err)
	}
	store = InstallStateAt(home)
	status, err := store.Inspect()
	if err != nil || status.Phase() != Prepared() {
		t.Fatalf("interrupted write changed the active attempt: %v, %v", status.Phase(), err)
	}
	if got, err := store.ClaimRollback(first); got != PreviousProgramRollback() || err != nil {
		t.Fatalf("pre-commit rollback: %v, %v", got, err)
	}
	if got, err := InstallStateAt(home).ClaimRollback(first); got != PreviousProgramRollback() || err != nil {
		t.Fatalf("restart lost the rollback claim: %v, %v", got, err)
	}
	if err := store.MarkMayCommit(first); !errors.Is(err, ErrInstallTransition) {
		t.Fatalf("commit after rollback claim: %v", err)
	}
	if err := store.Resolve(first); err != nil {
		t.Fatal(err)
	}
	second, err := store.Begin(intent)
	if err != nil || first == second {
		t.Fatalf("new attempt ID %q, %v", second, err)
	}
	for _, stale := range []AttemptID{{}, first} {
		if got, err := store.ClaimRollback(stale); got != RollbackBlocked() || !errors.Is(err, ErrInstallTransition) {
			t.Fatalf("stale rollback %q: %v, %v", stale, got, err)
		}
		if err := store.MarkMayCommit(stale); !errors.Is(err, ErrInstallTransition) {
			t.Fatalf("stale commit %q: %v", stale, err)
		}
		if err := store.Resolve(stale); !errors.Is(err, ErrInstallTransition) {
			t.Fatalf("stale resolution %q: %v", stale, err)
		}
	}
	status, err = store.Inspect()
	if err != nil || status.AttemptID() != second || status.Phase() != Prepared() {
		t.Fatalf("the stale attempt modified the new one: %+v, %v", status, err)
	}
}

func TestInstallStateInvalidAttemptRequiresRecovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, path string)
	}{
		{"half-written", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(`{"version":1`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"unknown version", func(t *testing.T, path string) {
			damageInstallRecord(t, path, func(r *installRecord) { r.Version++ })
		}},
		{"unknown phase", func(t *testing.T, path string) {
			damageInstallRecord(t, path, func(r *installRecord) { r.Phase = "new_phase" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			store := InstallStateAt(home)
			if _, err := store.Begin(testSwitchIntent(t, home)); err != nil {
				t.Fatal(err)
			}
			tc.damage(t, store.path(attemptFile))
			store = InstallStateAt(home)
			status, err := store.Inspect()
			if status.Phase() != RecoveryBlocked() || !errors.Is(err, ErrInstallState) {
				t.Fatalf("read an invalid attempt as ordinary startup: %v, %v", status.Phase(), err)
			}
			if got, err := store.ClaimRollback(AttemptID{}); got != RollbackBlocked() || !errors.Is(err, ErrInstallState) {
				t.Fatalf("rollback from invalid attempt: %v, %v", got, err)
			}
			if _, err := os.Stat(store.path(legacyRecoveryFile)); !os.IsNotExist(err) {
				t.Fatalf("inspection wrote a checklist for a damaged journal: %v", err)
			}
			if _, err := store.Begin(testSwitchIntent(t, home)); !errors.Is(err, ErrInstallState) {
				t.Fatalf("another attempt replaced invalid evidence: %v", err)
			}
		})
	}
}

func TestInspectLegacyJournalIsReadOnly(t *testing.T) {
	t.Parallel()
	for _, orphan := range []bool{false, true} {
		home := t.TempDir()
		store := InstallStateAt(home)
		if err := os.Mkdir(store.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		r := installRecord{Version: installFormat, AttemptID: newInstallID(), Phase: commitUnknown,
			installMaterial: testSwitchIntent(t, home).material}
		wantPhase := CommitUnknown()
		path := store.path(attemptFile)
		if orphan {
			wantPhase = RecoveryBlocked()
			path = store.path(legacyRecoveryFile)
			r.Reason = "commit_unknown"
		}
		if err := writeInstallJSON(path, r); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		status, err := store.Inspect()
		if status.Phase() != wantPhase || status.AttemptID().id != r.AttemptID || !status.BlocksRollback() ||
			errors.Is(err, ErrInstallState) != orphan || store.DiagnosticPath() != path {
			t.Fatalf("legacy inspection: phase=%s, error=%v, diagnostic path=%s", status.Phase(), err, store.DiagnosticPath())
		}
		after, err := os.ReadFile(path)
		entries, listErr := os.ReadDir(store.dir)
		if err != nil || listErr != nil || len(entries) != 1 || string(before) != string(after) {
			t.Fatalf("inspection changed the journal: %v, %v, %v", entries, err, listErr)
		}
		if orphan {
			if verdict, err := store.ClaimRollback(status.AttemptID()); verdict != RollbackBlocked() || !errors.Is(err, ErrInstallState) {
				t.Fatalf("orphaned checklist allowed rollback: %v, %v", verdict, err)
			}
		}
	}
}

func damageInstallRecord(t *testing.T, path string, f func(*installRecord)) {
	t.Helper()
	var record installRecord
	if err := readInstallJSON(path, &record); err != nil {
		t.Fatal(err)
	}
	f(&record)
	if err := writeInstallJSON(path, record); err != nil {
		t.Fatal(err)
	}
}

func TestInstallStateRollbackAndCommitAreMutuallyExclusive(t *testing.T) {
	t.Parallel()
	for range 20 {
		home := t.TempDir()
		store := InstallStateAt(home)
		id, err := store.Begin(testSwitchIntent(t, home))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var commitErr, rollbackErr error
		var verdict RollbackVerdict
		start := make(chan struct{})
		wg.Go(func() {
			<-start
			commitErr = InstallStateAt(home).MarkMayCommit(id)
		})
		wg.Go(func() {
			<-start
			verdict, rollbackErr = InstallStateAt(home).ClaimRollback(id)
		})
		close(start)
		wg.Wait()
		switch {
		case rollbackErr != nil:
			t.Fatal(rollbackErr)
		case commitErr == nil && verdict == RollbackBlocked():
		case errors.Is(commitErr, ErrInstallTransition) && verdict == PreviousProgramRollback():
		default:
			t.Fatalf("commit %v and rollback %v should have exactly one winner", commitErr, verdict)
		}
	}
}

func assertRecoveryDiagnostic(t *testing.T, store InstallState, parts ...string) {
	t.Helper()
	data, err := os.ReadFile(store.DiagnosticPath())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.DiagnosticPath())
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("diagnostic is not private: %v, %v", info, err)
	}
	var diagnostic installRecord
	if err := json.Unmarshal(data, &diagnostic); err != nil ||
		diagnostic.Backup != filepath.Join(store.home, "backup") ||
		len(diagnostic.Databases) != 2 || len(diagnostic.PreviousPrograms) != 1 ||
		diagnostic.PreviousPrograms[0] != filepath.Join(store.home, "persona-hub.prev") {
		t.Fatalf("diagnostic lost the local recovery material: %+v, %v", diagnostic, err)
	}
	for _, part := range parts {
		if !strings.Contains(string(data), part) {
			t.Errorf("recovery diagnostic missing %q", part)
		}
	}
}

func TestCutoverJournalChecksIntentAndDeadlineUnderLock(t *testing.T) {
	home := t.TempDir()
	s := InstallStateAt(home)
	change := databaseChange{Part: "manager", Identity: "fixture", From: 1, To: 3}
	plan := CutoverPlan{changes: []databaseChange{change}}
	intent := testSwitchIntent(t, home).WithCutover(plan, 2)
	id, err := s.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkQuiesced(id); err != nil {
		t.Fatal(err)
	}
	status, err := s.Inspect()
	if err != nil || status.Intent().Cutover().StartupGeneration(db.ManagerMigrationTrack(), 1) != 3 {
		t.Fatalf("lost the selected range on handoff: %v", err)
	}
	short, cancel := context.WithTimeout(t.Context(), minimumCommitBudget/2)
	defer cancel()
	if err := s.markCutoverMayCommit(short, status); !errors.Is(err, context.DeadlineExceeded) || short.Err() != nil {
		t.Fatalf("admitted with insufficient time remaining: %v", err)
	}

	// An older process wrote back the same attempt without the new field during backup.
	record := status.record
	record.Changes = slices.Clone(record.Changes)
	record.Changes[0].To = 0
	if err := writeInstallJSON(s.DiagnosticPath(), record); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	if err := s.markCutoverMayCommit(ctx, status); !errors.Is(err, ErrInstallTransition) {
		t.Fatalf("stale attempt crossed the fence: %v", err)
	}
	if err := s.RollbackPrograms(id.String(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
