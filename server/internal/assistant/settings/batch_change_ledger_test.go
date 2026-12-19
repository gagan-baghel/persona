package settings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSelectedBatchIndexesRejectsUnknownDuplicateAndCrossCard(t *testing.T) {
	entries := []BatchCardEntry{
		NewBatchCardEntry("A", "a", "set", "a", nil, nil, false, "da"),
		NewBatchCardEntry("B", "b", "set", "b", nil, nil, false, "db"),
	}
	ids := []string{entries[0].ChangeID(), entries[1].ChangeID()}
	if chosen, err := SelectedBatchIndexes(entries, nil); err != nil || len(chosen) != 2 {
		t.Fatalf("nil selection = %v, %v; want both", chosen, err)
	}
	if chosen, err := SelectedBatchIndexes(entries, &ids); err != nil || len(chosen) != 2 {
		t.Fatalf("all explicit selection = %v, %v", chosen, err)
	}
	empty := []string{}
	if chosen, err := SelectedBatchIndexes(entries, &empty); err != nil || len(chosen) != 0 {
		t.Fatalf("empty selection = %v, %v; want none", chosen, err)
	}
	duplicate := []string{ids[0], ids[0]}
	if _, err := SelectedBatchIndexes(entries, &duplicate); !errors.Is(err, ErrInvalidChangeSelection) {
		t.Fatalf("duplicate selection err = %v", err)
	}
	crossCard := []string{BatchChangeID("a", "set", "another-card-digest")}
	if _, err := SelectedBatchIndexes(entries, &crossCard); !errors.Is(err, ErrInvalidChangeSelection) {
		t.Fatalf("cross-card selection err = %v", err)
	}
	unknown := []string{"chg_not_part_of_this_card"}
	if _, err := SelectedBatchIndexes(entries, &unknown); !errors.Is(err, ErrInvalidChangeSelection) {
		t.Fatalf("unknown selection err = %v", err)
	}
}

func ledgerBatchRequest() BatchRequest {
	return BatchRequest{changes: []BatchChange{
		{index: 1, action: "set", key: "a", value: json.RawMessage(`2`), canonicalValue: "2"},
		{index: 2, action: "set", key: "b", value: json.RawMessage(`2`), canonicalValue: "2"},
	}}
}

func ledgerBatchHooks(failKey string, applied *[]string) BatchHooks {
	return NewBatchHooks(nil, nil, nil, nil, nil, nil,
		func(_ context.Context, action, key string, value json.RawMessage, _ i18n.Lang) (PreparedSetting, error) {
			before := json.RawMessage(`1`)
			after := json.RawMessage(`2`)
			restore, _ := json.Marshal(map[string]any{"action": "set", "key": key, "value": before})
			entry := NewBatchCardEntry(key, key, action, key+" change", value, nil, false,
				ProposalDigest(key, action, "1", "2"))
			entry = entry.WithChangeDetail("manager", before, after, restore, nil)
			return NewPreparedSetting(entry, proto.DecisionDirection, false, func(context.Context) (string, error) {
				*applied = append(*applied, key)
				if key == failKey {
					return "", errors.New("write failed")
				}
				return "ok " + key, nil
			}), nil
		})
}

func prepareLedgerBatch(t *testing.T, req BatchRequest, hooks BatchHooks) *BatchPlan {
	t.Helper()
	plan, err := PrepareBatch(context.Background(), req, i18n.En, hooks)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestApplyBatchUsesOnlySelectedIDsAndRecordsOutcomes(t *testing.T) {
	req := ledgerBatchRequest()
	var applied []string
	hooks := ledgerBatchHooks("", &applied)
	plan := prepareLedgerBatch(t, req, hooks)
	var records []ChangeRecord
	hooks = hooks.WithChangeRecorder(func(_ context.Context, rec ChangeRecord) {
		records = append(records, rec)
	})
	selected := []string{plan.entries[0].ChangeID()}
	_, err := ApplyBatch(context.Background(), req, i18n.En, hooks, plan, plan.Summary(), plan.Digest(),
		BatchApplyMeta{InteractionID: "ix_card", Resolution: proto.Resolution{SelectedChangeIDs: &selected}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, []string{"a"}) {
		t.Fatalf("applied = %v, want only a", applied)
	}
	if len(records) != 1 || records[0].ChangeID != selected[0] || records[0].Status != "applied" {
		t.Fatalf("records = %+v", records)
	}
	if records[0].InteractionID != "ix_card" || len(records[0].Restore) == 0 {
		t.Fatalf("record metadata = %+v", records[0])
	}
}

func TestApplyBatchPartialFailureRecordsEachAttemptAndReturnsError(t *testing.T) {
	req := ledgerBatchRequest()
	var applied []string
	hooks := ledgerBatchHooks("b", &applied)
	plan := prepareLedgerBatch(t, req, hooks)
	var records []ChangeRecord
	hooks = hooks.WithChangeRecorder(func(_ context.Context, rec ChangeRecord) {
		records = append(records, rec)
	})
	_, err := ApplyBatch(context.Background(), req, i18n.En, hooks, plan, plan.Summary(), plan.Digest(),
		BatchApplyMeta{InteractionID: "ix_card"})
	if err == nil || !strings.Contains(err.Error(), "applied 1 of 2 selected changes before b failed") {
		t.Fatalf("partial failure err = %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: %+v", len(records), records)
	}
	if records[0].Key != "a" || records[0].Status != "applied" ||
		records[1].Key != "b" || records[1].Status != "failed" || records[1].Error == "" {
		t.Fatalf("outcomes = %+v", records)
	}
}
