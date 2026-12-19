package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantShareReceiptsAndTargetKind(t *testing.T) {
	d := open(t)
	ctx := context.Background()

	sum := sha256.Sum256([]byte("Hello from owner"))
	rec := AssistantShareReceipt{
		MachineID:      "m1",
		SessionID:      "conv-1",
		ClientMsgID:    "cmsg-1",
		OwnerTypedText: "Hello from owner",
		ContentDigest:  hex.EncodeToString(sum[:]),
	}
	if err := d.PutAssistantShareReceipt(ctx, rec); err != nil {
		t.Fatal(err)
	}
	// Duplicate client_msg_id is write-once (does not overwrite original typed text).
	rec2 := rec
	rec2.OwnerTypedText = "Tampered overwrite"
	if err := d.PutAssistantShareReceipt(ctx, rec2); err != nil {
		t.Fatal(err)
	}
	got, err := d.AssistantShareReceipts(ctx, "m1", "conv-1")
	if err != nil || len(got) != 1 || got[0].OwnerTypedText != "Hello from owner" {
		t.Fatalf("AssistantShareReceipts = (%+v, %v)", got, err)
	}

	// ShareRow preserves target_kind ('agent' default and 'assistant').
	issuer := "synthetic-hub"
	subject := "30000000-0000-4000-8000-000000000010"
	exp := time.Now().UTC().Add(24 * time.Hour)
	err = d.ShareTransaction(ctx, func(tx *ShareTx) error {
		if err := tx.SaveShare(ShareRow{
			ID:      "sh-agent",
			Issuer:  issuer,
			Subject: subject,
			Machine: "m1",
			Session: "agent-s1",
			Hash:    strings.Repeat("a", 64),
			Expires: exp,
			Active:  true,
			Header:  json.RawMessage(`{"Meta":{"share_id":"sh-agent","status":"active"}}`),
			Body:    json.RawMessage(`{"Meta":{"share_id":"sh-agent","status":"active"}}`),
		}); err != nil {
			return err
		}
		return tx.SaveShare(ShareRow{
			ID:         "sh-asst",
			Issuer:     issuer,
			Subject:    subject,
			Machine:    "m1",
			Session:    "conv-1",
			TargetKind: ShareTargetAssistant,
			Hash:       strings.Repeat("b", 64),
			Expires:    exp,
			Live:       true,
			Active:     true,
			Header:     json.RawMessage(`{"Meta":{"share_id":"sh-asst","revision":1,"content_version":1,"include_future":true,"status":"active","publication_status":"live"}}`),
			Body:       json.RawMessage(`{"Meta":{"share_id":"sh-asst","revision":1,"content_version":1,"include_future":true,"status":"active","publication_status":"live"}}`),
		})
	})
	if err != nil {
		t.Fatal(err)
	}

	headers, err := d.AdminShareHeaders(ctx, issuer)
	if err != nil || len(headers) != 2 {
		t.Fatalf("AdminShareHeaders = (%+v, %v)", headers, err)
	}
	byID := map[string]ShareRow{}
	for _, h := range headers {
		byID[h.ID] = h
	}
	if byID["sh-agent"].TargetKind != ShareTargetAgent || byID["sh-asst"].TargetKind != ShareTargetAssistant {
		t.Fatalf("unexpected target kinds: agent=%q asst=%q", byID["sh-agent"].TargetKind, byID["sh-asst"].TargetKind)
	}

	// Record admin revocation audit atomically inside ShareTransaction.
	var auditID string
	err = d.ShareTransaction(ctx, func(tx *ShareTx) error {
		var err error
		auditID, err = tx.RecordShareRevocationAudit(issuer, "sh-asst", ShareTargetAssistant, subject, 2, "admin-hash", "Emergency revoke")
		return err
	})
	if err != nil || auditID == "" {
		t.Fatalf("RecordShareRevocationAudit = (%q, %v)", auditID, err)
	}
	audits, err := d.ShareRevocationAudits(ctx, issuer, "sh-asst")
	if err != nil || len(audits) != 1 || audits[0].Reason != "Emergency revoke" || audits[0].TargetKind != ShareTargetAssistant {
		t.Fatalf("ShareRevocationAudits = (%+v, %v)", audits, err)
	}
}

