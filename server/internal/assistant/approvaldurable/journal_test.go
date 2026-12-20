package approvaldurable

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/cardpolicy"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestJournalEntryWireShape locks the persisted JSON wire contract. The root
// migration moved the exact struct into this package; field names and omitempty
// behavior must not drift, and the process-local Live marker never serializes.
func TestJournalEntryWireShape(t *testing.T) {
	zero := JournalEntry{ID: "ix_wire"}
	raw, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	// machine_id/session_id and the two time fields have no effective omission
	// (omitempty does not skip a zero time.Time struct); this is the exact
	// historical wire shape the migration must preserve.
	if string(raw) != `{"id":"ix_wire","machine_id":"","session_id":"","created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}` {
		t.Fatalf("minimal wire shape changed: %s", raw)
	}

	waiting := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	full := JournalEntry{
		ID: "ix_full", MachineID: "mac", SessionID: "s1",
		CreatedAt: waiting.Add(-time.Hour), Fingerprint: "digest", Kind: proto.IxPermission,
		Summary: "run", Status: "approved", Result: "done", Finalized: true, Private: true,
		WaitingUntil: waiting, Continuation: true, Accepted: true, UpdatedAt: waiting, Live: true,
	}
	raw, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"id", "machine_id", "session_id", "created_at", "fingerprint", "kind", "summary",
		"status", "result", "finalized", "private", "waiting_until", "continuation",
		"accepted", "updated_at",
	} {
		if _, ok := keys[want]; !ok {
			t.Errorf("wire key %q missing from %s", want, raw)
		}
	}
	if _, ok := keys["live"]; ok {
		t.Fatalf("process-local Live leaked into JSON: %s", raw)
	}
	if _, ok := keys["Live"]; ok {
		t.Fatalf("exported Live name leaked into JSON: %s", raw)
	}
}

func TestJournalBookSaveWritesEmptyArrayAndReloads(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &JournalBook{}
	if err := b.Save(ctx, st); err != nil {
		t.Fatal(err)
	}
	if got := string(st.vals[JournalSetting]); got != "[]" {
		t.Fatalf("empty journal must persist as [], got %q", got)
	}

	now := time.Now().UTC()
	b.SetList([]JournalEntry{{ID: "ix_a", UpdatedAt: now, Result: "r"}})
	b.MarkHandled("ix_a")
	if err := b.Save(ctx, st); err != nil {
		t.Fatal(err)
	}

	loaded := &JournalBook{}
	if err := loaded.Load(ctx, st); err != nil {
		t.Fatal(err)
	}
	if !loaded.Loaded() || len(loaded.List()) != 1 || loaded.List()[0].ID != "ix_a" {
		t.Fatalf("journal did not reload: %+v", loaded.List())
	}
	// The handled set is process-local (it was never serialized in the root
	// either); it survives on the live book but starts empty after a reload.
	if !b.Handled("ix_a") {
		t.Fatal("MarkHandled did not record the id on the live book")
	}
	if loaded.Handled("ix_a") {
		t.Fatal("the process-local handled set must not survive a store reload")
	}
	// Load is idempotent and does not re-read.
	if err := loaded.Load(ctx, st); err != nil {
		t.Fatal(err)
	}
}

