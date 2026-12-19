package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func attentionTimePtr(at time.Time) *time.Time { return &at }

func TestAttentionDecisionResponseRowsRealPostgres(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	since := now.Add(-24 * time.Hour)
	for _, id := range []string{"todo_card", "todo_ask_expired", "todo_active", "todo_ask_missing"} {
		if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "private title", Notes: "private notes", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-48 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	insertInteraction := func(id string, created time.Time, notified *time.Time) {
		t.Helper()
		ix := proto.Interaction{ID: id, MachineID: "private-machine", SessionID: "private-session", Kind: proto.IxQuestion, CreatedAt: created}
		if err := d.InsertInteraction(ctx, ix); err != nil {
			t.Fatal(err)
		}
		if notified != nil {
			if err := d.MarkConfirmationNotified(ctx, id, created, *notified, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	futureNotice := now.Add(time.Hour)
	insertInteraction("ix_card", now.Add(-12*time.Hour), attentionTimePtr(now.Add(-11*time.Hour)))
	insertInteraction("ix_expired", now.Add(-10*time.Hour), nil)
	insertInteraction("ix_invalid", now.Add(-8*time.Hour), &futureNotice)
	insertInteraction("ix_old", now.Add(-30*time.Hour), nil)

	decisions := []TodoDecisionRow{
		{ID: "dec_card_first", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_card", CreatedAt: now.Add(-9 * time.Hour)},
		{ID: "dec_card_superseding", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_card", CreatedAt: now.Add(-8 * time.Hour), SupersedesID: "dec_card_first"},
		{ID: "dec_manual_expired", TodoID: "todo_ask_expired", Source: DecisionManual, CreatedAt: now.Add(-6 * time.Hour)},
		{ID: "dec_thread_expired", TodoID: "todo_ask_expired", Source: DecisionThread, CreatedAt: now.Add(-5 * time.Hour)},
		{ID: "dec_manual_active", TodoID: "todo_active", Source: DecisionManual, CreatedAt: now.Add(-7 * time.Hour)},
		{ID: "dec_thread_active", TodoID: "todo_active", Source: DecisionThread, CreatedAt: now.Add(-7 * time.Hour)},
		{ID: "dec_agent", TodoID: "todo_card", Source: DecisionAgent, SourceMessage: "ix_card", CreatedAt: now.Add(-4 * time.Hour)},
		{ID: "dec_outcome", TodoID: "todo_card", Source: DecisionOutcome, CreatedAt: now.Add(-4 * time.Hour)},
		{ID: "dec_missing_card", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_missing", CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "dec_missing_expired", TodoID: "todo_ask_missing", Source: DecisionManual, CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "dec_invalid_clock", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_invalid", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "dec_old", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_old", CreatedAt: now.Add(-29 * time.Hour)},
		{ID: "dec_future", TodoID: "todo_card", Source: DecisionCard, SourceMessage: "ix_card", CreatedAt: now.Add(time.Hour)},
	}
	for i, row := range decisions {
		row.Question = fmt.Sprintf("private question %d", i)
		row.Choice = "private choice"
		inserted, err := d.InsertTodoDecision(ctx, row)
		if err != nil || !inserted {
			t.Fatalf("insert %s: inserted=%v err=%v", row.ID, inserted, err)
		}
	}

	got, err := d.AttentionDecisionResponseRows(ctx, since, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("rows = %+v, want card+superseded, expired manual+thread, and invalid-clock card", got)
	}
	want := []struct {
		todo                    string
		question, asked, answer time.Time
	}{
		{"todo_card", now.Add(-12 * time.Hour), now.Add(-11 * time.Hour), now.Add(-9 * time.Hour)},
		{"todo_card", now.Add(-12 * time.Hour), now.Add(-11 * time.Hour), now.Add(-8 * time.Hour)},
		{"todo_ask_expired", now.Add(-10 * time.Hour), now.Add(-10 * time.Hour), now.Add(-6 * time.Hour)},
		{"todo_ask_expired", now.Add(-10 * time.Hour), now.Add(-10 * time.Hour), now.Add(-5 * time.Hour)},
		{"todo_card", now.Add(-8 * time.Hour), futureNotice, now.Add(-2 * time.Hour)},
	}
	for i, want := range want {
		row := got[i]
		if string(row.TodoID) != want.todo || !row.QuestionAt.Equal(want.question) || !row.AskedAt.Equal(want.asked) || !row.AnsweredAt.Equal(want.answer) {
			t.Errorf("row %d = %+v, want %+v", i, row, want)
		}
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private") {
		t.Fatalf("decision projection leaked content: %s", encoded)
	}
}

func TestAttentionTodoRowsRealPostgres(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	since := now.Add(-24 * time.Hour)
	rows := []TodoRow{
		{ID: "todo_ask_open_expired", CreatedAt: now.Add(-10 * time.Hour), LifecycleState: ItemLifecycleExpired},
		{ID: "todo_ask_open_active", CreatedAt: now.Add(-9 * time.Hour), LifecycleState: ItemLifecycleActive},
		{ID: "todo_open_active", CreatedAt: now.Add(-8 * time.Hour), LifecycleState: ItemLifecycleActive},
		{ID: "todo_owner", CreatedAt: now.Add(-20 * time.Hour), DoneAt: attentionTimePtr(since)},
		{ID: "todo_auto", CreatedAt: now.Add(-19 * time.Hour), DoneAt: attentionTimePtr(now), DoneBy: DoneByAuto},
		{ID: "todo_review", CreatedAt: now.Add(-18 * time.Hour), DoneAt: attentionTimePtr(now.Add(-2 * time.Hour)), DoneBy: DoneByReview},
		{ID: "todo_cancelled", CreatedAt: now.Add(-17 * time.Hour), DoneAt: attentionTimePtr(now.Add(-3 * time.Hour)), DoneBy: DoneByCancelled},
		{ID: "todo_failed", CreatedAt: now.Add(-16 * time.Hour), DoneAt: attentionTimePtr(now.Add(-4 * time.Hour)), StartError: "private failure"},
		{ID: "todo_ask_closed", CreatedAt: now.Add(-15 * time.Hour), DoneAt: attentionTimePtr(now.Add(-5 * time.Hour))},
		{ID: "todo_old", CreatedAt: now.Add(-40 * time.Hour), DoneAt: attentionTimePtr(now.Add(-30 * time.Hour))},
		{ID: "todo_future", CreatedAt: now.Add(-14 * time.Hour), DoneAt: attentionTimePtr(now.Add(time.Hour))},
	}
	for _, row := range rows {
		row.Title, row.Notes = "private title", "private notes"
		row.UpdatedAt = row.CreatedAt
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatalf("create %s: %v", row.ID, err)
		}
	}
	got, err := d.AttentionTodoRows(ctx, since, now)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]AttentionTodo, len(got))
	for _, row := range got {
		byID[string(row.ID)] = row
	}
	if len(got) != 8 {
		t.Fatalf("rows = %+v, want two open asks plus six in-window closures", got)
	}
	for _, id := range []string{"todo_ask_open_expired", "todo_ask_open_active", "todo_owner", "todo_auto", "todo_review", "todo_cancelled", "todo_failed", "todo_ask_closed"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	for _, id := range []string{"todo_open_active", "todo_old", "todo_future"} {
		if _, ok := byID[id]; ok {
			t.Errorf("out-of-caliber row %s returned", id)
		}
	}
	expired := byID["todo_ask_open_expired"]
	if !expired.Open || expired.Lifecycle != ItemLifecycleExpired || !expired.DoneAt.Equal(expired.CreatedAt) {
		t.Errorf("open expired ask = %+v", expired)
	}
	if active := byID["todo_ask_open_active"]; !active.Open || active.Lifecycle != ItemLifecycleActive {
		t.Errorf("open active ask = %+v", active)
	}
	if owner := byID["todo_owner"]; owner.Open || !owner.DoneAt.Equal(since) {
		t.Errorf("inclusive since closure = %+v", owner)
	}
	if automatic := byID["todo_auto"]; automatic.Open || !automatic.DoneAt.Equal(now) || automatic.DoneBy != DoneByAuto {
		t.Errorf("inclusive until closure = %+v", automatic)
	}
	if failed := byID["todo_failed"]; !failed.Failed {
		t.Errorf("failed closure did not retain its content-free failure bit: %+v", failed)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private") {
		t.Fatalf("todo projection leaked content: %s", encoded)
	}
}

// Real Postgres pins the production PR2a adapter: only state/created_at cross the DB seam,
// inclusive window bounds hold, and a schema without the table returns an ordinary source error.
func TestAttentionReconcileProposalsRealPostgres(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, migratedDatabase(t, AllSets), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	since := now.Add(-time.Hour)
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo_attention_reconcile", Title: "private title", CreatedAt: since.Add(-time.Hour), UpdatedAt: since.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	decided := now
	proposals := []TodoReconcileProposal{
		{ID: "rcp_attention_1", State: TodoReconcileProposalProposed, CreatedAt: since},
		{ID: "rcp_attention_2", State: TodoReconcileProposalDismissed, CreatedAt: now.Add(-30 * time.Minute), DecidedAt: &decided},
		{ID: "rcp_attention_3", State: TodoReconcileProposalConfirmed, CreatedAt: now, DecidedAt: &decided},
		{ID: "rcp_attention_old", State: TodoReconcileProposalProposed, CreatedAt: since.Add(-time.Microsecond)},
	}
	for i, row := range proposals {
		row.TodoID = "todo_attention_reconcile"
		row.EvidenceFingerprint = fmt.Sprintf("%064x", i+1)
		row.Payload = json.RawMessage(`{"private":"payload and proof must not cross the attention seam"}`)
		created, err := d.CreateTodoReconcileProposal(ctx, row)
		if err != nil || !created {
			t.Fatalf("create %s: created=%v err=%v", row.ID, created, err)
		}
	}

	got, err := d.AttentionReconcileProposals(ctx, since, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("rows = %+v, want three in-window proposals", got)
	}
	wantStates := []string{TodoReconcileProposalProposed, TodoReconcileProposalDismissed, TodoReconcileProposalConfirmed}
	wantTimes := []time.Time{since, now.Add(-30 * time.Minute), now}
	for i := range got {
		if string(got[i].Status) != wantStates[i] || !got[i].CreatedAt.Equal(wantTimes[i]) {
			t.Errorf("row %d = %+v, want state=%s created_at=%s", i, got[i], wantStates[i], wantTimes[i])
		}
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(encoded); strings.Contains(text, "private") || strings.Contains(text, "todo_attention_reconcile") || strings.Contains(text, "proof") {
		t.Fatalf("content-free projection leaked PR2a content: %s", text)
	}
	empty, err := d.AttentionReconcileProposals(ctx, now.Add(time.Microsecond), now.Add(2*time.Microsecond))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty window = %+v err=%v", empty, err)
	}

	if _, err := d.pool.Exec(ctx, `DROP TABLE todo_reconcile_proposals`); err != nil {
		t.Fatal(err)
	}
	if rows, err := d.AttentionReconcileProposals(ctx, since, now); err == nil || rows != nil {
		t.Fatalf("missing table = rows %+v err %v, want nil rows and a source error", rows, err)
	}
}
