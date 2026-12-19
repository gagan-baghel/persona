package db

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestTimelineTurnJudgmentsRoundTripAndPrune(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-95 * 24 * time.Hour)

	const (
		machine = wireids.MachineID("m-test")
		session = wireids.SessionID("chat-1")
	)

	rows := []TimelineTurnJudgment{
		{
			MachineID:     machine,
			SessionID:     session,
			History:       "h1",
			ItemID:        proto.UserInputItemID("u1#0"),
			Seq:           1,
			ContentHash:   "hash-1",
			PromptVersion: 1,
			ModelFP:       "fp-a",
			Marks:         []string{proto.MarkDecision},
			Reason:        "User picked Option B.",
			JudgedAt:      now,
		},
		{
			MachineID:     machine,
			SessionID:     session,
			History:       "h1",
			ItemID:        proto.UserInputItemID("u2#0"),
			Seq:           3,
			ContentHash:   "hash-2",
			PromptVersion: 1,
			ModelFP:       "fp-a",
			Marks:         nil, // ordinary turn cached with empty marks
			JudgedAt:      old,
		},
		{
			// Separate history token (e.g. after rewind) must stay isolated.
			MachineID:     machine,
			SessionID:     session,
			History:       "h2",
			ItemID:        proto.UserInputItemID("u1#0"),
			Seq:           1,
			ContentHash:   "hash-1-rewound",
			PromptVersion: 1,
			ModelFP:       "fp-a",
			Marks:         []string{proto.MarkConclusion},
			JudgedAt:      now,
		},
	}
	if err := d.UpsertTimelineTurnJudgments(ctx, rows); err != nil {
		t.Fatalf("UpsertTimelineTurnJudgments: %v", err)
	}

	got, err := d.TimelineTurnJudgments(ctx, machine, session, "h1")
	if err != nil {
		t.Fatalf("TimelineTurnJudgments(h1): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("h1 count = %d, want 2: %+v", len(got), got)
	}
	r1 := got["u1#0"]
	if !slices.Equal(r1.Marks, []string{proto.MarkDecision}) || r1.ContentHash != "hash-1" || r1.PromptVersion != 1 || r1.Reason != "User picked Option B." {
		t.Fatalf("u1#0 = %+v", r1)
	}
	r2 := got["u2#0"]
	if len(r2.Marks) != 0 || r2.ContentHash != "hash-2" {
		t.Fatalf("u2#0 = %+v", r2)
	}

	// Upsert updates existing row in place on content/prompt change.
	if err := d.UpsertTimelineTurnJudgments(ctx, []TimelineTurnJudgment{{
		MachineID:     machine,
		SessionID:     session,
		History:       "h1",
		ItemID:        proto.UserInputItemID("u1#0"),
		Seq:           1,
		ContentHash:   "hash-1-v2",
		PromptVersion: 2,
		ModelFP:       "fp-b",
		Marks:         []string{proto.MarkDecision, proto.MarkConclusion},
		Reason:        "Finalized plan and summary.",
		JudgedAt:      now,
	}}); err != nil {
		t.Fatalf("UpsertTimelineTurnJudgments update: %v", err)
	}
	got, err = d.TimelineTurnJudgments(ctx, machine, session, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got["u1#0"].Marks, []string{proto.MarkDecision, proto.MarkConclusion}) || got["u1#0"].PromptVersion != 2 {
		t.Fatalf("updated u1#0 = %+v", got["u1#0"])
	}

	// Rewound history h2 stays unaffected.
	gotH2, err := d.TimelineTurnJudgments(ctx, machine, session, "h2")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotH2) != 1 || !slices.Equal(gotH2["u1#0"].Marks, []string{proto.MarkConclusion}) {
		t.Fatalf("h2 = %+v", gotH2)
	}

	// Prune older than 90 days drops u2#0 and keeps fresh rows.
	pruned, err := d.PruneTimelineTurnJudgments(ctx, now.Add(-90*24*time.Hour))
	if err != nil {
		t.Fatalf("PruneTimelineTurnJudgments: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("pruned = %d, want 1", pruned)
	}
	got, err = d.TimelineTurnJudgments(ctx, machine, session, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["u1#0"].ItemID != "u1#0" {
		t.Fatalf("after prune h1 = %+v", got)
	}
}