func TestConversationDeletionRevokesAssistantSharesAndPauseWorks(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	issuer := "synthetic-hub"
	subject := "30000000-0000-4000-8000-000000000011"
	exp := time.Now().UTC().Add(24 * time.Hour)

	save := func(id, targetKind, session, hash string, live bool) {
		t.Helper()
		pub := "frozen"
		if live {
			pub = "live"
		}
		meta := map[string]any{
			"Meta": map[string]any{
				"share_id":           id,
				"revision":           1,
				"content_version":    1,
				"include_future":     live,
				"status":             "active",
				"publication_status": pub,
				"expires_at":         exp,
			},
		}
		raw, _ := json.Marshal(meta)
		if err := d.ShareTransaction(ctx, func(tx *ShareTx) error {
			return tx.SaveShare(ShareRow{
				ID:         id,
				Issuer:     issuer,
				Subject:    subject,
				Machine:    "m1",
				Session:    session,
				TargetKind: targetKind,
				Hash:       hash,
				Expires:    exp,
				Live:       live,
				Active:     true,
				Header:     raw,
				Body:       raw,
			})
		}); err != nil {
			t.Fatal(err)
		}
	}

	save("sh-asst-1", ShareTargetAssistant, "conv-del", strings.Repeat("1", 64), true)
	save("sh-asst-other", ShareTargetAssistant, "conv-keep", strings.Repeat("2", 64), true)
	save("sh-agent-same-id", ShareTargetAgent, "conv-del", strings.Repeat("3", 64), true)

	// Pausing conv-keep sets live=false and pause_reason on its assistant share only.
	paused, err := d.PauseConversationShares(ctx, "m1", "conv-keep", "conversation_archived")
	if err != nil || paused != 1 {
		t.Fatalf("PauseConversationShares = (%d, %v), want (1, nil)", paused, err)
	}
	var kept ShareRow
	if err := d.ShareTransaction(ctx, func(tx *ShareTx) error {
		var err error
		kept, err = tx.Share("sh-asst-other")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if kept.Live || !kept.Active {
		t.Fatalf("paused share flags: live=%v active=%v, want false/true", kept.Live, kept.Active)
	}
	var keptBody struct {
		Meta struct {
			Publication string  `json:"publication_status"`
			Pause       *string `json:"pause_reason"`
		}
	}
	if err := json.Unmarshal(kept.Body, &keptBody); err != nil || keptBody.Meta.Publication != "paused" || keptBody.Meta.Pause == nil || *keptBody.Meta.Pause != "conversation_archived" {
		t.Fatalf("unexpected paused body: %s", kept.Body)
	}

	// Deleting conv-del atomically revokes its assistant share, leaving other conversations and agent shares untouched.
	if err := d.PutConversationDeletion(ctx, "m1", "conv-del", json.RawMessage(`{"machine_id":"m1","session_id":"conv-del"}`)); err != nil {
		t.Fatal(err)
	}
	var deletedShare, agentShare ShareRow
	if err := d.ShareTransaction(ctx, func(tx *ShareTx) error {
		var err error
		if deletedShare, err = tx.Share("sh-asst-1"); err != nil {
			return err
		}
		agentShare, err = tx.Share("sh-agent-same-id")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if deletedShare.Active || deletedShare.Live {
		t.Fatalf("deleted conversation share stayed active=%v live=%v", deletedShare.Active, deletedShare.Live)
	}
	var delBody struct {
		Meta struct {
			Status      string `json:"status"`
			Publication string `json:"publication_status"`
			Revision    int64  `json:"revision"`
		}
	}
	if err := json.Unmarshal(deletedShare.Body, &delBody); err != nil || delBody.Meta.Status != "revoked" || delBody.Meta.Publication != "frozen" || delBody.Meta.Revision != 2 {
		t.Fatalf("unexpected revoked body: %s", deletedShare.Body)
	}
	if !agentShare.Active {
		t.Fatal("deleting assistant conversation unexpectedly revoked an agent share")
	}
}

func TestConversationItemsForShare(t *testing.T) {
	d := open(t)
	ctx := context.Background()

	err := d.PutConversationPage(ctx, ConversationPage{
		MachineID:  "m1",
		SessionID:  "conv-items",
		History:    "hist-1",
		Revision:   1,
		FromSeq:    0,
		ThroughSeq: 2,
		Tail:       true,
		Items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "hello"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "hi there"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := d.ConversationItemsForShare(ctx, "m1", "conv-items", "hist-1", 0, 2)
	if err != nil || len(items) != 2 {
		t.Fatalf("ConversationItemsForShare = (%d, %v)", len(items), err)
	}
	if items[0].ItemID != "i1" || !items[0].Complete || len(items[0].RawPayload) == 0 || items[1].ItemID != "i2" {
		t.Fatalf("unexpected share items: %+v", items)
	}
	if _, err := d.ConversationItemsForShare(ctx, "m1", "conv-items", "wrong-hist", 0, 2); !errIs(err, ErrConversationHistoryChanged) {
		t.Fatalf("wrong history err = %v, want ErrConversationHistoryChanged", err)
	}
}

func errIs(err, target error) bool { return err != nil && err == target }
