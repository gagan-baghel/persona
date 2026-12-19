package db

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"
)

func TestRelayLaterRowValidationAndMigrationSchema(t *testing.T) {
	if err := validateRelayLaterRow(RelayLaterRow{Payload: json.RawMessage(`{"text":"ok"}`)}); err == nil {
		t.Fatal("expected error when conversation_id is empty")
	}
	if err := validateRelayLaterRow(RelayLaterRow{ConversationID: "conv1", Payload: json.RawMessage(`[]`)}); err == nil {
		t.Fatal("expected error when payload is not a JSON object")
	}
	if err := validateRelayLaterRow(RelayLaterRow{ConversationID: "conv1", Payload: json.RawMessage(`{"text":"ok"}`)}); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if err := validateRelayLaterSendRow(RelayLaterSendRow{ConversationID: "conv1", Payload: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected error when carry_key is empty")
	}
	if err := validateRelayLaterSendRow(RelayLaterSendRow{CarryKey: `["conv1","once1"]`, Payload: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected error when conversation_id is empty")
	}
	if err := validateRelayLaterSendRow(RelayLaterSendRow{CarryKey: `["conv1","once1"]`, ConversationID: "conv1", Payload: json.RawMessage(`"str"`)}); err == nil {
		t.Fatal("expected error when send payload is not a JSON object")
	}
	if err := validateRelayLaterSendRow(RelayLaterSendRow{CarryKey: `["conv1","once1"]`, ConversationID: "conv1", Payload: json.RawMessage(`{"at":"2026-12-04T00:00:00Z"}`)}); err != nil {
		t.Fatalf("unexpected send validation error: %v", err)
	}

	raw, err := fs.ReadFile(migrations, "migrations/manager/20261204185500_assistant_relay_later.sql")
	if err != nil {
		t.Fatalf("read relay later migration: %v", err)
	}
	sqlText := string(raw)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS assistant_relay_later",
		"CREATE TABLE IF NOT EXISTS assistant_relay_later_sends",
		"jsonb_typeof(payload) = 'object'",
		"assistant_relay_later_conversation_idx",
		"assistant_relay_later_legacy_key_idx",
		"assistant_relay_later_sends_expires_at_idx",
	} {
		if !strings.Contains(sqlText, want) {
			t.Errorf("migration missing %q", want)
		}
	}
	if hubDB := (&DB{sets: HubSet}); func() error {
		_, _, err := hubDB.LoadRelayLater(t.Context())
		return err
	}() == nil {
		t.Fatal("expected LoadRelayLater to reject HubSet database")
	}
}

func TestRelayLaterPostgresCRUDMigrationAndWriterLease(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)

	// Append two items to conv1 and one to conv2.
	id1, err := d.AppendRelayLater(ctx, RelayLaterRow{
		ConversationID: "conv1",
		Tool:           "conversation_send",
		QueuedAt:       now,
		LookBy:         now.Add(24 * time.Hour),
		Payload:        json.RawMessage(`{"from":"lead","tool":"conversation_send","text":"first"}`),
	}, nil)
	if err != nil || id1 <= 0 {
		t.Fatalf("AppendRelayLater #1: id=%d err=%v", id1, err)
	}
	id2, err := d.AppendRelayLater(ctx, RelayLaterRow{
		ConversationID: "conv1",
		Tool:           "external_quiet_note",
		OnceID:         "ext-1",
		QueuedAt:       now.Add(time.Second),
		Payload:        json.RawMessage(`{"from":"external:cli","tool":"external_quiet_note","once_id":"ext-1","text":"second"}`),
	}, nil)
	if err != nil || id2 <= id1 {
		t.Fatalf("AppendRelayLater #2: id=%d err=%v", id2, err)
	}
	idOther, err := d.AppendRelayLater(ctx, RelayLaterRow{
		ConversationID: "conv2",
		Tool:           "conversation_send",
		QueuedAt:       now.Add(2 * time.Second),
		Payload:        json.RawMessage(`{"from":"lead","tool":"conversation_send","text":"other"}`),
	}, nil)
	if err != nil || idOther <= 0 {
		t.Fatalf("AppendRelayLater conv2: id=%d err=%v", idOther, err)
	}

	// Evict id1 while appending id3 to conv1; conv2 remains untouched.
	id3, err := d.AppendRelayLater(ctx, RelayLaterRow{
		ConversationID: "conv1",
		Tool:           "conversation_send",
		QueuedAt:       now.Add(3 * time.Second),
		Payload:        json.RawMessage(`{"from":"lead","tool":"conversation_send","text":"third"}`),
	}, []int64{id1})
	if err != nil || id3 <= id2 {
		t.Fatalf("AppendRelayLater #3 with eviction: id=%d err=%v", id3, err)
	}
	conv1Rows, err := d.RelayLaterByConversation(ctx, "conv1")
	if err != nil || len(conv1Rows) != 2 || conv1Rows[0].ID != id2 || conv1Rows[1].ID != id3 {
		t.Fatalf("conv1 rows = %+v, err=%v", conv1Rows, err)
	}

	// Put carry reservation and settle conv1 + reservation atomically.
	carryKey := `["conv1","owner:m1"]`
	if err := d.PutRelayLaterSend(ctx, RelayLaterSendRow{
		CarryKey:       carryKey,
		ConversationID: "conv1",
		OwnerScoped:    true,
		ReservedAt:     now,
		ExpiresAt:      now.Add(24 * time.Hour),
		Payload:        json.RawMessage(`{"at":"2026-12-04T00:00:00Z","text":"ctx"}`),
	}); err != nil {
		t.Fatalf("PutRelayLaterSend: %v", err)
	}
	gotSend, err := d.RelayLaterSendByKey(ctx, carryKey)
	if err != nil || gotSend == nil || !gotSend.OwnerScoped {
		t.Fatalf("RelayLaterSendByKey: %+v, err=%v", gotSend, err)
	}
	if err := d.SettleRelayLater(ctx, "conv1", []int64{id2}, carryKey); err != nil {
		t.Fatalf("SettleRelayLater: %v", err)
	}
	if got, err := d.RelayLaterSendByKey(ctx, carryKey); err != nil || got != nil {
		t.Fatalf("settled carry reservation still present: %+v, err=%v", got, err)
	}
	conv1Rows, err = d.RelayLaterByConversation(ctx, "conv1")
	if err != nil || len(conv1Rows) != 1 || conv1Rows[0].ID != id3 {
		t.Fatalf("conv1 after settle = %+v, err=%v", conv1Rows, err)
	}

	// Update LookByTold on conv2 only.
	if err := d.UpdateRelayLaterItems(ctx, []RelayLaterRow{{
		ID:             idOther,
		ConversationID: "conv2",
		LookByTold:     true,
		Payload:        json.RawMessage(`{"from":"lead","tool":"conversation_send","text":"other","look_by_told":true}`),
	}}); err != nil {
		t.Fatalf("UpdateRelayLaterItems: %v", err)
	}
	conv2Rows, err := d.RelayLaterByConversation(ctx, "conv2")
	if err != nil || len(conv2Rows) != 1 || !conv2Rows[0].LookByTold {
		t.Fatalf("conv2 after update = %+v, err=%v", conv2Rows, err)
	}

	// Idempotent legacy import: calling twice yields the same row ID and zero duplicates.
	legacyItems := []RelayLaterRow{{
		ConversationID: "conv3",
		Tool:           "conversation_send",
		QueuedAt:       now,
		LegacyKey:      "legacy-digest-1",
		Payload:        json.RawMessage(`{"from":"lead","tool":"conversation_send","text":"migrated"}`),
	}}
	legacySends := []RelayLaterSendRow{{
		CarryKey:       `["conv3","once-legacy"]`,
		ConversationID: "conv3",
		ReservedAt:     now,
		ExpiresAt:      now.Add(7 * 24 * time.Hour),
		Payload:        json.RawMessage(`{"at":"2026-12-04T00:00:00Z"}`),
	}}
	firstImport, err := d.ImportLegacyRelayLater(ctx, legacyItems, legacySends)
	if err != nil || len(firstImport) != 1 || firstImport[0].ID <= 0 {
		t.Fatalf("first legacy import: %+v, err=%v", firstImport, err)
	}
	secondImport, err := d.ImportLegacyRelayLater(ctx, legacyItems, legacySends)
	if err != nil || len(secondImport) != 1 || secondImport[0].ID != firstImport[0].ID {
		t.Fatalf("second legacy import not idempotent: first=%+v second=%+v err=%v", firstImport, secondImport, err)
	}
	conv3Rows, err := d.RelayLaterByConversation(ctx, "conv3")
	if err != nil || len(conv3Rows) != 1 {
		t.Fatalf("conv3 rows after repeat import = %+v, err=%v", conv3Rows, err)
	}

	// Writer lease fencing: a superseded epoch must fail closed with ErrWriterLeaseLost.
	leaseA, err := d.AcquireManagerWriterLease(ctx, "holder-a", 10*time.Second)
	if err != nil || leaseA == nil {
		t.Fatalf("AcquireManagerWriterLease: %+v, err=%v", leaseA, err)
	}
	leaseB, err := d.TakeoverManagerWriterLease(ctx, "holder-b", 10*time.Second)
	if err != nil || leaseB == nil {
		t.Fatalf("TakeoverManagerWriterLease: %+v, err=%v", leaseB, err)
	}
	d.SetWriterLease(leaseA)
	defer d.SetWriterLease(nil)
	if _, err := d.AppendRelayLater(ctx, RelayLaterRow{
		ConversationID: "conv1",
		QueuedAt:       now,
		Payload:        json.RawMessage(`{"text":"fenced"}`),
	}, nil); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale writer lease AppendRelayLater err = %v, want ErrWriterLeaseLost", err)
	}
}
