package history

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

type testKBSource struct{ name string }

func (s testKBSource) Name() string { return s.name }

func (s testKBSource) Chats(context.Context, int) ([]kb.SourceChat, error) { return nil, nil }

func (s testKBSource) Messages(context.Context, kb.SourceChat, string, int) ([]kb.SourceMessage, string, bool, error) {
	return nil, "", false, nil
}

func (s testKBSource) Download(context.Context, string, string) error { return nil }

func TestReadChatHistoryProvenanceAttributionDedupAndSupplementation(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	if _, err := eng.Ingest(context.Background(), testKBSource{name: "lark"}, kb.SourceChat{
		ID: "f_proj", Name: "Proj Sync", Kind: "group",
	}, []kb.SourceMessage{
		{ID: "om_persona_1", At: now.Add(-30 * time.Minute), Text: "收到", Mine: true},
		{ID: "om_human_2", At: now.Add(-29 * time.Minute), Text: "收到", Mine: true},
		{ID: "om_drift_3", At: now.Add(-20 * time.Minute), Text: "好的，已同步最新进度（含附件）", Mine: true},
		{ID: "om_bot_4", At: now.Add(-15 * time.Minute), SenderID: "bot_1", SenderName: "PersonaBot", Text: "Bot status digest posted", Mine: false},
		{ID: "om_owner_5", At: now.Add(-12 * time.Minute), Text: "我自己手打发出的确认", Mine: true},
		{ID: "om_recalled_6", At: now.Add(-10 * time.Minute), Text: "旧草稿已撤回", Mine: true},
		{ID: "om_pending_7", At: now.Add(-8 * time.Minute), Text: "未确认送达的草稿", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	chatID := kb.ChatID("lark", "f_proj")
	chat, ok := store.Chat(chatID)
	if !ok {
		t.Fatalf("missing chat %s", chatID)
	}

	recalledAt := now.Add(-9 * time.Minute)
	sends := NewSends([]connectorwire.SentAsUser{
		// 1. Persona user send matching om_persona_1 (same text as human om_human_2 1 min later).
		{
			ID: 1, At: now.Add(-30 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "收到",
			MessageRef: "om_persona_1", OriginKind: connectorwire.SentOriginInboxAgent,
			Authored: proto.SentAuthoredModel, LetThrough: json.RawMessage(`{"outcome":"sent"}`),
		},
		// 2. Persona user send with drifted text in KB archive (matching om_drift_3).
		{
			ID: 2, At: now.Add(-20 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "好的，已同步最新进度",
			MessageRef: "om_drift_3", OriginKind: connectorwire.SentOriginMain,
			Authored: proto.SentAuthoredModelEdited, LetThrough: json.RawMessage(`{"outcome":"already_delivered"}`),
		},
		// 3. Persona bot-identity send archived with Mine=false (matching om_bot_4, legacy empty OriginKind -> "persona").
		{
			ID: 3, At: now.Add(-15 * time.Minute), Connector: "larkcli",
			Target: json.RawMessage(`{"chat":"f_proj","identity":"bot"}`), Text: "Bot status digest posted",
			MessageRef: "om_bot_4",
		},
		// 4. Owner-authored composer send (non-bot): must NOT be tagged [Sent by Persona ...].
		{
			ID: 4, At: now.Add(-12 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "我自己手打发出的确认",
			MessageRef: "om_owner_5", OriginKind: connectorwire.SentOriginDesktop,
			Authored: proto.SentAuthoredOwner, LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"composer","outcome":"sent"}`),
		},
		// 5. Archived recalled Persona send -> tagged with "· recalled".
		{
			ID: 5, At: now.Add(-10 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "旧草稿已撤回",
			MessageRef: "om_recalled_6", OriginKind: connectorwire.SentOriginInboxAgent,
			Authored: proto.SentAuthoredModel, RecalledAt: &recalledAt,
		},
		// 6. Pending & failed_or_unknown rows -> must NOT attribute KB lines or inject as supplemental.
		{
			ID: 6, At: now.Add(-8 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "未确认送达的草稿",
			MessageRef: "om_pending_7", OriginKind: connectorwire.SentOriginInboxAgent,
			LetThrough: json.RawMessage(`{"outcome":"pending"}`),
		},
		{
			ID: 7, At: now.Add(-7 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "Failed unarchived send",
			MessageRef: "om_failed_8", OriginKind: connectorwire.SentOriginMain,
			LetThrough: json.RawMessage(`{"outcome":"failed_or_unknown"}`),
		},
		// 7. Unarchived delivered Persona sends (user + bot) with MessageRef -> merged chronologically!
		{
			ID: 8, At: now.Add(-5 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "刚发出的用户身份跟进消息",
			MessageRef: "om_unarch_user_9", OriginKind: connectorwire.SentOriginInboxAgent,
			Authored: proto.SentAuthoredModel, LetThrough: json.RawMessage(`{"outcome":"sent"}`),
		},
		{
			ID: 9, At: now.Add(-4 * time.Minute), Connector: "larkcli",
			Target: json.RawMessage(`{"chat":"f_proj","identity":"bot"}`), Text: "刚发出的机器人通知",
			MessageRef: "om_unarch_bot_10", OriginKind: connectorwire.SentOriginLeader,
			LetThrough: json.RawMessage(`{"outcome":"sent"}`),
		},
		// 8. Unarchived recalled row -> must NOT be injected.
		{
			ID: 10, At: now.Add(-3 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "Unarchived recalled send",
			MessageRef: "om_unarch_recalled_11", OriginKind: connectorwire.SentOriginMain,
			RecalledAt: &recalledAt,
		},
		// 9. Legacy unarchived row with empty MessageRef -> must NOT be injected!
		{
			ID: 11, At: now.Add(-2 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "Legacy empty ref send",
			MessageRef: "", OriginKind: connectorwire.SentOriginMain,
		},
		// 10. Unarchived owner-authored composer send (non-bot) -> must NOT be injected as Persona!
		{
			ID: 12, At: now.Add(-1 * time.Minute), Connector: "lark",
			Target: json.RawMessage(`{"chat":"f_proj"}`), Text: "Unarchived owner composer text",
			MessageRef: "om_unarch_owner_12", OriginKind: connectorwire.SentOriginDesktop,
			Authored: proto.SentAuthoredOwner, LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"composer","outcome":"sent"}`),
		},
	}, true)

	res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
	entries := res.Entries()

	// Expect 7 KB lines + 2 unarchived Persona sends (om_unarch_user_9, om_unarch_bot_10) = 9 total, zero duplicates.
	if len(entries) != 9 {
		for i, en := range entries {
			t.Logf("entry[%d]: fromLedger=%v tag=%q sender=%q text=%q", i, en.FromLedger(), en.PersonaTag(), en.Sender(), en.Text())
		}
		t.Fatalf("got %d entries, want 9", len(entries))
	}

	wantTags := []struct {
		text       string
		tag        string
		fromLedger bool
	}{
		{"收到", "[Sent by Persona · inbox_agent · user]", false},
		{"收到", "", false}, // human om_human_2 retained untagged!
		{"好的，已同步最新进度（含附件）", "[Sent by Persona · main · user]", false},
		{"Bot status digest posted", "[Sent by Persona · persona · bot]", false},
		{"我自己手打发出的确认", "", false},
		{"旧草稿已撤回", "[Sent by Persona · inbox_agent · user · recalled]", false},
		{"未确认送达的草稿", "", false}, // pending not attributed
		{"刚发出的用户身份跟进消息", "[Sent by Persona · inbox_agent · user]", true},
		{"刚发出的机器人通知", "[Sent by Persona · leader · bot]", true},
	}
	for i, w := range wantTags {
		got := entries[i]
		if got.Text() != w.text || got.PersonaTag() != w.tag || got.FromLedger() != w.fromLedger {
			t.Errorf("entry[%d] = (text=%q, tag=%q, fromLedger=%v), want (text=%q, tag=%q, fromLedger=%v)",
				i, got.Text(), got.PersonaTag(), got.FromLedger(), w.text, w.tag, w.fromLedger)
		}
	}

	// Verify OwnerStyleEligible:
	// - om_human_2 ("收到") MUST be eligible despite om_persona_1 ("收到") 1 minute earlier (distinct same-namespace IDs).
	// - om_owner_5 ("我自己手打发出的确认") is a non-bot SentAuthoredOwner manual reply so it stays eligible as pure human style
	//   while remaining untagged in ExtraHistory.
	// - om_persona_1, om_drift_3 (drifted text!), om_bot_4, om_recalled_6, om_pending_7, and all fromLedger entries MUST be excluded!
	isOwner := func(s string) bool { return s == "我" }
	var eligible []string
	for _, en := range entries {
		if res.OwnerStyleEligible(en, sends, isOwner) {
			eligible = append(eligible, en.Text())
		}
	}
	if len(eligible) != 2 || eligible[0] != "收到" || eligible[1] != "我自己手打发出的确认" {
		t.Fatalf("OwnerStyleEligible = %v, want pure human [\"收到\", \"我自己手打发出的确认\"]", eligible)
	}
	// Verify outcome_unknown is strictly treated as non-delivered by isDeliveredSend / NewSends.
	unknownRow := connectorwire.SentAsUser{
		ID: 99, At: now.Add(-1 * time.Minute), Connector: "larkcli",
		Text: "Uncertain delivery", MessageRef: "om_unknown_99",
		OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel,
		LetThrough: json.RawMessage(`{"kind":"user_direct","outcome":"outcome_unknown"}`),
	}
	if isDeliveredSend(unknownRow) || IsPersonaAttributedSend(unknownRow) {
		t.Fatal("outcome_unknown row must not be treated as delivered or attributed")
	}
	if unknownSends := NewSends([]connectorwire.SentAsUser{unknownRow}, true); len(unknownSends.attribByRef) != 0 {
		t.Fatalf("outcome_unknown row must not enter attribByRef, got %d", len(unknownSends.attribByRef))
	}
}

func TestReadChatHistoryLegacyWithoutReceiptsAndUnreadLedger(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	chat := &kb.Chat{
		ID: kb.ChatID("chatconn", "legacy_chat"), Source: "chatconn", SourceID: "legacy_chat",
		Kind: "dm", Name: "Sam", LastAt: now,
	}
	if err := store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	// Legacy day written via AppendMessages (no .receipts.json -> known == false, id.Ref == "").
	if err := store.AppendMessages(chat, []kb.Line{
		{At: now.Add(-30 * time.Minute), Sender: "我", Text: "收到"},
		{At: now.Add(-10 * time.Minute), Sender: "我", Text: "Legacy persona line"},
		{At: now.Add(-5 * time.Minute), Sender: "Sam", Text: "Got it, thanks"},
	}); err != nil {
		t.Fatal(err)
	}

	// Ledger row within ±2 min of "Legacy persona line" (no MessageRef) + a distant row for "收到" (outside ±2 min).
	sends := NewSends([]connectorwire.SentAsUser{
		{
			ID: 1, At: now.Add(-10*time.Minute + 30*time.Second), Connector: "chatconn",
			Text: "Legacy persona line", MessageRef: "", OriginKind: connectorwire.SentOriginInboxAgent,
		},
		{
			ID: 2, At: now.Add(-20 * time.Minute), Connector: "chatconn",
			Text: "收到", MessageRef: "", OriginKind: connectorwire.SentOriginInboxAgent,
		},
	}, true)

	res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
	// Rule A2 & A3: no text-guessing attribution in ExtraHistory, and empty MessageRef is NOT injected as duplicate.
	if len(res.Entries()) != 3 {
		t.Fatalf("got %d entries, want 3 (no legacy empty-ref injection)", len(res.Entries()))
	}
	for _, en := range res.Entries() {
		if en.PersonaTag() != "" {
			t.Errorf("legacy KB line without receipt ID must not be guessed as Persona-sent: %+v", en)
		}
	}

	// Consumer B: Pass 2 narrow ±2 min fallback excludes "Legacy persona line", keeps human "收到" outside ±2 min.
	isOwner := func(s string) bool { return s == "我" }
	var eligible []string
	for _, en := range res.Entries() {
		if res.OwnerStyleEligible(en, sends, isOwner) {
			eligible = append(eligible, en.Text())
		}
	}
	if len(eligible) != 1 || eligible[0] != "收到" {
		t.Fatalf("legacy OwnerStyleEligible = %v, want [\"收到\"]", eligible)
	}

	// Rule A5: unread ledger still returns untagged KB entries, while OwnerStyleEligible stays strictly fail-closed.
	unread := NewSends(nil, false)
	unreadRes := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, unread)
	if len(unreadRes.Entries()) != 3 {
		t.Fatalf("unread ledger must still return KB history entries, got %d", len(unreadRes.Entries()))
	}
	for _, en := range unreadRes.Entries() {
		if en.PersonaTag() != "" || en.FromLedger() {
			t.Errorf("unread ledger must not tag or supplement entries: %+v", en)
		}
		if unreadRes.OwnerStyleEligible(en, unread, isOwner) {
			t.Errorf("unread ledger must fail closed on OwnerStyleEligible for %q", en.Text())
		}
	}
}

func TestReadChatHistoryMailCrossRecipientIsolationAndGitHubRefs(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// 1. Mail cross-recipient isolation for Rule A3 supplemental sends.
	aliceMail := &kb.Chat{
		ID: kb.ChatID("mail", "acct1-alice@example.com"), Source: "mail",
		SourceID: "acct1-alice@example.com", Kind: "dm", Name: "Alice", LastAt: now,
	}
	if err := store.PutChat(aliceMail); err != nil {
		t.Fatal(err)
	}
	mailSends := NewSends([]connectorwire.SentAsUser{
		{
			ID: 1, At: now.Add(-5 * time.Minute), Connector: "mail",
			Target: json.RawMessage(`{"account_id":"acct1","to":["bob@example.com"],"subject":"Private to Bob"}`),
			Text:   "BOB_SECRET_MAIL", MessageRef: "<bob@example.com>", OriginKind: connectorwire.SentOriginMain,
		},
		{
			ID: 2, At: now.Add(-4 * time.Minute), Connector: "mail",
			Target: json.RawMessage(`{"account_id":"acct1","to":["alice@example.com"],"subject":"For Alice"}`),
			Text:   "ALICE_FOLLOWUP_MAIL", MessageRef: "<alice@example.com>", OriginKind: connectorwire.SentOriginInboxAgent,
		},
	}, true)
	mailRes := ReadChatHistory(eng, aliceMail, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, mailSends)
	if len(mailRes.Entries()) != 1 || mailRes.Entries()[0].Text() != "ALICE_FOLLOWUP_MAIL" {
		t.Fatalf("mail supplemental entries = %+v, want only ALICE_FOLLOWUP_MAIL (no Bob leak)", mailRes.Entries())
	}

	// 2. GitHub canonical ref prefixing ("c" for comment, "r" for review).
	if _, err := eng.Ingest(context.Background(), testKBSource{name: "github"}, kb.SourceChat{
		ID: "org/repo#42", Name: "PR 42", Kind: "group",
	}, []kb.SourceMessage{
		{ID: "c101", At: now.Add(-10 * time.Minute), Text: "LGTM on comment", Mine: true},
		{ID: "r202", At: now.Add(-5 * time.Minute), Text: "Approved review", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	ghChat, _ := store.Chat(kb.ChatID("github", "org/repo#42"))
	ghSends := NewSends([]connectorwire.SentAsUser{
		{
			ID: 10, At: now.Add(-10 * time.Minute), Connector: "github", Action: "github_comment",
			Text: "LGTM on comment", MessageRef: "101", OriginKind: connectorwire.SentOriginLeader,
		},
		{
			ID: 11, At: now.Add(-5 * time.Minute), Connector: "github", Action: "github_review",
			Text: "Approved review", MessageRef: "202", OriginKind: connectorwire.SentOriginMain,
		},
	}, true)
	ghRes := ReadChatHistory(eng, ghChat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, ghSends)
	if len(ghRes.Entries()) != 2 {
		t.Fatalf("github entries = %d, want 2 (no duplicate injection)", len(ghRes.Entries()))
	}
	if ghRes.Entries()[0].PersonaTag() != "[Sent by Persona · leader · user]" ||
		ghRes.Entries()[1].PersonaTag() != "[Sent by Persona · main · user]" {
		t.Fatalf("github tags = %q, %q", ghRes.Entries()[0].PersonaTag(), ghRes.Entries()[1].PersonaTag())
	}
	if !IsPersonaLine("2026-12-18 11:50 " + ghRes.Entries()[0].PersonaTag() + ": LGTM") {
		t.Fatal("IsPersonaLine failed to detect Persona tag")
	}
	if IsPersonaLine("2026-12-18 11:50 Sam: Normal peer reply") {
		t.Fatal("IsPersonaLine falsely flagged human line")
	}
	if strings.Contains(FormatPersonaTag(connectorwire.SentAsUser{OriginKind: "bad]\norigin"}), "\n") {
		t.Fatal("FormatPersonaTag did not sanitize unsafe origin characters")
	}
}

func TestReadChatHistoryReviewRegressionFixes(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	t.Run("P1-2 mail empty target fails closed and mixed-case account_id matches", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		aliceMail := &kb.Chat{
			ID: kb.ChatID("mail", "acct1-alice@example.com"), Source: "mail",
			SourceID: "acct1-alice@example.com", Kind: "dm", Name: "Alice", LastAt: now,
		}
		if err := store.PutChat(aliceMail); err != nil {
			t.Fatal(err)
		}
		sends := NewSends([]connectorwire.SentAsUser{
			{
				ID: 1, At: now.Add(-5 * time.Minute), Connector: "mail",
				Target: nil, Text: "TARGETLESS_ACCOUNT_MAIL_MUST_NOT_LEAK",
				MessageRef: "<targetless@example.com>", OriginKind: connectorwire.SentOriginMain,
			},
			{
				ID: 2, At: now.Add(-4 * time.Minute), Connector: "mail",
				Target: json.RawMessage(`{"account_id":"Acct1","to":["Alice@Example.com"],"subject":"Follow up"}`),
				Text:   "MIXED_CASE_ALICE_MAIL", MessageRef: "<mixed@example.com>", OriginKind: connectorwire.SentOriginInboxAgent,
			},
		}, true)
		res := ReadChatHistory(eng, aliceMail, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
		if len(res.Entries()) != 1 || res.Entries()[0].Text() != "MIXED_CASE_ALICE_MAIL" {
			t.Fatalf("mail entries = %+v, want only MIXED_CASE_ALICE_MAIL", res.Entries())
		}
	})

	t.Run("P1-3a disjoint mail IMAP UID vs RFC 5322 Message-ID suppresses duplicate but keeps unarchived", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		if _, err := eng.Ingest(context.Background(), testKBSource{name: "mail"}, kb.SourceChat{
			ID: "acct1-alice@example.com", Name: "Alice", Kind: "dm",
		}, []kb.SourceMessage{
			{ID: "imap_uid_42", At: now.Add(-10 * time.Minute), Text: "【Weekly Sync】Shipped the release candidate.", Mine: true},
		}); err != nil {
			t.Fatal(err)
		}
		chat, _ := store.Chat(kb.ChatID("mail", "acct1-alice@example.com"))
		sends := NewSends([]connectorwire.SentAsUser{
			{
				ID: 1, At: now.Add(-10*time.Minute + 20*time.Second), Connector: "mail",
				Target: json.RawMessage(`{"account_id":"acct1","to":["alice@example.com"],"subject":"Weekly Sync"}`),
				Text:   "Shipped the release candidate.", MessageRef: "<rfc-42@example.com>",
				OriginKind: connectorwire.SentOriginInboxAgent,
			},
			{
				ID: 2, At: now.Add(-2 * time.Minute), Connector: "mail",
				Target: json.RawMessage(`{"account_id":"acct1","to":["alice@example.com"],"subject":"Followup"}`),
				Text:   "Fresh unarchived email to Alice.", MessageRef: "<rfc-99@example.com>",
				OriginKind: connectorwire.SentOriginInboxAgent,
			},
		}, true)
		res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
		if len(res.Entries()) != 2 {
			t.Fatalf("got %d entries (%+v), want 2 (archived deduplicated + fresh unarchived)", len(res.Entries()), res.Entries())
		}
		if res.Entries()[0].FromLedger() || res.Entries()[0].PersonaTag() != "" {
			t.Errorf("archived mail must stay single untagged KB entry (no guessing/dup): %+v", res.Entries()[0])
		}
		if !res.Entries()[1].FromLedger() || res.Entries()[1].Text() != "Fresh unarchived email to Alice." {
			t.Errorf("expected unarchived mail entry second, got %+v", res.Entries()[1])
		}
	})

	t.Run("P1-3b crosswalked Lark gateway numeric receipt vs larkcli om_ ref suppresses duplicate", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		if _, err := eng.Ingest(context.Background(), testKBSource{name: "lark"}, kb.SourceChat{
			ID: "750000001", Name: "Ops", Kind: "group",
		}, []kb.SourceMessage{
			{ID: "7450000123456", At: now.Add(-10 * time.Minute), Text: "Canary looks healthy across both clusters.", Mine: true},
		}); err != nil {
			t.Fatal(err)
		}
		chat, _ := store.Chat(kb.ChatID("lark", "750000001"))
		sends := NewSends([]connectorwire.SentAsUser{
			{
				ID: 1, At: now.Add(-10*time.Minute + 15*time.Second), Connector: "larkcli",
				Target: json.RawMessage(`{"chat":"oc_cross_1","identity":"user"}`),
				Text:   "Canary looks healthy across both clusters.", MessageRef: "om_cross_1",
				OriginKind: connectorwire.SentOriginInboxAgent,
			},
			{
				ID: 2, At: now.Add(-2 * time.Minute), Connector: "larkcli",
				Target: json.RawMessage(`{"chat":"oc_cross_1","identity":"user"}`),
				Text:   "Brand new unarchived larkcli follow-up.", MessageRef: "om_cross_2",
				OriginKind: connectorwire.SentOriginMain,
			},
		}, true)
		res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
		if len(res.Entries()) != 2 {
			t.Fatalf("got %d entries (%+v), want 2 (no crosswalk duplicate)", len(res.Entries()), res.Entries())
		}
		if !res.Entries()[1].FromLedger() || res.Entries()[1].Text() != "Brand new unarchived larkcli follow-up." {
			t.Errorf("second entry = %+v, want unarchived larkcli follow-up", res.Entries()[1])
		}
	})

	t.Run("P1-3c busy chat truncated by maxReadBytes does not re-inject older archived Persona sends", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		pad := strings.Repeat("busy chat payload line ", 12)
		if _, err := eng.Ingest(context.Background(), testKBSource{name: "lark"}, kb.SourceChat{
			ID: "f_busy", Name: "Busy", Kind: "group",
		}, []kb.SourceMessage{
			{ID: "om_old_archived", At: now.Add(-48 * time.Hour), Text: "Old archived Persona reply", Mine: true},
			{ID: "om_mid_1", At: now.Add(-3 * time.Hour), SenderID: "u1", SenderName: "Sam", Text: "Msg1 " + pad},
			{ID: "om_mid_2", At: now.Add(-2 * time.Hour), SenderID: "u1", SenderName: "Sam", Text: "Msg2 " + pad},
			{ID: "om_new_3", At: now.Add(-1 * time.Hour), SenderID: "u1", SenderName: "Sam", Text: "Msg3 " + pad},
		}); err != nil {
			t.Fatal(err)
		}
		chat, _ := store.Chat(kb.ChatID("lark", "f_busy"))
		sends := NewSends([]connectorwire.SentAsUser{
			{
				ID: 1, At: now.Add(-48 * time.Hour), Connector: "lark",
				Text: "Old archived Persona reply", MessageRef: "om_old_archived",
				OriginKind: connectorwire.SentOriginInboxAgent,
			},
			{
				ID: 2, At: now.Add(-10 * time.Minute), Connector: "lark",
				Text: "Recent unarchived Persona reply", MessageRef: "om_recent_unarch",
				OriginKind: connectorwire.SentOriginInboxAgent,
			},
		}, true)
		// Tight 400-byte cap stops after newest messages; older -48h send must NOT be re-injected.
		res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 400, sends)
		for _, en := range res.Entries() {
			if strings.Contains(en.Text(), "Old archived Persona reply") {
				t.Fatalf("truncated busy chat re-injected older archived Persona send: %+v", res.Entries())
			}
		}
		foundRecent := false
		for _, en := range res.Entries() {
			if en.Text() == "Recent unarchived Persona reply" && en.FromLedger() {
				foundRecent = true
			}
		}
		if !foundRecent {
			t.Fatalf("expected recent unarchived Persona reply to still be merged: %+v", res.Entries())
		}
	})

	t.Run("P2-4 isDeliveredSend strict allowlist excludes refused, unavailable, and malformed LetThrough from ExtraHistory while keeping OwnerStyle fail-closed", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		if _, err := eng.Ingest(context.Background(), testKBSource{name: "lark"}, kb.SourceChat{
			ID: "f_allow", Name: "Allow", Kind: "dm",
		}, []kb.SourceMessage{
			{ID: "om_refused", At: now.Add(-15 * time.Minute), Text: "Refused line", Mine: true},
			{ID: "om_unavail", At: now.Add(-12 * time.Minute), Text: "Unavailable line", Mine: true},
			{ID: "om_badjson", At: now.Add(-10 * time.Minute), Text: "Malformed json line", Mine: true},
		}); err != nil {
			t.Fatal(err)
		}
		chat, _ := store.Chat(kb.ChatID("lark", "f_allow"))
		sends := NewSends([]connectorwire.SentAsUser{
			{ID: 1, At: now.Add(-15 * time.Minute), Connector: "lark", MessageRef: "om_refused", Text: "Refused line", LetThrough: json.RawMessage(`{"outcome":"refused"}`)},
			{ID: 2, At: now.Add(-12 * time.Minute), Connector: "lark", MessageRef: "om_unavail", Text: "Unavailable line", LetThrough: json.RawMessage(`{"outcome":"unavailable"}`)},
			{ID: 3, At: now.Add(-10 * time.Minute), Connector: "lark", MessageRef: "om_badjson", Text: "Malformed json line", LetThrough: json.RawMessage(`{broken`)},
			{ID: 4, At: now.Add(-5 * time.Minute), Connector: "lark", MessageRef: "om_unarch_refused", Text: "Unarchived refused", LetThrough: json.RawMessage(`{"outcome":"refused"}`)},
			{ID: 5, At: now.Add(-4 * time.Minute), Connector: "lark", MessageRef: "om_unarch_badjson", Text: "Unarchived badjson", LetThrough: json.RawMessage(`{broken`)},
		}, true)
		res := ReadChatHistory(eng, chat, now.AddDate(0, 0, -14), now, time.UTC, 16<<10, sends)
		if len(res.Entries()) != 3 {
			t.Fatalf("got %d entries, want only the 3 KB lines (no refused/badjson injection): %+v", len(res.Entries()), res.Entries())
		}
		isOwner := func(s string) bool { return s == "我" }
		for _, en := range res.Entries() {
			if en.PersonaTag() != "" {
				t.Errorf("non-delivered outcome must not attribute KB line: %+v", en)
			}
			if res.OwnerStyleEligible(en, sends, isOwner) {
				t.Errorf("OwnerStyle must stay fail-closed on matching ref even for non-delivered outcome: %+v", en)
			}
		}
	})

	t.Run("P2-5 retention styleFloor and styleSafe=false gate fallback OwnerStyle without affecting ExtraHistory", func(t *testing.T) {
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		if _, err := eng.Ingest(context.Background(), testKBSource{name: "lark"}, kb.SourceChat{
			ID: "f_floor", Name: "Floor", Kind: "dm",
		}, []kb.SourceMessage{
			{ID: "om_old", At: now.AddDate(0, 0, -8), Text: "Older than retention floor", Mine: true},
			{ID: "om_new", At: now.AddDate(0, 0, -2), Text: "Inside retention floor", Mine: true},
		}); err != nil {
			t.Fatal(err)
		}
		chat, _ := store.Chat(kb.ChatID("lark", "f_floor"))
		floor := now.AddDate(0, 0, -6) // e.g. sent_ledger_days=7 -> floor=now-6d
		isOwner := func(s string) bool { return s == "我" }

		sendsFloor := NewSendsWithPolicy(nil, true, floor, true)
		resFloor := ReadChatHistory(eng, chat, now.AddDate(0, 0, -21), now, time.UTC, 16<<10, sendsFloor)
		if len(resFloor.Entries()) != 2 {
			t.Fatalf("ExtraHistory must keep both entries, got %d", len(resFloor.Entries()))
		}
		var eligible []string
		for _, en := range resFloor.Entries() {
			if resFloor.OwnerStyleEligible(en, sendsFloor, isOwner) {
				eligible = append(eligible, en.Text())
			}
		}
		if len(eligible) != 1 || eligible[0] != "Inside retention floor" {
			t.Fatalf("OwnerStyleEligible with floor = %v, want only [\"Inside retention floor\"]", eligible)
		}

		// Corrupt manager.json -> styleSafe=false fails closed on OwnerStyle while ExtraHistory remains intact.
		sendsUnsafe := NewSendsWithPolicy(nil, true, time.Time{}, false)
		resUnsafe := ReadChatHistory(eng, chat, now.AddDate(0, 0, -21), now, time.UTC, 16<<10, sendsUnsafe)
		if len(resUnsafe.Entries()) != 2 {
			t.Fatalf("ExtraHistory must remain available when styleSafe=false, got %d", len(resUnsafe.Entries()))
		}
		for _, en := range resUnsafe.Entries() {
			if resUnsafe.OwnerStyleEligible(en, sendsUnsafe, isOwner) {
				t.Errorf("styleSafe=false must fail closed on OwnerStyleEligible for %q", en.Text())
			}
		}
	})

	t.Run("P3 nits: speaker-slot IsPersonaLine, FormatPersonaTag control/colon stripping, earliest-colon parseDayMessage, zero since", func(t *testing.T) {
		// P3-1: speaker-slot matching only.
		for _, personaLine := range []string{
			"[Sent by Persona · inbox_agent · user]: hi",
			"2026-12-18 10:00 [Sent by Persona · inbox_agent · user]: hi",
			"10:00 [Sent by Persona · main · bot]: hi",
			"[12-18 10:00] [Sent by Persona · inbox_agent · user]：hi",
			"[2026-12-18 10:00] [Sent by Persona · leader · bot]: hi",
			"[10:00] [Sent by Persona · persona · user]: hi",
			"- 10:00 [Sent by Persona · inbox_agent · user]: hi",
		} {
			if !IsPersonaLine(personaLine) {
				t.Errorf("IsPersonaLine(%q) = false, want true", personaLine)
			}
		}
		for _, humanLine := range []string{
			"2026-12-18 10:00 Sam: Why did the log say [Sent by Persona · main · user]?",
			"[12-18 10:00] Sam: quoting [Sent by Persona · inbox_agent · user] here",
			"[12-18 10:00] Sam：[Sent by Persona · main · user] 是什么意思",
			"[Sam] [Sent by Persona · main · user]: spoofed bracket",
		} {
			if IsPersonaLine(humanLine) {
				t.Errorf("IsPersonaLine(%q) = true, want false (quoted in peer body)", humanLine)
			}
		}

		// P3-2: strip all control runes and [ ] : ： from origin.
		tag := FormatPersonaTag(connectorwire.SentAsUser{OriginKind: "a\x00\x1b\t\r\n[b]:c：d"})
		if tag != "[Sent by Persona · abcd · user]" {
			t.Errorf("FormatPersonaTag sanitized = %q, want %q", tag, "[Sent by Persona · abcd · user]")
		}

		// P3-3: earliest separator among ':' and '：' (URL after '：' must not split on 'https:').
		_, sender, body, ok := parseDayMessage("10:00 张三：看 https://example.com/a:b", "2026-12-18", time.UTC)
		if !ok || sender != "张三" || body != "看 https://example.com/a:b" {
			t.Fatalf("parseDayMessage full-width colon + URL = (%q, %q, %v)", sender, body, ok)
		}

		// P3-4: zero since reads days cleanly without relying on "0000-12-31".
		store, err := kb.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		eng := &kb.Engine{Store: store}
		chat := &kb.Chat{ID: kb.ChatID("chatconn", "zero_since"), Source: "chatconn", SourceID: "zero_since", Kind: "dm", Name: "Sam"}
		_ = store.PutChat(chat)
		_ = store.AppendMessages(chat, []kb.Line{{At: now.Add(-time.Hour), Sender: "Sam", Text: "Zero since line"}})
		res := ReadChatHistory(eng, chat, time.Time{}, now, time.UTC, 16<<10, Sends{})
		if len(res.Entries()) != 1 || res.Entries()[0].Text() != "Zero since line" {
			t.Fatalf("zero-since ReadChatHistory = %+v", res.Entries())
		}
	})
}