func TestJournalBookLoadNilStoreMarksLoaded(t *testing.T) {
	b := &JournalBook{}
	if err := b.Load(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if !b.Loaded() || b.List() != nil {
		t.Fatalf("nil store load should mark loaded with nil list, got loaded=%v list=%v", b.Loaded(), b.List())
	}
	b.ResetLoaded()
	if b.Loaded() || b.List() != nil {
		t.Fatal("ResetLoaded did not clear the read state")
	}
}

func TestJournalMatchesFingerprintAndLegacyCutoff(t *testing.T) {
	ix := detachedGrantCard("ix_match")
	createdAt, fp, err := JournalOccurrence(ix)
	if err != nil || fp == "" {
		t.Fatalf("JournalOccurrence: fp=%q err=%v", fp, err)
	}
	entry := JournalEntry{ID: ix.ID, MachineID: ix.MachineID, SessionID: ix.SessionID, CreatedAt: createdAt, Fingerprint: fp}
	if !entry.Matches(ix) {
		t.Fatal("fingerprinted entry must match its own occurrence")
	}
	changed := ix
	changed.ToolInput = json.RawMessage(`{"command":"different"}`)
	if entry.Matches(changed) {
		t.Fatal("fingerprinted entry must not match a different call")
	}

	legacy := JournalEntry{ID: ix.ID, MachineID: ix.MachineID, SessionID: ix.SessionID, UpdatedAt: createdAt.Add(time.Minute)}
	if !legacy.Matches(ix) {
		t.Fatal("legacy entry with a later update cutoff must match the older card")
	}
	stale := legacy
	stale.UpdatedAt = createdAt.Add(-time.Minute)
	if stale.Matches(ix) {
		t.Fatal("legacy entry with an earlier cutoff must fail closed against a newer card")
	}

	otherID := ix
	otherID.ID = "ix_other"
	if entry.Matches(otherID) {
		t.Fatal("different interaction id must not match")
	}
}

func TestJournalSameOccurrenceAndSameResult(t *testing.T) {
	ix := detachedGrantCard("ix_same")
	createdAt, fp, _ := JournalOccurrence(ix)
	a := JournalEntry{ID: ix.ID, MachineID: "mac", SessionID: "s1", CreatedAt: createdAt, Fingerprint: fp, UpdatedAt: createdAt, Result: "r"}
	b := a
	if !a.SameOccurrence(b) || !a.SameResult(b) {
		t.Fatal("identical entry must be same occurrence and result")
	}
	b.Result = "other"
	if a.SameResult(b) {
		t.Fatal("different result body must not be SameResult")
	}
	b = a
	b.UpdatedAt = createdAt.Add(time.Second)
	if a.SameResult(b) {
		t.Fatal("different update time must not be SameResult")
	}
	legacyA := JournalEntry{ID: "x", MachineID: "m", SessionID: "s", CreatedAt: createdAt}
	legacyB := legacyA
	if !legacyA.SameOccurrence(legacyB) {
		t.Fatal("legacy entries compare equal creation time")
	}
	legacyB.CreatedAt = createdAt.Add(time.Second)
	if legacyA.SameOccurrence(legacyB) {
		t.Fatal("different legacy creation times are different occurrences")
	}
}

func TestJournalResultMarkerStates(t *testing.T) {
	id := "ix_marker"
	cases := []struct {
		name string
		a    JournalEntry
		want string
	}{
		{"resolved maps to applied", JournalEntry{ID: id, Status: "resolved"}, `"status":"applied"`},
		{"restart cancellation is invalidated", JournalEntry{ID: id, Status: "cancelled", Result: journalRestartCancelledText}, `"status":"invalidated"`},
		{"question is invalidated", JournalEntry{ID: id, Kind: proto.IxQuestion, Status: "cancelled"}, `"status":"invalidated"`},
		{"plain denied stays denied", JournalEntry{ID: id, Status: "denied"}, `"status":"denied"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			marker := tc.a.ResultMarker()
			if !strings.Contains(marker, tc.want) {
				t.Fatalf("marker %q does not contain %s", marker, tc.want)
			}
		})
	}
	detached := JournalEntry{ID: id, Status: "approved", Fingerprint: "digest"}
	if marker := detached.ResultMarker(); !strings.Contains(marker, `"summary":"Terminal"`) {
		t.Fatalf("detached marker must carry the fixed Terminal summary, got %q", marker)
	}
}

func TestJournalWaitingPredicatesAndResume(t *testing.T) {
	ix := detachedGrantCard("ix_wait")
	createdAt, fp, _ := JournalOccurrence(ix)
	a := JournalEntry{
		ID: ix.ID, MachineID: ix.MachineID, SessionID: ix.SessionID, CreatedAt: createdAt,
		Fingerprint: fp, WaitingUntil: ix.ExpiresAt,
	}
	if !a.UnansweredDetached() || !a.UnansweredWaiting() || !a.CanResumeDetached(ix) {
		t.Fatal("complete unanswered detachable entry must be resumable")
	}
	answered := a
	answered.Result = "done"
	if answered.UnansweredDetached() || answered.CanResumeDetached(ix) {
		t.Fatal("an answered entry is not waiting")
	}
	noWindow := a
	noWindow.WaitingUntil = time.Time{}
	if noWindow.UnansweredDetached() || noWindow.UnansweredWaiting() {
		t.Fatal("an entry without a decision window is not unanswered-waiting")
	}
	nonDetachable := a
	nonDetachable.Fingerprint = ""
	nonDetachable.CreatedAt = ix.CreatedAt
	ix2 := ix
	ix2.Detachable = false
	if nonDetachable.CanResumeDetached(ix2) {
		t.Fatal("a non-detachable card cannot resume a detached continuation")
	}
}

func TestRecoveredOutcomeClassifies(t *testing.T) {
	id := "ix_rec"
	t.Run("applying is uncertain failure", func(t *testing.T) {
		hStatus, jStatus, text, cancelled := RecoveredOutcome(JournalEntry{ID: id, Status: "applying"})
		if hStatus != "failed" || jStatus != "failed" || cancelled {
			t.Fatalf("got %q %q cancelled=%v", hStatus, jStatus, cancelled)
		}
		if !strings.Contains(text, "uncertain") {
			t.Fatalf("uncertain text missing: %q", text)
		}
	})
	t.Run("empty is our restart cancellation", func(t *testing.T) {
		hStatus, jStatus, text, cancelled := RecoveredOutcome(JournalEntry{ID: id, Status: ""})
		if hStatus != "cancelled" || jStatus != "cancelled" || !cancelled || text != journalRestartCancelledText {
			t.Fatalf("got %q %q %q cancelled=%v", hStatus, jStatus, text, cancelled)
		}
	})
	t.Run("retained prefix is stripped once", func(t *testing.T) {
		body := "the owner denied it"
		a := JournalEntry{ID: id, Status: "denied", Summary: "run",
			Result: cardpolicy.ApprovalResultTextWithSummary(id, "denied", "run", body)}
		hStatus, jStatus, text, cancelled := RecoveredOutcome(a)
		if hStatus != "resolved" || jStatus != "denied" || cancelled {
			t.Fatalf("got %q %q cancelled=%v", hStatus, jStatus, cancelled)
		}
		if text != body {
			t.Fatalf("prefix was not stripped exactly once: %q", text)
		}
	})
	t.Run("status mapping", func(t *testing.T) {
		for status, want := range map[string]string{
			"approved": "resolved", "resolved": "resolved", "covered": "resolved",
			"failed": "failed", "dismissed": "dismissed", "expired": "expired",
			"weird": "cancelled",
		} {
			h, _, _, _ := RecoveredOutcome(JournalEntry{ID: id, Status: status, Result: "x"})
			if h != want {
				t.Errorf("status %q -> history %q, want %q", status, h, want)
			}
		}
	})
}

func TestJournalBookTransitionsAndFailureRollback(t *testing.T) {
	ctx := context.Background()
	ix := detachedGrantCard("ix_flow")
	_, fp, err := JournalOccurrence(ix)
	if err != nil {
		t.Fatal(err)
	}
	st := &grantMemStore{}
	b := &JournalBook{}

	if err := b.Start(ctx, st, ix, ix.CreatedAt, fp, ix.ExpiresAt); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := b.List(); len(got) != 1 || !got[0].Live || !got[0].WaitingUntil.Equal(ix.ExpiresAt) {
		t.Fatalf("Start did not record a live waiting entry: %+v", got)
	}
	if err := b.Applying(ctx, st, ix, ix.CreatedAt, fp); err != nil {
		t.Fatalf("Applying: %v", err)
	}
	if b.List()[0].Status != "applying" {
		t.Fatalf("status = %q, want applying", b.List()[0].Status)
	}
	// A second applying over a failed terminal result is the uncertain sentinel.
	b.List()[0].Result = "already terminal"
	b.List()[0].Status = "failed"
	err = b.Applying(ctx, st, ix, ix.CreatedAt, fp)
	if !errors.Is(err, ErrExecutionUncertain) {
		t.Fatalf("re-applying a failed result error = %v, want ErrExecutionUncertain", err)
	}

	entry, err := b.Finished(ctx, st, ix, ix.CreatedAt, fp, "approved", "ok", true)
	if err != nil {
		t.Fatalf("Finished: %v", err)
	}
	if entry.Status != "approved" || entry.Result == "" || !entry.Finalized {
		t.Fatalf("Finished returned wrong entry: %+v", entry)
	}
	if !b.Handled(ix.ID) {
		t.Fatal("Finished must mark the id handled")
	}
	if changed, err := b.RetireResult(ctx, st, entry); err != nil || !changed {
		t.Fatalf("RetireResult changed=%v err=%v", changed, err)
	}
	if changed, err := b.RetireResult(ctx, st, entry); err != nil || changed {
		t.Fatalf("second RetireResult changed=%v err=%v", changed, err)
	}

	// Aborted removes a still-empty occurrence.
	if err := b.Start(ctx, st, ix, ix.CreatedAt, fp, ix.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	if err := b.Aborted(ctx, st, ix); err != nil {
		t.Fatalf("Aborted: %v", err)
	}
	if len(b.List()) != 0 {
		t.Fatalf("Aborted left entries: %+v", b.List())
	}

	// A persistence failure on Start rolls the in-memory append back.
	st.putErr = errors.New("disk full")
	b.ResetLoaded()
	if err := b.Start(ctx, st, ix, ix.CreatedAt, fp, ix.ExpiresAt); err == nil {
		t.Fatal("Start expected a persistence error")
	}
	if len(b.List()) != 0 {
		t.Fatalf("failed Start must roll back its append, got %+v", b.List())
	}
}

func TestJournalBookFinalizedRollbackAndAdopt(t *testing.T) {
	ctx := context.Background()
	ix := detachedGrantCard("ix_final")
	st := &grantMemStore{}
	b := &JournalBook{}
	if err := b.Start(ctx, st, ix, ix.CreatedAt, "fp", ix.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	entry := b.List()[0]
	if err := b.Finalized(ctx, st, entry); err != nil {
		t.Fatalf("Finalized: %v", err)
	}
	if !b.List()[0].Finalized {
		t.Fatal("Finalized flag not set")
	}
	// Idempotent: a second call is a no-op and does not save again.
	puts := st.puts
	if err := b.Finalized(ctx, st, b.List()[0]); err != nil {
		t.Fatal(err)
	}
	if st.puts != puts {
		t.Fatal("already-finalized entry must not be persisted again")
	}

	// Adopt a terminal outcome from history.
	adopted, err := b.AdoptRecoveredTerminal(ctx, st, entry, ix, "denied", nil)
	if err != nil {
		t.Fatalf("AdoptRecoveredTerminal: %v", err)
	}
	if adopted.Status != "denied" || !strings.Contains(adopted.Result, "preserved") {
		t.Fatalf("adopted entry wrong: %+v", adopted)
	}

	// A missing occurrence errors.
	if _, err := b.AdoptRecoveredTerminal(ctx, st, JournalEntry{ID: "missing"}, ix, "denied", nil); err == nil {
		t.Fatal("adopting a missing entry must fail")
	}
}

func TestJournalBookFinalizedRollsBackOnSaveFailure(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &JournalBook{}
	b.SetList([]JournalEntry{{ID: "ix_rb", UpdatedAt: time.Now().UTC()}})
	st.putErr = errors.New("write failed")
	err := b.Finalized(ctx, st, b.List()[0])
	if err == nil {
		t.Fatal("Finalized expected a persistence error")
	}
	if b.List()[0].Finalized {
		t.Fatal("a failed Finalized write must roll the flag back")
	}
}

// TestJournalRestartTerminalize pins the startup reconciliation mapping: an
// interrupted apply becomes the honest uncertain failure, every other unfinished
// entry becomes the restart cancellation, and a result already recorded is left
// untouched. It also guards the legacy-occurrence cutoff preservation.
func TestJournalRestartTerminalize(t *testing.T) {
	old := time.Now().UTC().Add(-time.Hour)

	t.Run("already terminal is a no-op", func(t *testing.T) {
		a := &JournalEntry{ID: "ix_done", Status: "failed", Result: "already recorded", UpdatedAt: old}
		if a.RestartTerminalize("backfill") {
			t.Fatal("an entry with a result must not be terminalized again")
		}
		if a.Result != "already recorded" || a.Summary != "" || !a.UpdatedAt.Equal(old) {
			t.Fatalf("terminal entry mutated: %+v", a)
		}
	})

	t.Run("applying becomes uncertain failure and backfills summary", func(t *testing.T) {
		a := &JournalEntry{ID: "ix_apply", Status: "applying", CreatedAt: old, UpdatedAt: old}
		if !a.RestartTerminalize("safe summary") {
			t.Fatal("an unfinished applying entry must be terminalized")
		}
		if a.Status != "failed" {
			t.Fatalf("applying status = %q, want failed", a.Status)
		}
		if a.Summary != "safe summary" {
			t.Fatalf("summary = %q, want the backfilled safe summary", a.Summary)
		}
		if !strings.Contains(a.Result, "ix_apply") || !strings.Contains(a.Result, journalUncertainApplyText) {
			t.Fatalf("uncertain failure result missing id/warning: %q", a.Result)
		}
		if !a.UpdatedAt.After(old) {
			t.Fatal("a canonical occurrence must refresh UpdatedAt")
		}
		_, journalStatus, _, restartCancelled := RecoveredOutcome(*a)
		if journalStatus != "failed" || restartCancelled {
			t.Fatalf("uncertain apply classified as %q restartCancelled=%v", journalStatus, restartCancelled)
		}
	})

	t.Run("waiting becomes restart cancellation and keeps its summary", func(t *testing.T) {
		a := &JournalEntry{ID: "ix_wait", Status: "waiting", Summary: "existing summary", Fingerprint: "fp", UpdatedAt: old}
		if !a.RestartTerminalize("backfill") {
			t.Fatal("an unfinished waiting entry must be terminalized")
		}
		if a.Status != "cancelled" {
			t.Fatalf("waiting status = %q, want cancelled", a.Status)
		}
		if a.Summary != "existing summary" {
			t.Fatalf("an existing summary must not be overwritten: %q", a.Summary)
		}
		if !strings.HasSuffix(a.Result, journalRestartCancelledText) {
			t.Fatalf("cancellation result must carry the restart wording: %q", a.Result)
		}
		if !a.UpdatedAt.After(old) {
			t.Fatal("a fingerprinted occurrence must refresh UpdatedAt")
		}
		_, journalStatus, _, restartCancelled := RecoveredOutcome(*a)
		if journalStatus != "cancelled" || !restartCancelled {
			t.Fatalf("restart cancellation classified as %q restartCancelled=%v", journalStatus, restartCancelled)
		}
	})

	t.Run("legacy occurrence keeps its cutoff UpdatedAt", func(t *testing.T) {
		a := &JournalEntry{ID: "ix_legacy", Status: "waiting", UpdatedAt: old}
		a.RestartTerminalize("backfill")
		if !a.UpdatedAt.Equal(old) {
			t.Fatalf("legacy UpdatedAt changed from %v to %v; it is the occurrence cutoff", old, a.UpdatedAt)
		}
	})
}
