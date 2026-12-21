package ownerstyle

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOwnerStyleRetainsManualOwnerInboxReplyAndExcludesModelAndBot(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	chat := &kb.Chat{
		ID:       kb.ChatID("lark", "feed_chat_1"),
		Source:   "lark",
		SourceID: "feed_chat_1",
		Kind:     "dm",
		Name:     "Sam",
		LastAt:   now,
	}
	chatTargets := map[string]bool{"feed_chat_1": true}
	userTarget := json.RawMessage(`{"chat":"feed_chat_1","identity":"user"}`)
	botTarget := json.RawMessage(`{"chat":"feed_chat_1","identity":"bot"}`)

	rows := []db.SentAsUser{
		{
			ID:         1,
			At:         now.Add(-5 * time.Minute),
			Connector:  "lark",
			Text:       "我自己手打的回复",
			MessageRef: "om_owner_inbox_1",
			Target:     userTarget,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginDesktop,
			Authored:   proto.SentAuthoredOwner,
		},
		{
			ID:         2,
			At:         now.Add(-4 * time.Minute),
			Connector:  "lark",
			Text:       "模型起草的回复",
			MessageRef: "om_model_inbox_2",
			Target:     userTarget,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_suggestion","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginInboxAgent,
			Authored:   proto.SentAuthoredModel,
		},
		{
			ID:         3,
			At:         now.Add(-3 * time.Minute),
			Connector:  "lark",
			Text:       "模型改写后的回复",
			MessageRef: "om_model_edited_3",
			Target:     userTarget,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_suggestion","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginInboxAgent,
			Authored:   proto.SentAuthoredModelEdited,
		},
		{
			ID:         4,
			At:         now.Add(-2 * time.Minute),
			Connector:  "larkcli",
			Text:       "机器人身份回复",
			MessageRef: "om_bot_inbox_4",
			Target:     botTarget,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginDesktop,
			Authored:   proto.SentAuthoredOwner,
		},
	}

	// Pass 1 (exact MessageRef): manual owner-typed non-bot Inbox reply is NOT matched (retained as pure human sample).
	if ownerStyleMatchedByLedger(chat, chatTargets, kb.MessageIdentity{Ref: "om_owner_inbox_1", At: now.Add(-5 * time.Minute)}, now.Add(-5*time.Minute), "我自己手打的回复", rows) {
		t.Fatal("manual owner-typed Inbox reply (Pass 1) must be retained as pure human owner style sample")
	}
	// Pass 2 (no MessageRef, text+timestamp fallback): still retained as pure human sample!
	if ownerStyleMatchedByLedger(chat, chatTargets, kb.MessageIdentity{At: now.Add(-5 * time.Minute)}, now.Add(-5*time.Minute), "我自己手打的回复", rows) {
		t.Fatal("manual owner-typed Inbox reply (Pass 2) must be retained as pure human owner style sample")
	}
	// Model-authored, model-edited, and bot-identity rows MUST remain excluded!
	if !ownerStyleMatchedByLedger(chat, chatTargets, kb.MessageIdentity{Ref: "om_model_inbox_2", At: now.Add(-4 * time.Minute)}, now.Add(-4*time.Minute), "模型起草的回复", rows) {
		t.Fatal("model-authored reply must be excluded from owner style samples")
	}
	if !ownerStyleMatchedByLedger(chat, chatTargets, kb.MessageIdentity{Ref: "om_model_edited_3", At: now.Add(-3 * time.Minute)}, now.Add(-3*time.Minute), "模型改写后的回复", rows) {
		t.Fatal("model-edited reply must be excluded from owner style samples")
	}
	if !ownerStyleMatchedByLedger(chat, chatTargets, kb.MessageIdentity{Ref: "om_bot_inbox_4", At: now.Add(-2 * time.Minute)}, now.Add(-2*time.Minute), "机器人身份回复", rows) {
		t.Fatal("bot-identity reply must be excluded from owner style samples")
	}
}
