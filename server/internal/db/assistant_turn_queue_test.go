package db

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAssistantTurnQueuePreservesReceiptAcrossInterruptedClaims(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	turn := AssistantTurn{ID: "81aef1d1-9cb4-4e2a-8a45-8b65b67bd1f6", DeviceID: "test-device", Digest: "original", Input: json.RawMessage(`{"start":"first"}`)}
	row, err := d.EnqueueAssistantTurn(ctx, turn)
	if err != nil || row.State != "queued" {
		t.Fatalf("enqueue %+v %v", row, err)
	}
	turn.Digest = "changed"
	if row, err := d.EnqueueAssistantTurn(ctx, turn); err != nil || row.Digest != "original" {
		t.Fatalf("replay changed the original receipt: %+v %v", row, err)
	}
	claim, err := d.ClaimAssistantTurn(ctx)
	if err != nil || claim == nil || claim.State != "running" {
		t.Fatalf("claim %+v %v", claim, err)
	}
	if repeat, err := d.ClaimAssistantTurn(ctx); err != nil || repeat != nil {
		t.Fatalf("double claim %+v %v", repeat, err)
	}
	result := json.RawMessage(`{"session":{"session_id":"sent"}}`)
	if err := d.SettleAssistantTurn(ctx, *claim, "recording", result, 0); err != nil {
		t.Fatal(err)
	}
	record, err := d.ClaimAssistantTurn(ctx)
	if err != nil || record == nil || len(record.Result) == 0 {
		t.Fatalf("claim bookkeeping %+v %v", record, err)
	}
	if err := d.RecoverAssistantTurns(ctx, time.Now().Add(time.Second), time.Time{}); err != nil {
		t.Fatal(err)
	}
	recovered, err := d.ClaimAssistantTurn(ctx)
	if err != nil || recovered == nil || len(recovered.Result) == 0 {
		t.Fatalf("recovered checkpoint %+v %v", recovered, err)
	}
	if err := d.SettleAssistantTurn(ctx, *recovered, "done", result, 0); err != nil {
		t.Fatal(err)
	}
	if row, err := d.AssistantTurn(ctx, turn.ID); err != nil || row.State != "done" || len(row.Input) != 0 {
		t.Fatalf("done receipt %+v %v", row, err)
	}
	turn.ID = "81aef1d1-9cb4-4e2a-8a45-8b65b67bd1f7"
	if _, err := d.EnqueueAssistantTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	if claim, err := d.ClaimAssistantTurn(ctx); err != nil || claim == nil {
		t.Fatalf("second claim %+v %v", claim, err)
	}
	if err := d.RecoverAssistantTurns(ctx, time.Now().Add(time.Second), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if row, err := d.AssistantTurn(ctx, turn.ID); err != nil || row.State != "unknown" || len(row.Input) == 0 {
		t.Fatalf("interrupted input %+v %v", row, err)
	}
	if repeat, err := d.ClaimAssistantTurn(ctx); err != nil || repeat != nil {
		t.Fatalf("replayed an uncertain send %+v %v", repeat, err)
	}
}

func TestAssistantTurnQueueKeepsDestinationOrder(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	turn := AssistantTurn{ID: "4fd331c7-e826-414a-bac3-3fa06e3ba314", DeviceID: "test-device", Digest: "sent",
		TargetKey: "machine/existing", Input: json.RawMessage(`{"handoff":{"text":"first"}}`)}
	if _, err := d.EnqueueAssistantTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	first, err := d.ClaimAssistantTurn(ctx)
	if err != nil || first == nil || first.ID != turn.ID {
		t.Fatalf("first claim %+v %v", first, err)
	}
	turn.ID = "4fd331c7-e826-414a-bac3-3fa06e3ba315"
	if _, err := d.EnqueueAssistantTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	if claim, err := d.ClaimAssistantTurn(ctx); err != nil || claim != nil {
		t.Fatalf("a later handoff overtook a running turn: %+v %v", claim, err)
	}
	if err := d.SettleAssistantTurn(ctx, *first, "recording", json.RawMessage(`{"session":{"session_id":"existing"}}`), time.Minute); err != nil {
		t.Fatal(err)
	}
	if claim, err := d.ClaimAssistantTurn(ctx); err != nil || claim == nil || claim.ID != turn.ID {
		t.Fatalf("inbox bookkeeping held up another turn: %+v %v", claim, err)
	}
}

func TestAssistantTurnQueueRecordingStripsHandoffImages(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	turn := AssistantTurn{
		ID:        "9a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
		DeviceID:  "test-device",
		Digest:    "with-images",
		TargetKey: "main",
		Input:     json.RawMessage(`{"handoff":{"item":"x","text":"secret","images":[{"mime":"image/png","data":"AAAA"}],"mark_done":true}}`),
	}
	if _, err := d.EnqueueAssistantTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	claim, err := d.ClaimAssistantTurn(ctx)
	if err != nil || claim == nil {
		t.Fatalf("claim %+v %v", claim, err)
	}
	if err := d.SettleAssistantTurn(ctx, *claim, "recording", json.RawMessage(`{"session":{"session_id":"main"}}`), 0); err != nil {
		t.Fatal(err)
	}
	row, err := d.AssistantTurn(ctx, turn.ID)
	if err != nil || row == nil || row.State != "recording" {
		t.Fatalf("recording row %+v %v", row, err)
	}
	var parsed struct {
		Handoff map[string]any `json:"handoff"`
	}
	if err := json.Unmarshal(row.Input, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, hasText := parsed.Handoff["text"]; hasText {
		t.Fatalf("recording input kept handoff.text: %s", row.Input)
	}
	if _, hasImages := parsed.Handoff["images"]; hasImages {
		t.Fatalf("recording input kept handoff.images: %s", row.Input)
	}
	if parsed.Handoff["item"] != "x" || parsed.Handoff["mark_done"] != true {
		t.Fatalf("recording input dropped bookkeeping metadata: %s", row.Input)
	}
}
