package db

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nwverse/persona/server/internal/proto"
)

// The second manager acts after the first has read its startup inventory, at
// the point where pgx is about to send the stale-card update to Postgres.
type beforeStaleInteractionUpdate func(context.Context)

func (f beforeStaleInteractionUpdate) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if data.SQL == cancelPendingSQL {
		f(ctx)
	}
	return ctx
}

func (beforeStaleInteractionUpdate) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
}

func TestInteractionStartupKeepsNewAndReclaimedCards(t *testing.T) {
	writer, ctx := open(t), t.Context()
	at := time.Now().UTC()
	put := func(id string, resumable bool) {
		t.Helper()
		ix := proto.Interaction{ID: id, MachineID: "mac", SessionID: "source", Kind: proto.IxQuestion,
			CreatedAt: at, ExpiresAt: at.Add(time.Hour), Resumable: resumable}
		if err := writer.InsertInteraction(ctx, ix); err != nil {
			t.Fatal(err)
		}
	}
	put("already-resumable", true)
	put("stale", false)
	put("reclaimed", false)
	put("answered", false)

	called := 0
	cfg := writer.pool.Config()
	cfg.ConnConfig.Tracer = beforeStaleInteractionUpdate(func(ctx context.Context) {
		called++
		put("new-review", true)
		put("new-question", false)
		if ok, err := writer.MarkInteractionResumable(ctx, "reclaimed"); err != nil || !ok {
			t.Fatalf("reclaim existing card: %t, %v", ok, err)
		}
		if err := writer.FinishInteraction(ctx, "answered", "dismissed", &proto.Resolution{Dismiss: true}); err != nil {
			t.Fatal(err)
		}
	})
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	restarting := &DB{pool: wrapPool(pool)}
	kept, cancelled, err := restarting.ExpireStaleInteractions(ctx)
	if err != nil || called != 1 || len(kept) != 1 || kept[0].ID != "already-resumable" || len(cancelled) != 1 || cancelled[0].ID != "stale" {
		t.Fatalf("restart kept=%+v cancelled=%v concurrent updates=%d err=%v", kept, cancelled, called, err)
	}
	for _, id := range []string{"already-resumable", "reclaimed", "new-review", "new-question"} {
		status, outcome, err := writer.InteractionOutcome(ctx, id)
		if err != nil || status != "pending" || outcome != nil {
			t.Fatalf("%s outcome = %q, %+v, %v", id, status, outcome, err)
		}
	}
	if status, r, err := writer.InteractionOutcome(ctx, "answered"); err != nil || status != "dismissed" || r == nil || !r.Dismiss {
		t.Fatalf("owner's answer = %q, %+v, %v", status, r, err)
	}
}

func TestSkippedCodexQuestionFollowsCallOccurrenceAcrossCardIDs(t *testing.T) {
	d, ctx := open(t), t.Context()
	at := time.Date(2026, 11, 9, 10, 0, 0, 123, time.UTC)
	ix := proto.Interaction{
		ID: "cxq_original", MachineID: "computer", SessionID: "session", ToolUseID: "call_example",
		Agent: "codex", Kind: proto.IxQuestion, ToolName: "request_user_input_async", CreatedAt: at,
	}
	check := func(ix proto.Interaction, want bool) {
		t.Helper()
		if got, err := d.SkippedCodexQuestion(ctx, ix); err != nil || got != want {
			t.Fatalf("skip lookup for %+v = %t, %v, want %t", ix, got, err, want)
		}
	}
	if err := d.InsertInteraction(ctx, ix); err != nil {
		t.Fatal(err)
	}
	check(ix, false)
	if matched, _, err := d.FinishInteractionOccurrence(ctx, ix, "cancelled", &proto.Resolution{Cancel: true}); err != nil || !matched {
		t.Fatalf("finish skip matched=%t, err=%v", matched, err)
	}
	remaining := ix
	remaining.ID = "cxq_remaining"
	check(remaining, true)
	remaining.CreatedAt = at.Add(time.Nanosecond)
	check(remaining, false)
	remaining.CreatedAt, remaining.MachineID = at, "other-computer"
	check(remaining, false)
	remaining.MachineID, remaining.SessionID = ix.MachineID, "other-session"
	check(remaining, false)
	remaining.SessionID, remaining.ToolUseID = ix.SessionID, "other-call"
	check(remaining, false)
}
