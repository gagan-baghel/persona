package sharedelegation

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestRecordAssistantOwnerTextWithPostgresAndProjection(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const machine = "box-receipt-1"
	const session = "asst-receipt-conv-1"

	// 1. First-turn start without client_msg_id records under FirstTurnReceiptKey, stripping inline forwards.
	if ok := RecordAssistantOwnerText(ctx, store, machine, session, "", "<persona-context kind=\"workspace\">workspace meta</persona-context>\nOutline Q3 milestones"); !ok {
		t.Fatal("expected first-turn receipt to be recorded")
	}

	// 2. Subsequent turn with forwarded email keeps only owner-typed words and redacts secrets.
	if ok := RecordAssistantOwnerText(ctx, store, machine, session, "cmsg-2", "<persona-context kind=\"email\">private mail body</persona-context>\nCheck token ghp_123456789012345678901234567890123456 please"); !ok {
		t.Fatal("expected second-turn receipt to be recorded")
	}

	// 3. Write-once idempotency: a duplicate delivery with modified text must NOT overwrite cmsg-2.
	_ = RecordAssistantOwnerText(ctx, store, machine, session, "cmsg-2", "Overwritten attempt")

	// 4. Pure forward (no owner-typed text) writes NO receipt.
	if ok := RecordAssistantOwnerText(ctx, store, machine, session, "cmsg-pure-fwd", "<persona-context kind=\"email\">only forwarded mail</persona-context>"); ok {
		t.Fatal("pure forward must not record a receipt")
	}

	// 5. Unclosed structural tag fails closed and writes NO receipt.
	if ok := RecordAssistantOwnerText(ctx, store, machine, session, "cmsg-unclosed", "<persona-context>unclosed block\nowner text"); ok {
		t.Fatal("unclosed tag must not record a receipt")
	}

	rows, err := store.AssistantShareReceipts(ctx, machine, session)
	if err != nil {
		t.Fatalf("AssistantShareReceipts: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected exactly 2 receipts, got %d: %+v", len(rows), rows)
	}
	byKey := map[string]string{}
	for _, r := range rows {
		byKey[r.ClientMsgID] = r.OwnerTypedText
	}
	if byKey[assistantshare.FirstTurnReceiptKey] != "Outline Q3 milestones" {
		t.Fatalf("unexpected first-turn receipt: %q", byKey[assistantshare.FirstTurnReceiptKey])
	}
	if strings.Contains(byKey["cmsg-2"], "private mail body") || strings.Contains(byKey["cmsg-2"], "ghp_123456789012345678901234567890123456") || strings.Contains(byKey["cmsg-2"], "Overwritten") {
		t.Fatalf("cmsg-2 receipt leaked secret/forward or was overwritten: %q", byKey["cmsg-2"])
	}
	if !strings.Contains(byKey["cmsg-2"], "Check token") {
		t.Fatalf("cmsg-2 lost owner-typed text: %q", byKey["cmsg-2"])
	}

	// 6. Verify projection uses the persisted receipts over truncated wrapped ledger rows.
	items := []assistantshare.LedgerItem{
		assistantshare.NewLedgerItem("u1", 1, 0, false, 90000, []byte(`{"id":"u1"}`), proto.Item{
			ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, FullSize: 90000,
			Text: "<persona-context kind=\"workspace\">huge truncated snapshot...", TS: time.Unix(100, 0),
		}),
		assistantshare.NewLedgerItem("a1", 2, 0, true, 32, []byte(`{"id":"a1"}`), proto.Item{
			ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Q3 milestones drafted.", TS: time.Unix(101, 0),
		}),
		assistantshare.NewLedgerItem("u2", 3, 0, true, 128, []byte(`{"id":"u2"}`), proto.Item{
			ID: "u2", Seq: 3, Role: "user", Kind: proto.KindText, ClientMsgID: "cmsg-2",
			Text: "<persona-context kind=\"email\">private mail body</persona-context>\nwrapped", TS: time.Unix(102, 0),
		}),
		assistantshare.NewLedgerItem("a2", 4, 0, true, 32, []byte(`{"id":"a2"}`), proto.Item{
			ID: "a2", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Checked and rotated.", TS: time.Unix(103, 0),
		}),
	}
	proj := assistantshare.Project(
		assistantshare.NewConversationInput(machine, session).
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithReceipts(byKey).
			WithSegments(assistantshare.NewSegmentInput(1, "seg-1", machine, session, "gen-1", 0, 4, nil, true, items)),
		nil,
	)
	if !proj.Complete() || len(proj.Messages()) != 4 {
		t.Fatalf("projection failed: complete=%v reason=%q msgs=%+v", proj.Complete(), proj.Reason(), proj.Messages())
	}
	if proj.Messages()[0].Message.Text != "Outline Q3 milestones" || proj.Messages()[1].Message.Text != "Q3 milestones drafted." {
		t.Fatalf("unexpected first turn projection: %+v", proj.Messages()[:2])
	}
	if strings.Contains(proj.Messages()[2].Message.Text, "private mail body") || strings.Contains(proj.Messages()[2].Message.Text, "ghp_123456789012345678901234567890123456") {
		t.Fatalf("second turn leaked private mail or token: %+v", proj.Messages()[2])
	}
}
